package credit

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Book is everything the tool keeps: the operator's settings and an
// append-only log of orders, drawings and liquidations.
//
// Nothing in the log is edited or deleted. A correction is a new entry that
// supersedes an earlier one; a void is a new entry that withdraws one. Both
// carry a reason, and both stay visible. Every balance, headroom and claim is
// derived by replaying the log; none is stored.
type Book struct {
	Settings        Settings         `json:"settings"`
	Entries         []Entry          `json:"entries"`
	SettingsHistory []SettingsChange `json:"settingsHistory"`
}

// Settings are the operator's own master data and the rules file.
type Settings struct {
	ExporterName string    `json:"exporterName"`
	MSMEAttested bool      `json:"msmeAttested"` // holds a valid IEC and Udyam registration
	Accounts     []Account `json:"accounts"`
	UINs         []UIN     `json:"uins"`
	Rules        Rules     `json:"rules"`
	HSList       HSList    `json:"hsList"`
}

// Account is one export-credit account at a lending bank. Stage says whether
// it carries pre-shipment (packing credit) or post-shipment credit, because the
// UIN is separate for each.
type Account struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Bank  string `json:"bank"`
	Stage string `json:"stage"` // "pre" or "post"
}

// UIN is the identification number generated on the DGFT portal for one
// account (one bank, one stage) for one financial year.
type UIN struct {
	Account     string `json:"account"`
	FY          int    `json:"fy"`
	UIN         string `json:"uin"`
	GeneratedOn string `json:"generatedOn"`
}

// HSList is the positive list of six-digit HS codes the operator has loaded,
// with where it came from.
type HSList struct {
	Source  string   `json:"source"`
	Version string   `json:"version"`
	Codes   []string `json:"codes"`
}

// Has reports whether a code is on the loaded list.
func (h HSList) Has(code string) bool {
	i := sort.SearchStrings(h.Codes, code)
	return i < len(h.Codes) && h.Codes[i] == code
}

// SettingsChange records what a settings save changed, so a rate edited after
// the fact leaves a trace.
type SettingsChange struct {
	RecordedAt string   `json:"recordedAt"`
	Changes    []string `json:"changes"`
}

// Entry kinds.
const (
	KindOrder       = "order"
	KindDrawing     = "drawing"
	KindLiquidation = "liquidation"
	KindVoid        = "void"
)

// Entry is one line of the log. RecordedAt is the machine's clock when it was
// saved; the event date inside the payload is what the operator asserts.
type Entry struct {
	Seq         int          `json:"seq"`
	Kind        string       `json:"kind"`
	RecordedAt  string       `json:"recordedAt"`
	Supersedes  int          `json:"supersedes,omitempty"`
	Reason      string       `json:"reason,omitempty"`
	Order       *Order       `json:"order,omitempty"`
	Drawing     *Drawing     `json:"drawing,omitempty"`
	Liquidation *Liquidation `json:"liquidation,omitempty"`
}

// Root is the seq of the original entry a version belongs to.
func (e Entry) Root() int {
	if e.Supersedes != 0 {
		return e.Supersedes
	}
	return e.Seq
}

// Order is a confirmed export order or LC that packing credit is drawn against.
type Order struct {
	Ref        string `json:"ref"`
	Buyer      string `json:"buyer"`
	LCRef      string `json:"lcRef"`
	Date       string `json:"date"`
	Currency   string `json:"currency"`
	ValueMinor int64  `json:"valueMinor"`
	// DPValueINRMinor is the rupee value the bank measures drawing power
	// against, in paise. Equal to ValueMinor for a rupee order.
	DPValueINRMinor int64  `json:"dpValueInrMinor"`
	MarginBP        int64  `json:"marginBp"`
	HS              string `json:"hs"`
}

// Drawing is one disbursal of pre- or post-shipment credit against an order.
type Drawing struct {
	Order       int    `json:"order"` // root seq of the order
	Account     string `json:"account"`
	Date        string `json:"date"`
	Currency    string `json:"currency"`
	AmountMinor int64  `json:"amountMinor"`
	// INREquivalentMinor is the rupee equivalent at disbursal, in paise, from
	// the bank's advice. Equal to AmountMinor for rupee credit.
	INREquivalentMinor int64  `json:"inrEquivalentMinor"`
	PeriodDays         int    `json:"periodDays"`
	Enhanced           bool   `json:"enhanced"`
	BankRef            string `json:"bankRef"`
}

