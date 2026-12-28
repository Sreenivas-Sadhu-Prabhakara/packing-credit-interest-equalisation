package credit

import (
	"fmt"
	"math/big"
	"sort"
)

// FirstSchemeFY is the financial year the subvention began in (2025-26), for
// which the UIN deadline is a fixed date rather than a window after disbursal.
const FirstSchemeFY = 2025

// denom turns principal-paise x basis-points x days into paise: x / 365 / 10000.
// The trade notice's arithmetic is a 365-day year, leap years included.
const denom = 365 * 10000

// Excluded counts days a drawing was outstanding but not counted, by reason.
type Excluded struct {
	Reason string `json:"reason"`
	Days   int    `json:"days"`
}

// DrawingClaim is one drawing's subvention working.
type DrawingClaim struct {
	Root           int        `json:"root"`
	OrderRef       string     `json:"orderRef"`
	AccountLabel   string     `json:"accountLabel"`
	Stage          string     `json:"stage"`
	Currency       string     `json:"currency"`
	HS             string     `json:"hs"`
	Date           string     `json:"date"`
	Due            string     `json:"due"`
	AmountMinor    int64      `json:"amountMinor"`
	Counted        bool       `json:"counted"`
	NotCounted     []string   `json:"notCounted"`
	DaysCounted    int        `json:"daysCounted"`
	Excluded       []Excluded `json:"excluded"`
	AccruedMinor   int64      `json:"accruedMinor"`
	ClaimableMinor int64      `json:"claimableMinor"`
	Notes          []string   `json:"notes"`
}

// ClaimLine is one drawing's subvention for one calendar month.
type ClaimLine struct {
	Drawing        int    `json:"drawing"`
	OrderRef       string `json:"orderRef"`
	Account        string `json:"account"`
	AccountLabel   string `json:"accountLabel"`
	Bank           string `json:"bank"`
	Stage          string `json:"stage"`
	UIN            string `json:"uin"`
	Month          string `json:"month"`
	FY             int    `json:"fy"`
	Days           int    `json:"days"`
	Rates          string `json:"rates"`
	AccruedMinor   int64  `json:"accruedMinor"`
	ClaimableMinor int64  `json:"claimableMinor"`
	UnderOnePaisa  bool   `json:"underOnePaisa"`
}

// AccountMonth totals the lines for one account and month: the figure a bank's
// monthly IEC-wise claim is made of.
type AccountMonth struct {
	Account        string `json:"account"`
	AccountLabel   string `json:"accountLabel"`
	Bank           string `json:"bank"`
	Stage          string `json:"stage"`
	UIN            string `json:"uin"`
	Month          string `json:"month"`
	FY             int    `json:"fy"`
	AccruedMinor   int64  `json:"accruedMinor"`
	ClaimableMinor int64  `json:"claimableMinor"`
}

// YearTotal is one financial year against the per-IEC cap.
type YearTotal struct {
	FY             int    `json:"fy"`
	Label          string `json:"label"`
	AccruedMinor   int64  `json:"accruedMinor"`
	CapMinor       int64  `json:"capMinor"`
	ClaimableMinor int64  `json:"claimableMinor"`
	OverCapMinor   int64  `json:"overCapMinor"`
	CapReachedOn   string `json:"capReachedOn"`
}

// Claim is the subvention working on the as-of date.
type Claim struct {
	AsOf         string         `json:"asOf"`
	Draft        bool           `json:"draft"`
	DraftReasons []string       `json:"draftReasons"`
	Drawings     []DrawingClaim `json:"drawings"`
	Lines        []ClaimLine    `json:"lines"`
	Accounts     []AccountMonth `json:"accounts"`
	Years        []YearTotal    `json:"years"`
	Basis        []string       `json:"basis"`
}

type cell struct {
	accrued, claimable *big.Int
	days               int
	rates              map[int64]bool
}

func newCell() *cell {
	return &cell{accrued: new(big.Int), claimable: new(big.Int), rates: map[int64]bool{}}
}

