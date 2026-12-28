package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/packing-credit-interest-equalisation/internal/credit"
)

const maxBodyBytes = 1 << 20

// Server wires the embedded interface and the JSON API over one Store. All
// same-origin on the loopback address; nothing is ever sent elsewhere.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	today func() credit.Day
	now   func() time.Time
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), today: credit.Today, now: time.Now}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/position", s.handlePosition)
	s.mux.HandleFunc("GET /api/claim", s.handleClaim)
	s.mux.HandleFunc("GET /api/claim.csv", s.handleClaimCSV)
	s.mux.HandleFunc("POST /api/entry", s.handleEntry)
	s.mux.HandleFunc("PUT /api/account", s.handleAccount)
	s.mux.HandleFunc("PUT /api/uin", s.handleUIN)
	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	s.mux.HandleFunc("POST /api/hslist", s.handleHSList)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

// ---------- reads ----------

type stateResponse struct {
	Today            string            `json:"today"`
	DataFile         string            `json:"dataFile"`
	Book             *credit.Book      `json:"book"`
	LiquidationKinds map[string]string `json:"liquidationKinds"`
	DGFTListSize     int               `json:"dgftListSize"`
	Defaults         credit.Rules      `json:"defaults"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{Today: s.today().String(), DataFile: s.store.Path(), LiquidationKinds: credit.LiquidationKinds,
		DGFTListSize: len(credit.DGFTList()), Defaults: credit.DefaultRules()}
	s.store.Read(func(b *credit.Book) {
		raw, _ := json.Marshal(b)
		out.Book = credit.New()
		_ = json.Unmarshal(raw, out.Book)
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) asOf(r *http.Request) (credit.Day, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("asOf"))
	if raw == "" {
		return s.today(), nil
	}
	return credit.ParseDay(raw)
}

func (s *Server) handlePosition(w http.ResponseWriter, r *http.Request) {
	asOf, err := s.asOf(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out credit.Position
	s.store.Read(func(b *credit.Book) { out = credit.Replay(b, asOf) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleClaim(w http.ResponseWriter, r *http.Request) {
	asOf, err := s.asOf(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.claim(asOf))
}

// claim works out the claim on asOf. A day still to come is counted as if
// nothing is repaid before it, so such a claim is a projection: DRAFT.
func (s *Server) claim(asOf credit.Day) credit.Claim {
	var c credit.Claim
	s.store.Read(func(b *credit.Book) { c = credit.ComputeClaim(b, asOf) })
	if today := s.today(); asOf > today {
		c.Draft = true
		c.DraftReasons = append(c.DraftReasons, fmt.Sprintf("the as-of date %s is after today (%s): the days still to come are counted as if nothing is repaid before then", asOf, today))
	}
	return c
}

func (s *Server) handleClaimCSV(w http.ResponseWriter, r *http.Request) {
	asOf, err := s.asOf(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	c := s.claim(asOf)
	name := "subvention-working-" + asOf.String()
	if c.Draft {
		name += "-DRAFT"
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
	_ = credit.WriteClaimCSV(w, c)
}

// ---------- writes ----------

type orderIn struct {
	Ref, Buyer, LCRef, Date, Currency, Value, DPValueINR, Margin, HS string
}

type drawingIn struct {
	Order         int
	Account       string
	Date          string
	Currency      string
	Amount        string
	INREquivalent string
	PeriodDays    string
	Enhanced      bool
	BankRef       string
}

type liquidationIn struct {
	Order    int
	Date     string
	Stage    string
	Currency string
	Amount   string
	Kind     string
	Ref      string
	Target   int
}

type entryIn struct {
	Kind        string         `json:"kind"`
	Supersedes  int            `json:"supersedes"`
	Reason      string         `json:"reason"`
	Confirm     bool           `json:"confirm"`
	Order       *orderIn       `json:"order"`
	Drawing     *drawingIn     `json:"drawing"`
	Liquidation *liquidationIn `json:"liquidation"`
}

// consequences is returned, with 409, when a write would create warnings the
// operator has not yet seen. Nothing is saved until they confirm.
type consequences struct {
	Warnings []credit.Warning
}

func (c consequences) Error() string { return "this entry would create new warnings" }

func field(name string, err error) error { return fmt.Errorf("%s: %w", name, err) }

func optionalAmount(s string) (int64, error) {
	if strings.TrimSpace(s) == "" {
		return 0, nil
	}
	return credit.ParseAmount(s)
}

func days(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("%q is not a whole number of days", s)
	}
	return n, nil
}

func (in entryIn) toEntry() (credit.Entry, error) {
	e := credit.Entry{Kind: in.Kind, Supersedes: in.Supersedes, Reason: strings.TrimSpace(in.Reason)}
	var err error
	switch in.Kind {
	case credit.KindOrder:
		if in.Order == nil {
			return e, errors.New("the order details are missing")
		}
		o := &credit.Order{Ref: in.Order.Ref, Buyer: in.Order.Buyer, LCRef: in.Order.LCRef, Date: in.Order.Date, Currency: in.Order.Currency, HS: in.Order.HS}
		if o.ValueMinor, err = credit.ParseAmount(in.Order.Value); err != nil {
			return e, field("order value", err)
		}
		if o.DPValueINRMinor, err = optionalAmount(in.Order.DPValueINR); err != nil {
			return e, field("rupee value for drawing power", err)
		}
		if o.MarginBP, err = credit.ParseBP(in.Order.Margin); err != nil {
			return e, field("margin", err)
		}
		e.Order = o
	case credit.KindDrawing:
		if in.Drawing == nil {
			return e, errors.New("the drawing details are missing")
		}
		d := &credit.Drawing{Order: in.Drawing.Order, Account: in.Drawing.Account, Date: in.Drawing.Date, Currency: in.Drawing.Currency, Enhanced: in.Drawing.Enhanced, BankRef: in.Drawing.BankRef}
		if d.AmountMinor, err = credit.ParseAmount(in.Drawing.Amount); err != nil {
			return e, field("amount drawn", err)
		}
		if d.INREquivalentMinor, err = optionalAmount(in.Drawing.INREquivalent); err != nil {
			return e, field("rupee equivalent", err)
		}
		if d.PeriodDays, err = days(in.Drawing.PeriodDays); err != nil {
			return e, field("credit period", err)
		}
		e.Drawing = d
	case credit.KindLiquidation:
		if in.Liquidation == nil {
			return e, errors.New("the liquidation details are missing")
		}
		l := &credit.Liquidation{Order: in.Liquidation.Order, Date: in.Liquidation.Date, Stage: in.Liquidation.Stage, Currency: in.Liquidation.Currency,
			Kind: in.Liquidation.Kind, Ref: in.Liquidation.Ref, Target: in.Liquidation.Target}
		if l.AmountMinor, err = credit.ParseAmount(in.Liquidation.Amount); err != nil {
			return e, field("amount", err)
		}
		e.Liquidation = l
	}
	return e, nil
}

type entryResponse struct {
	Entry    credit.Entry     `json:"entry"`
	Warnings []credit.Warning `json:"warnings"`
}

func (s *Server) handleEntry(w http.ResponseWriter, r *http.Request) {
	var in entryIn
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	e, err := in.toEntry()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	today := s.today() // taken at the moment of the request
	var out entryResponse
	err = s.store.Write(func(b *credit.Book) error {
		before := credit.Replay(b, today)
		saved, err := b.Append(e, today, s.now().UTC().Format(time.RFC3339))
		if err != nil {
			return err
		}
		out.Entry = saved
		out.Warnings = credit.NewWarnings(before, credit.Replay(b, today))
		if blocking := gating(saved, out.Warnings); len(blocking) > 0 && !in.Confirm {
			return consequences{blocking}
		}
		return nil
	})
	var c consequences
	if errors.As(err, &c) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Check before saving: this entry would cause the warnings below. Nothing has been saved.", "consequences": c.Warnings})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// gating picks the warnings a write must be confirmed against: everything it
// causes, except that a NEW drawing's own due status is a fact about that
// drawing, shown after saving, not a side effect. Without this every old
// drawing typed in before its liquidation would ask for confirmation.
func gating(saved credit.Entry, warnings []credit.Warning) []credit.Warning {
	out := []credit.Warning{}
	for _, w := range warnings {
		own := saved.Kind == credit.KindDrawing && saved.Supersedes == 0 &&
			(w.Key == fmt.Sprintf("overdue:%d", saved.Seq) || w.Key == fmt.Sprintf("due:%d", saved.Seq))
		if !own {
			out = append(out, w)
		}
	}
	return out
}

func (s *Server) handleAccount(w http.ResponseWriter, r *http.Request) {
	var in credit.Account
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved credit.Account
	if err := s.store.Write(func(b *credit.Book) error {
		var err error
		saved, err = b.PutAccount(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleUIN(w http.ResponseWriter, r *http.Request) {
	var in credit.UIN
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *credit.Book) error {
		if err := b.PutUIN(in, s.today()); err != nil {
			return err
		}
		s.logChange(b, []string{fmt.Sprintf("UIN for account %s, FY %s set to %s (generated %s)", in.Account, credit.FYLabel(in.FY), strings.TrimSpace(in.UIN), in.GeneratedOn)})
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

type rateIn struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Rate      string `json:"rate"`
	Source    string `json:"source"`
	Confirmed bool   `json:"confirmed"`
}

type settingsIn struct {
	ExporterName          string   `json:"exporterName"`
	MSMEAttested          bool     `json:"msmeAttested"`
	Rates                 []rateIn `json:"rates"`
	Cap                   string   `json:"cap"`
	CapConfirmed          bool     `json:"capConfirmed"`
	UINWindowDays         string   `json:"uinWindowDays"`
	UINFirstYearDeadline  string   `json:"uinFirstYearDeadline"`
	UINConfirmed          bool     `json:"uinConfirmed"`
	EnhancedDays          string   `json:"enhancedDays"`
	EnhancedLastDisbursal string   `json:"enhancedLastDisbursal"`
	EnhancedConfirmed     bool     `json:"enhancedConfirmed"`
	OrdinaryMaxDays       string   `json:"ordinaryMaxDays"`
	CountPastDue          bool     `json:"countPastDue"`
	WarnDays              string   `json:"warnDays"`
}

func (in settingsIn) rules(old credit.Rules) (credit.Rules, error) {
	r := old
	r.Rates = nil
	for i, row := range in.Rates {
		bp, err := credit.ParseBP(row.Rate)
		if err != nil {
			return r, fmt.Errorf("rate row %d: %w", i+1, err)
		}
		r.Rates = append(r.Rates, credit.RateRow{From: strings.TrimSpace(row.From), To: strings.TrimSpace(row.To), BP: bp, Source: strings.TrimSpace(row.Source), Confirmed: row.Confirmed})
	}
	var err error
	if r.CapMinor, err = credit.ParseAmount(in.Cap); err != nil {
		return r, field("yearly cap", err)
	}
	for _, f := range []struct {
		name string
		raw  string
		dst  *int
	}{{"UIN window", in.UINWindowDays, &r.UINWindowDays}, {"enhanced period", in.EnhancedDays, &r.EnhancedDays}, {"warning lead", in.WarnDays, &r.WarnDays}} {
		if *f.dst, err = days(f.raw); err != nil {
			return r, field(f.name, err)
		}
	}
	r.OrdinaryMaxDays = 0
	if strings.TrimSpace(in.OrdinaryMaxDays) != "" {
		if r.OrdinaryMaxDays, err = days(in.OrdinaryMaxDays); err != nil {
			return r, field("ordinary maximum period", err)
		}
	}
	r.CapConfirmed, r.UINConfirmed, r.EnhancedConfirmed = in.CapConfirmed, in.UINConfirmed, in.EnhancedConfirmed
	r.UINFirstYearDeadline, r.EnhancedLastDisbursal = strings.TrimSpace(in.UINFirstYearDeadline), strings.TrimSpace(in.EnhancedLastDisbursal)
	r.CountPastDue = in.CountPastDue
	r = credit.Reconfirm(old, r)
	return r, r.Validate()
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsIn
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *credit.Book) error {
		next, err := in.rules(b.Settings.Rules)
		if err != nil {
			return err
		}
		changes := credit.Changes(b.Settings.Rules, next)
		if b.Settings.MSMEAttested != in.MSMEAttested {
			changes = append(changes, fmt.Sprintf("MSME status confirmed: %v → %v", b.Settings.MSMEAttested, in.MSMEAttested))
		}
		b.Settings.Rules = next
		b.Settings.ExporterName = strings.TrimSpace(in.ExporterName)
		b.Settings.MSMEAttested = in.MSMEAttested
		s.logChange(b, changes)
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

type hsIn struct {
	Action string `json:"action"` // dgft, codes or clear
	Codes  string `json:"codes"`
}

func (s *Server) handleHSList(w http.ResponseWriter, r *http.Request) {
	var in hsIn
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *credit.Book) error {
		var err error
		switch in.Action {
		case "dgft":
			err = b.SetHSList(credit.DGFTListSource, credit.DGFTListVersion, credit.DGFTList())
		case "codes":
			codes := strings.FieldsFunc(in.Codes, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' || r == ';' || r == '\t' })
			if len(codes) == 0 {
				return errors.New("paste at least one six-digit code")
			}
			err = b.SetHSList("typed in by the operator", "entered "+s.today().Human(), codes)
		case "clear":
			err = b.SetHSList("", "", nil)
		default:
			err = fmt.Errorf("%q is not an action", in.Action)
		}
		if err == nil {
			h := b.Settings.HSList
			s.logChange(b, []string{fmt.Sprintf("positive HS list replaced: %d codes, %s %s", len(h.Codes), h.Source, h.Version)})
		}
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) logChange(b *credit.Book, changes []string) {
	if len(changes) > 0 {
		b.SettingsHistory = append(b.SettingsHistory, credit.SettingsChange{RecordedAt: s.now().UTC().Format(time.RFC3339), Changes: changes})
	}
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