// Liquidation is money that repays drawings on an order: export proceeds
// realised (with the BRC/eBRC number), an export bill purchased or discounted
// (which turns packing credit into post-shipment credit), or anything else.
type Liquidation struct {
	Order       int    `json:"order"`
	Date        string `json:"date"`
	Stage       string `json:"stage"` // which credit it repays: "pre" or "post"
	Currency    string `json:"currency"`
	AmountMinor int64  `json:"amountMinor"`
	Kind        string `json:"kind"` // "proceeds", "bill" or "other"
	Ref         string `json:"ref"`
	Target      int    `json:"target,omitempty"` // a drawing root to repay first
}

// LiquidationKinds names the kinds.
var LiquidationKinds = map[string]string{
	"proceeds": "export proceeds realised (BRC/eBRC)",
	"bill":     "export bill purchased, discounted or negotiated",
	"other":    "other funds (not export proceeds)",
}

var (
	currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
	hsRe       = regexp.MustCompile(`^[0-9]{6}$`)
)

// NormaliseHS turns "6109.10" or "6109 10" into "610910".
func NormaliseHS(s string) string {
	return strings.NewReplacer(".", "", " ", "", "-", "").Replace(strings.TrimSpace(s))
}

// Live returns the current version of every entry that has not been voided,
// keyed by root seq, and the set of voided roots.
func (b *Book) Live() (map[int]Entry, map[int]bool) {
	live, voided := map[int]Entry{}, map[int]bool{}
	for _, e := range b.Entries {
		if e.Kind == KindVoid {
			voided[e.Supersedes] = true
			delete(live, e.Supersedes)
			continue
		}
		if !voided[e.Root()] {
			live[e.Root()] = e
		}
	}
	return live, voided
}

// Account finds an account by ID.
func (s Settings) Account(id string) (Account, bool) {
	for _, a := range s.Accounts {
		if a.ID == id {
			return a, true
		}
	}
	return Account{}, false
}

// UINFor finds the UIN for an account and financial year.
func (s Settings) UINFor(account string, fy int) (UIN, bool) {
	for _, u := range s.UINs {
		if u.Account == account && u.FY == fy {
			return u, true
		}
	}
	return UIN{}, false
}

// Append validates an entry against the book and appends it. today is taken
// by the caller at the moment of the request; now is the recording time.
func (b *Book) Append(e Entry, today Day, now string) (Entry, error) {
	live, voided := b.Live()
	if e.Supersedes != 0 || e.Kind == KindVoid {
		if e.Supersedes == 0 {
			return Entry{}, fmt.Errorf("a void must name the entry it withdraws")
		}
		orig, ok := b.find(e.Supersedes)
		if !ok || orig.Supersedes != 0 || orig.Kind == KindVoid {
			return Entry{}, fmt.Errorf("entry %d is not an original entry that can be corrected or voided", e.Supersedes)
		}
		if voided[e.Supersedes] {
			return Entry{}, fmt.Errorf("entry %d has been voided; record a new entry instead", e.Supersedes)
		}
		if e.Kind != KindVoid && e.Kind != orig.Kind {
			return Entry{}, fmt.Errorf("entry %d is a %s; a correction must be a %s too", e.Supersedes, orig.Kind, orig.Kind)
		}
		if strings.TrimSpace(e.Reason) == "" {
			return Entry{}, fmt.Errorf("say why: a correction or void needs a reason")
		}
		if e.Kind == KindVoid && orig.Kind == KindOrder {
			for _, x := range live {
				if (x.Drawing != nil && x.Drawing.Order == e.Supersedes) || (x.Liquidation != nil && x.Liquidation.Order == e.Supersedes) {
					return Entry{}, fmt.Errorf("order %d still has drawings or liquidations recorded against it; void those first", e.Supersedes)
				}
			}
		}
	}
	var err error
	switch e.Kind {
	case KindVoid:
		e.Order, e.Drawing, e.Liquidation = nil, nil, nil
	case KindOrder:
		e.Drawing, e.Liquidation = nil, nil
		err = b.checkOrder(e, live, today)
	case KindDrawing:
		e.Order, e.Liquidation = nil, nil
		err = b.checkDrawing(e, live, today)
	case KindLiquidation:
		e.Order, e.Drawing = nil, nil
		err = b.checkLiquidation(e, live, today)
	default:
		err = fmt.Errorf("%q is not a kind of entry", e.Kind)
	}
	if err != nil {
		return Entry{}, err
	}
	e.Seq = len(b.Entries) + 1
	e.RecordedAt = now
	b.Entries = append(b.Entries, e)
	return e, nil
}