// ComputeClaim works out the interest subvention, day by day:
//
//	outstanding rupee principal (paise) x rate (bp) / 10000 / 365
//
// for every day a drawing is outstanding, from its disbursal day up to and
// including asOf, not counting the day it is repaid. A day counts only if
// every condition holds; each excluded day is counted against its reason.
// The per-IEC yearly cap is applied in day order: from the day the cap is
// reached, nothing more counts in that financial year.
func ComputeClaim(b *Book, asOf Day) Claim {
	s := b.Settings
	r := s.Rules
	pos := Replay(b, asOf)
	c := Claim{AsOf: asOf.String(), Drawings: []DrawingClaim{}, Lines: []ClaimLine{}, Accounts: []AccountMonth{}, Years: []YearTotal{}, DraftReasons: []string{}}
	start := r.SchemeStart()

	type dayItem struct {
		drawing int // index into c.Drawings
		month   string
		numer   int64 // paise x bp for this one day
		bp      int64
	}
	days := map[Day][]dayItem{}
	usedRates := map[int]bool{}
	anyEnhanced := false
	unchecked := 0 // counted drawings whose period nothing was checked against

	for _, v := range pos.Drawings {
		ov := Order{}
		for _, o := range pos.Orders {
			if o.Root == v.Drawing.Order {
				ov = o.Order
			}
		}
		dc := DrawingClaim{Root: v.Root, OrderRef: v.OrderRef, AccountLabel: v.AccountLabel, Stage: v.Stage, Currency: v.Drawing.Currency,
			HS: ov.HS, Date: v.Drawing.Date, Due: v.Due, AmountMinor: v.Drawing.AmountMinor, NotCounted: []string{}, Excluded: []Excluded{}, Notes: []string{}}
		if v.Drawing.Enhanced {
			anyEnhanced = true
		}
		disb := MustDay(v.Drawing.Date)
		if v.Drawing.Currency != "INR" {
			dc.NotCounted = append(dc.NotCounted, fmt.Sprintf("foreign-currency credit (%s) is not covered: the subvention is on rupee export credit only", v.Drawing.Currency))
		}
		if !s.MSMEAttested {
			dc.NotCounted = append(dc.NotCounted, "the exporter is not confirmed under Settings as an MSME holding a valid IEC and Udyam registration")
		}
		switch {
		case len(s.HSList.Codes) == 0:
			dc.NotCounted = append(dc.NotCounted, "no positive list of HS codes is loaded (Settings), so this tool cannot say whether HS "+ov.HS+" is covered")
		case !s.HSList.Has(ov.HS):
			dc.NotCounted = append(dc.NotCounted, fmt.Sprintf("HS %s is not in the loaded positive list (%s, %s)", ov.HS, s.HSList.Source, s.HSList.Version))
		}
		if disb < start {
			dc.NotCounted = append(dc.NotCounted, fmt.Sprintf("disbursed on %s, before the first rate in your table (%s); this tool does not count credit drawn before the scheme — ask your bank", disb.Human(), start.Human()))
		}
		idx := len(c.Drawings)
		excluded := map[string]int{}
		if len(dc.NotCounted) == 0 {
			dc.Counted = true
			if !v.Drawing.Enhanced && r.OrdinaryMaxDays == 0 {
				unchecked++
			}
			due := MustDay(v.Due)
			carried := false
			for d := disb; d <= asOf; d++ {
				out := v.Drawing.AmountMinor
				for _, a := range v.Applications {
					if MustDay(a.Date) <= d {
						out -= a.AmountMinor
					}
				}
				if out <= 0 {
					break
				}
				bp, row, ok := r.RateOn(d)
				if !ok {
					excluded["no rate in your table covers these days"]++
					continue
				}
				if d >= due && !r.CountPastDue { // repaid on the due date = exactly PeriodDays counted
					excluded["past the liquidation due date (Settings: not counted)"]++
					continue
				}
				u, ok := s.UINFor(v.Drawing.Account, d.FY())
				if !ok {
					excluded[fmt.Sprintf("no UIN recorded for FY %s on this account", FYLabel(d.FY()))]++
					continue
				}
				if d.FY() == disb.FY() {
					deadline := disb + Day(r.UINWindowDays)
					rule := fmt.Sprintf("within %d days of disbursal, by %s", r.UINWindowDays, deadline.Human())
					if disb.FY() == FirstSchemeFY {
						deadline = MustDay(r.UINFirstYearDeadline)
						rule = "by " + deadline.Human() + " for FY 2025-26 credit"
					}
					if g := MustDay(u.GeneratedOn); g > deadline {
						excluded[fmt.Sprintf("UIN for FY %s generated on %s, not %s", FYLabel(d.FY()), g.Human(), rule)]++
						continue
					}
				} else {
					carried = true
				}
				usedRates[row] = true
				days[d] = append(days[d], dayItem{drawing: idx, month: d.Month(), numer: out * bp, bp: bp})
				dc.DaysCounted++
			}
			if carried {
				dc.Notes = append(dc.Notes, "carried into a later financial year: a UIN for that year is required and was found, but its timing was not checked")
			}
		}
		for reason, n := range excluded {
			dc.Excluded = append(dc.Excluded, Excluded{Reason: reason, Days: n})
		}
		sort.Slice(dc.Excluded, func(i, j int) bool { return dc.Excluded[i].Reason < dc.Excluded[j].Reason })
		c.Drawings = append(c.Drawings, dc)
	}

	// Walk the days in order, applying the yearly cap.
	var order []Day
	for d := range days {
		order = append(order, d)
	}
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })
	capNumer := new(big.Int).Mul(big.NewInt(r.CapMinor), big.NewInt(denom))
	type lineKey struct {
		drawing int
		month   string
	}
	lines := map[lineKey]*cell{}
	perDrawing := map[int]*cell{}
	years := map[int]*cell{}
	capReached := map[int]Day{}
	for _, d := range order {
		fy := d.FY()
		y := years[fy]
		if y == nil {
			y = newCell()
			years[fy] = y
		}
		for _, it := range days[d] {
			n := big.NewInt(it.numer)
			room := new(big.Int).Sub(capNumer, y.claimable)
			take := n
			if room.Cmp(n) < 0 {
				take = room
				if _, done := capReached[fy]; !done {
					capReached[fy] = d
				}
			}
			y.accrued.Add(y.accrued, n)
			y.claimable.Add(y.claimable, take)
			k := lineKey{it.drawing, it.month}
			if lines[k] == nil {
				lines[k] = newCell()
			}
			lines[k].accrued.Add(lines[k].accrued, n)
			lines[k].claimable.Add(lines[k].claimable, take)
			lines[k].days++
			lines[k].rates[it.bp] = true
			if perDrawing[it.drawing] == nil {
				perDrawing[it.drawing] = newCell()
			}
			perDrawing[it.drawing].accrued.Add(perDrawing[it.drawing].accrued, n)
			perDrawing[it.drawing].claimable.Add(perDrawing[it.drawing].claimable, take)
		}
	}
	for i, pc := range perDrawing {
		c.Drawings[i].AccruedMinor = divHalfUp(pc.accrued, denom)
		c.Drawings[i].ClaimableMinor = divHalfUp(pc.claimable, denom)
	}

	type amKey struct {
		account, month string
	}
	am := map[amKey]*cell{}
	for k, ce := range lines {
		dv := pos.Drawings[k.drawing]
		acct, _ := s.Account(dv.Drawing.Account)
		fy := MustDay(k.month + "-01").FY()
		u, _ := s.UINFor(acct.ID, fy)
		var rates []int64
		for bp := range ce.rates {
			rates = append(rates, bp)
		}
		sort.Slice(rates, func(i, j int) bool { return rates[i] < rates[j] })
		rt := ""
		for i, bp := range rates {
			if i > 0 {
				rt += ", "
			}
			rt += FormatBP(bp)
		}
		line := ClaimLine{Drawing: dv.Root, OrderRef: dv.OrderRef, Account: acct.ID, AccountLabel: acct.Label, Bank: acct.Bank, Stage: acct.Stage,
			UIN: u.UIN, Month: k.month, FY: fy, Days: ce.days, Rates: rt,
			AccruedMinor: divHalfUp(ce.accrued, denom), ClaimableMinor: divHalfUp(ce.claimable, denom)}
		line.UnderOnePaisa = line.AccruedMinor == 0 && ce.accrued.Sign() > 0
		c.Lines = append(c.Lines, line)
		ak := amKey{acct.ID, k.month}
		if am[ak] == nil {
			am[ak] = newCell()
		}
		am[ak].accrued.Add(am[ak].accrued, ce.accrued)
		am[ak].claimable.Add(am[ak].claimable, ce.claimable)
	}
	sort.Slice(c.Lines, func(i, j int) bool {
		a, b := c.Lines[i], c.Lines[j]
		if a.Month != b.Month {
			return a.Month < b.Month
		}
		if a.Account != b.Account {
			return a.Account < b.Account
		}
		return a.Drawing < b.Drawing
	})
	for k, ce := range am {
		acct, _ := s.Account(k.account)
		fy := MustDay(k.month + "-01").FY()
		u, _ := s.UINFor(acct.ID, fy)
		c.Accounts = append(c.Accounts, AccountMonth{Account: acct.ID, AccountLabel: acct.Label, Bank: acct.Bank, Stage: acct.Stage, UIN: u.UIN,
			Month: k.month, FY: fy, AccruedMinor: divHalfUp(ce.accrued, denom), ClaimableMinor: divHalfUp(ce.claimable, denom)})
	}
	sort.Slice(c.Accounts, func(i, j int) bool {
		if c.Accounts[i].Month != c.Accounts[j].Month {
			return c.Accounts[i].Month < c.Accounts[j].Month
		}
		return c.Accounts[i].Account < c.Accounts[j].Account
	})
	for fy, y := range years {
		yt := YearTotal{FY: fy, Label: FYLabel(fy), CapMinor: r.CapMinor, AccruedMinor: divHalfUp(y.accrued, denom), ClaimableMinor: divHalfUp(y.claimable, denom)}
		yt.OverCapMinor = yt.AccruedMinor - yt.ClaimableMinor
		if d, ok := capReached[fy]; ok {
			yt.CapReachedOn = d.String()
		}
		c.Years = append(c.Years, yt)
	}
	sort.Slice(c.Years, func(i, j int) bool { return c.Years[i].FY < c.Years[j].FY })

	// DRAFT until every figure the working depends on is confirmed.
	for i, row := range r.Rates {
		if !row.Confirmed && (usedRates[i] || len(usedRates) == 0) {
			c.DraftReasons = append(c.DraftReasons, fmt.Sprintf("the rate %s from %s is not confirmed against the current notification", FormatBP(row.BP), row.From))
		}
	}
	if !r.CapConfirmed {
		c.DraftReasons = append(c.DraftReasons, "the yearly cap of "+FormatAmount(r.CapMinor, "INR")+" is not confirmed")
	}
	if !r.UINConfirmed {
		c.DraftReasons = append(c.DraftReasons, "the UIN timing rule is not confirmed (it comes from a secondary report of Trade Notice 13/2026-27)")
	}
	if unchecked > 0 {
		// The due date cuts off the days counted, and credit longer than the bank may allow does not qualify (TN 20/2025-26, HBP X.1(b)).
		c.DraftReasons = append(c.DraftReasons, fmt.Sprintf("the longest credit period on new credit is not set under Settings, so the period of %d counted drawing(s) was not checked", unchecked))
	}
	if anyEnhanced && !r.EnhancedConfirmed {
		c.DraftReasons = append(c.DraftReasons, "the enhanced 450-day period used on some drawings is not confirmed")
	}
	if len(s.HSList.Codes) == 0 {
		c.DraftReasons = append(c.DraftReasons, "no positive HS list is loaded")
	}
	if !s.MSMEAttested {
		c.DraftReasons = append(c.DraftReasons, "MSME status (valid IEC and Udyam registration) is not confirmed")
	}
	c.Draft = len(c.DraftReasons) > 0
	c.Basis = []string{
		"Subvention per day = outstanding rupee principal × rate ÷ 365. Days counted from the disbursal day up to and including the as-of date; the day a drawing is repaid is not counted.",
		"Each line is rounded to the nearest paisa, half a paisa up. Totals are rounded from the exact sum, so lines can differ from their total by under a paisa each.",
		"Yearly cap per exporter (IEC): " + FormatAmount(r.CapMinor, "INR") + ", applied in day order across all accounts; from the day it is reached nothing more counts in that financial year. When several drawings share that day, the earliest drawing takes what is left.",
		"Days past the due date: " + map[bool]string{true: "counted (your setting)", false: "not counted (default; the trade notice does not say)"}[r.CountPastDue] + ".",
		"This is a working sheet in this tool's own layout. It is not the RBI or DGFT claim format. Banks pass the subvention on upfront and claim it from RBI; use this to check what your bank passed on.",
	}
	return c
}