func (b *Book) find(seq int) (Entry, bool) {
	if seq < 1 || seq > len(b.Entries) {
		return Entry{}, false
	}
	return b.Entries[seq-1], true
}

func eventDay(s string, today Day) (Day, error) {
	d, err := ParseDay(s)
	if err != nil {
		return 0, err
	}
	if d > today {
		return 0, fmt.Errorf("%s is in the future: record it when it has happened", d)
	}
	return d, nil
}

func (b *Book) checkOrder(e Entry, live map[int]Entry, today Day) error {
	o := e.Order
	if o == nil {
		return fmt.Errorf("the order details are missing")
	}
	o.Ref, o.Buyer, o.LCRef = strings.TrimSpace(o.Ref), strings.TrimSpace(o.Buyer), strings.TrimSpace(o.LCRef)
	o.Currency = strings.ToUpper(strings.TrimSpace(o.Currency))
	o.HS = NormaliseHS(o.HS)
	if o.Ref == "" {
		return fmt.Errorf("give the order or LC reference")
	}
	for root, x := range live {
		if x.Order != nil && root != e.Supersedes && Key(x.Order.Ref) == Key(o.Ref) {
			return fmt.Errorf("order %q is already recorded as %q (entry %d); correct that one instead of adding it twice", o.Ref, x.Order.Ref, root)
		}
	}
	od, err := eventDay(o.Date, today)
	if err != nil {
		return fmt.Errorf("order date: %w", err)
	}
	o.Date = od.String() // replay compares and sorts dates as text
	if !currencyRe.MatchString(o.Currency) {
		return fmt.Errorf("%q is not a three-letter currency code such as INR or USD", o.Currency)
	}
	if o.ValueMinor <= 0 {
		return fmt.Errorf("the order value must be more than zero")
	}
	if o.Currency == "INR" {
		o.DPValueINRMinor = o.ValueMinor
	}
	if o.DPValueINRMinor <= 0 {
		return fmt.Errorf("give the rupee value your bank measures drawing power against for this %s order", o.Currency)
	}
	if o.MarginBP < 0 || o.MarginBP >= 10000 {
		return fmt.Errorf("the margin must be at least 0%% and below 100%%")
	}
	if !hsRe.MatchString(o.HS) {
		return fmt.Errorf("%q is not a six-digit HS code: give the first six digits of the ITC(HS) code of the goods", o.HS)
	}
	if e.Supersedes != 0 {
		for _, x := range live {
			if x.Drawing != nil && x.Drawing.Order == e.Supersedes && x.Drawing.Currency != "INR" && x.Drawing.Currency != o.Currency {
				return fmt.Errorf("drawing %d on this order is in %s; an order in %s would leave it orphaned — void or correct it first", x.Root(), x.Drawing.Currency, o.Currency)
			}
		}
	}
	return nil
}

func liveOrder(live map[int]Entry, root int) (*Order, bool) {
	x, ok := live[root]
	if !ok || x.Order == nil {
		return nil, false
	}
	return x.Order, true
}

func (b *Book) checkDrawing(e Entry, live map[int]Entry, today Day) error {
	d := e.Drawing
	if d == nil {
		return fmt.Errorf("the drawing details are missing")
	}
	d.Currency = strings.ToUpper(strings.TrimSpace(d.Currency))
	d.BankRef = strings.TrimSpace(d.BankRef)
	o, ok := liveOrder(live, d.Order)
	if !ok {
		return fmt.Errorf("choose the order this drawing is against")
	}
	if _, ok := b.Settings.Account(d.Account); !ok {
		return fmt.Errorf("choose the account this was drawn from (add accounts under Settings)")
	}
	day, err := eventDay(d.Date, today)
	if err != nil {
		return fmt.Errorf("disbursal date: %w", err)
	}
	d.Date = day.String()
	if d.Currency != "INR" && d.Currency != o.Currency {
		return fmt.Errorf("a drawing against a %s order is in INR or %s, not %s", o.Currency, o.Currency, d.Currency)
	}
	if d.AmountMinor <= 0 {
		return fmt.Errorf("the amount drawn must be more than zero")
	}
	if d.Currency == "INR" {
		d.INREquivalentMinor = d.AmountMinor
	}
	if d.INREquivalentMinor <= 0 {
		return fmt.Errorf("give the rupee equivalent of this %s drawing from the bank's advice; drawing power is measured in rupees", d.Currency)
	}
	r := b.Settings.Rules
	if d.PeriodDays < 1 || d.PeriodDays > r.EnhancedDays {
		return fmt.Errorf("the credit period must be between 1 and %d days, as in your sanction letter", r.EnhancedDays)
	}
	if d.Enhanced {
		last := MustDay(r.EnhancedLastDisbursal)
		if day > last {
			return fmt.Errorf("the enhanced %d-day period applied only to credit disbursed up to %s; this was disbursed on %s", r.EnhancedDays, last.Human(), day.Human())
		}
	} else if r.OrdinaryMaxDays > 0 && d.PeriodDays > r.OrdinaryMaxDays {
		return fmt.Errorf("%d days is longer than the ordinary maximum of %d days you set from your sanction letter; tick the enhanced period only if your bank granted it on credit disbursed up to %s", d.PeriodDays, r.OrdinaryMaxDays, MustDay(r.EnhancedLastDisbursal).Human())
	}
	return nil
}

func (b *Book) checkLiquidation(e Entry, live map[int]Entry, today Day) error {
	l := e.Liquidation
	if l == nil {
		return fmt.Errorf("the liquidation details are missing")
	}
	l.Currency = strings.ToUpper(strings.TrimSpace(l.Currency))
	l.Ref = strings.TrimSpace(l.Ref)
	if _, ok := liveOrder(live, l.Order); !ok {
		return fmt.Errorf("choose the order whose export proceeds or bill this is")
	}
	ld, err := eventDay(l.Date, today)
	if err != nil {
		return fmt.Errorf("liquidation date: %w", err)
	}
	l.Date = ld.String()
	if l.Stage != "pre" && l.Stage != "post" {
		return fmt.Errorf("say whether this repays packing credit (pre-shipment) or post-shipment credit")
	}
	if !currencyRe.MatchString(l.Currency) {
		return fmt.Errorf("%q is not a three-letter currency code", l.Currency)
	}
	if l.AmountMinor <= 0 {
		return fmt.Errorf("the amount must be more than zero")
	}
	if _, ok := LiquidationKinds[l.Kind]; !ok {
		return fmt.Errorf("%q is not a kind of liquidation", l.Kind)
	}
	if l.Target != 0 {
		x, ok := live[l.Target]
		if !ok || x.Drawing == nil || x.Drawing.Order != l.Order {
			return fmt.Errorf("drawing %d is not a live drawing on this order", l.Target)
		}
	}
	return nil
}

// PutAccount adds or updates an account. An account's stage cannot change
// once drawings use it, because their UIN and liquidations depend on it.
func (b *Book) PutAccount(a Account) (Account, error) {
	a.Label, a.Bank = strings.TrimSpace(a.Label), strings.TrimSpace(a.Bank)
	if a.Label == "" || a.Bank == "" {
		return Account{}, fmt.Errorf("give the account a label and the bank's name")
	}
	if a.Stage != "pre" && a.Stage != "post" {
		return Account{}, fmt.Errorf("say whether the account carries packing credit (pre-shipment) or post-shipment credit")
	}
	for _, x := range b.Settings.Accounts {
		if x.ID != a.ID && Key(x.Label) == Key(a.Label) {
			return Account{}, fmt.Errorf("an account labelled %q already exists", x.Label)
		}
	}
	if a.ID == "" {
		a.ID = fmt.Sprintf("A%d", len(b.Settings.Accounts)+1)
		b.Settings.Accounts = append(b.Settings.Accounts, a)
		return a, nil
	}
	for i, x := range b.Settings.Accounts {
		if x.ID == a.ID {
			if x.Stage != a.Stage && b.accountUsed(a.ID) {
				return Account{}, fmt.Errorf("drawings are recorded on %q; its stage cannot change", x.Label)
			}
			b.Settings.Accounts[i] = a
			return a, nil
		}
	}
	return Account{}, fmt.Errorf("no account %q", a.ID)
}

func (b *Book) accountUsed(id string) bool {
	for _, e := range b.Entries {
		if e.Drawing != nil && e.Drawing.Account == id {
			return true
		}
	}
	return false
}

// PutUIN records the UIN for an account and financial year, replacing any
// earlier one for the same pair.
func (b *Book) PutUIN(u UIN, today Day) error {
	u.UIN = strings.TrimSpace(u.UIN)
	if _, ok := b.Settings.Account(u.Account); !ok {
		return fmt.Errorf("choose the account this UIN was generated for")
	}
	if u.UIN == "" {
		return fmt.Errorf("type the UIN shown on the DGFT portal")
	}
	g, err := eventDay(u.GeneratedOn, today)
	if err != nil {
		return fmt.Errorf("UIN generated on: %w", err)
	}
	if u.FY < 2025 || u.FY > 2100 {
		return fmt.Errorf("choose the financial year the UIN is for")
	}
	// A year's UIN may come after the year ends: FY 2025-26 credit had until
	// the first-year deadline (31 May 2026), later years have the window after
	// a disbursal on 31 March.
	r := b.Settings.Rules
	latest := MustDay(fmt.Sprintf("%d-03-31", u.FY+1)) + Day(r.UINWindowDays)
	if first, err := ParseDay(r.UINFirstYearDeadline); err == nil && u.FY == FirstSchemeFY && first > latest {
		latest = first
	}
	if g > latest {
		return fmt.Errorf("a UIN generated on %s is too late for FY %s credit: the latest that could count is %s", g.Human(), FYLabel(u.FY), latest.Human())
	}
	u.GeneratedOn = g.String()
	for i, x := range b.Settings.UINs {
		if x.Account == u.Account && x.FY == u.FY {
			b.Settings.UINs[i] = u
			return nil
		}
	}
	b.Settings.UINs = append(b.Settings.UINs, u)
	return nil
}

// SetHSList replaces the positive list. Every code must be six digits.
func (b *Book) SetHSList(source, version string, codes []string) error {
	seen := map[string]bool{}
	var out []string
	for i, c := range codes {
		c = NormaliseHS(c)
		if c == "" {
			continue
		}
		if !hsRe.MatchString(c) {
			return fmt.Errorf("item %d, %q, is not a six-digit HS code", i+1, c)
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Strings(out)
	b.Settings.HSList = HSList{Source: source, Version: version, Codes: out}
	return nil
}

// Normalise fills what an older or hand-edited file lacks.
func (b *Book) Normalise() {
	if b.Settings.Rules.Rates == nil {
		b.Settings.Rules = DefaultRules()
	}
	if b.Entries == nil {
		b.Entries = []Entry{}
	}
	if b.Settings.Accounts == nil {
		b.Settings.Accounts = []Account{}
	}
	if b.Settings.UINs == nil {
		b.Settings.UINs = []UIN{}
	}
	if b.Settings.HSList.Codes == nil {
		b.Settings.HSList.Codes = []string{}
	}
	if b.SettingsHistory == nil {
		b.SettingsHistory = []SettingsChange{}
	}
}

// New is an empty book with the default rules.
func New() *Book {
	b := &Book{}
	b.Normalise()
	return b
}

// CheckIntegrity refuses a data file whose log has been rearranged by hand:
// seqs must run 1, 2, 3 in order and every correction must point backwards.
func (b *Book) CheckIntegrity() error {
	for i, e := range b.Entries {
		if e.Seq != i+1 {
			return fmt.Errorf("entry %d in the file carries seq %d; the log has been edited by hand", i+1, e.Seq)
		}
		if e.Supersedes >= e.Seq {
			return fmt.Errorf("entry %d supersedes a later entry; the log has been edited by hand", e.Seq)
		}
	}
	return nil
}
