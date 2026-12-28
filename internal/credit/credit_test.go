package credit

import (
	"bytes"
	"strings"
	"testing"
)

const today = "2027-06-30"

// fixture: one MSME exporter, a packing-credit account with UINs for two
// years, the DGFT list loaded and every figure confirmed.
func fixture(t *testing.T) *Book {
	t.Helper()
	b := New()
	b.Settings.MSMEAttested = true
	if _, err := b.PutAccount(Account{Label: "SBI PC", Bank: "State Bank", Stage: "pre"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PutAccount(Account{Label: "SBI bills", Bank: "State Bank", Stage: "post"}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []UIN{{"A1", 2025, "UIN-25", "2026-01-05"}, {"A1", 2026, "UIN-26", "2026-04-01"}, {"A2", 2026, "UIN-26P", "2026-04-01"}} {
		if err := b.PutUIN(u, MustDay(today)); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.SetHSList(DGFTListSource, DGFTListVersion, DGFTList()); err != nil {
		t.Fatal(err)
	}
	b.Settings.Rules.Rates[0].Confirmed = true
	b.Settings.Rules.CapConfirmed, b.Settings.Rules.UINConfirmed, b.Settings.Rules.EnhancedConfirmed = true, true, true
	b.Settings.Rules.OrdinaryMaxDays = 365 // as typed from a sanction letter
	return b
}

func must(t *testing.T, b *Book, e Entry) Entry {
	t.Helper()
	out, err := b.Append(e, MustDay(today), "2027-06-30T10:00:00Z")
	if err != nil {
		t.Fatalf("append %s: %v", e.Kind, err)
	}
	return out
}

func order(t *testing.T, b *Book, ref, currency string, value, dp int64) int {
	return must(t, b, Entry{Kind: KindOrder, Order: &Order{Ref: ref, Buyer: "Buyer", Date: "2026-01-02", Currency: currency, ValueMinor: value, DPValueINRMinor: dp, MarginBP: 1000, HS: "610910"}}).Seq
}

func draw(t *testing.T, b *Book, ord int, acct, date, cur string, amt int64, days int) int {
	return must(t, b, Entry{Kind: KindDrawing, Drawing: &Drawing{Order: ord, Account: acct, Date: date, Currency: cur, AmountMinor: amt, INREquivalentMinor: amt * 90, PeriodDays: days}}).Seq
}

func liquidate(t *testing.T, b *Book, ord int, date, stage, cur string, amt int64, target int) int {
	return must(t, b, Entry{Kind: KindLiquidation, Liquidation: &Liquidation{Order: ord, Date: date, Stage: stage, Currency: cur, AmountMinor: amt, Kind: "proceeds", Ref: "BRC1", Target: target}}).Seq
}

func drawingView(p Position, root int) DrawingView {
	for _, d := range p.Drawings {
		if d.Root == root {
			return d
		}
	}
	return DrawingView{}
}

func hasWarning(p Position, prefix string) bool {
	for _, w := range p.Warnings {
		if strings.HasPrefix(w.Key, prefix) {
			return true
		}
	}
	return false
}

// Trap 25: a comma is a separator only where it is well formed.
func TestParseAmountCommas(t *testing.T) {
	good := map[string]int64{"1,00,000": 1_00_000_00, "100,000": 1_00_000_00, "12,34,567.8": 1234567_80, "Rs. 5,000": 5000_00, "₹ 2.5": 250, "1000": 1000_00}
	for in, want := range good {
		got, err := ParseAmount(in)
		if err != nil || got != want {
			t.Errorf("ParseAmount(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"1,5", "1,00,00", "80,50", "1,0000", "", "-5", "1.234", "12a"} {
		if got, err := ParseAmount(in); err == nil {
			t.Errorf("ParseAmount(%q) = %d; want refusal", in, got)
		}
	}
	if bp, err := ParseBP("2.75%"); err != nil || bp != 275 {
		t.Errorf("ParseBP = %d, %v", bp, err)
	}
	if FormatAmount(1234567_89, "INR") != "INR 12,34,567.89" {
		t.Error(FormatAmount(1234567_89, "INR"))
	}
}

// Hand calculation: Rs 10,00,000 drawn 1 April 2026, repaid 1 May 2026.
// 30 days (1 to 30 April). 10,00,000 x 2.75% x 30 / 365 = 2,260.2739... = Rs 2,260.27.
func TestSubventionHandCalculation(t *testing.T) {
	b := fixture(t)
	o := order(t, b, "PO-1", "INR", 20_00_000_00, 0)
	d := draw(t, b, o, "A1", "2026-04-01", "INR", 10_00_000_00, 90)
	liquidate(t, b, o, "2026-05-01", "pre", "INR", 10_00_000_00, 0)
	c := ComputeClaim(b, MustDay(today))
	if c.Draft {
		t.Fatalf("all figures confirmed, claim still draft: %v", c.DraftReasons)
	}
	dc := c.Drawings[0]
	if dc.Root != d || !dc.Counted || dc.DaysCounted != 30 || dc.AccruedMinor != 226027 {
		t.Fatalf("got %+v; want 30 days, 226027 paise", dc)
	}
	if len(c.Lines) != 1 || c.Lines[0].Month != "2026-04" || c.Lines[0].UIN != "UIN-26" || c.Years[0].ClaimableMinor != 226027 {
		t.Fatalf("lines %+v years %+v", c.Lines, c.Years)
	}
}

// Misleading way 1: subvention shown for credit that is not covered.
func TestSubventionGates(t *testing.T) {
	b := fixture(t)
	usd := order(t, b, "PO-USD", "USD", 50_000_00, 40_00_000_00)
	pcfc := draw(t, b, usd, "A1", "2026-04-01", "USD", 10_000_00, 90)
	c := ComputeClaim(b, MustDay(today))
	if c.Drawings[0].Root != pcfc || c.Drawings[0].Counted || !strings.Contains(c.Drawings[0].NotCounted[0], "foreign-currency") {
		t.Fatalf("PCFC must not be counted: %+v", c.Drawings[0])
	}

	// HS not in the list says "not in the loaded list", never "ineligible".
	b = fixture(t)
	o := must(t, b, Entry{Kind: KindOrder, Order: &Order{Ref: "X", Date: "2026-01-02", Currency: "INR", ValueMinor: 100_00, HS: "999999"}}).Seq
	draw(t, b, o, "A1", "2026-04-01", "INR", 100_00, 30)
	c = ComputeClaim(b, MustDay(today))
	if c.Drawings[0].Counted || !strings.Contains(c.Drawings[0].NotCounted[0], "not in the loaded positive list") {
		t.Fatalf("%+v", c.Drawings[0])
	}

	// No list at all: say so, and the claim is DRAFT.
	b.Settings.HSList = HSList{Codes: []string{}}
	c = ComputeClaim(b, MustDay(today))
	if !c.Draft || !strings.Contains(c.Drawings[0].NotCounted[0], "no positive list") {
		t.Fatalf("%+v", c)
	}

	// Not an MSME.
	b = fixture(t)
	b.Settings.MSMEAttested = false
	o = order(t, b, "PO-1", "INR", 20_00_000_00, 0)
	draw(t, b, o, "A1", "2026-04-01", "INR", 10_00_000_00, 90)
	if c := ComputeClaim(b, MustDay(today)); c.Drawings[0].Counted || !c.Draft {
		t.Fatal("non-MSME counted")
	}

	// Drawn before the scheme began.
	b = fixture(t)
	o = order(t, b, "PO-1", "INR", 20_00_000_00, 0)
	draw(t, b, o, "A1", "2025-12-20", "INR", 10_00_000_00, 90)
	if c := ComputeClaim(b, MustDay(today)); c.Drawings[0].Counted {
		t.Fatal("pre-scheme drawing counted")
	}
}

func TestUINRules(t *testing.T) {
	// No UIN for the year: days excluded, with the reason.
	b := fixture(t)
	b.Settings.UINs = b.Settings.UINs[:1] // only FY 2025-26
	o := order(t, b, "PO-1", "INR", 20_00_000_00, 0)
	draw(t, b, o, "A1", "2026-04-01", "INR", 10_00_000_00, 90)
	liquidate(t, b, o, "2026-05-01", "pre", "INR", 10_00_000_00, 0)
	c := ComputeClaim(b, MustDay(today))
	if c.Drawings[0].DaysCounted != 0 || c.Drawings[0].Excluded[0].Days != 30 || !strings.Contains(c.Drawings[0].Excluded[0].Reason, "no UIN") {
		t.Fatalf("%+v", c.Drawings[0])
	}

	// UIN generated 19 days after disbursal in FY 2026-27: over the 15-day window.
	if err := b.PutUIN(UIN{"A1", 2026, "LATE", "2026-04-20"}, MustDay(today)); err != nil {
		t.Fatal(err)
	}
	c = ComputeClaim(b, MustDay(today))
	if c.Drawings[0].DaysCounted != 0 || !strings.Contains(c.Drawings[0].Excluded[0].Reason, "within 15 days") {
		t.Fatalf("%+v", c.Drawings[0])
	}

	// FY 2025-26 credit: UIN by 31 May 2026 is in time.
	b = fixture(t)
	if err := b.PutUIN(UIN{"A1", 2025, "UIN-25", "2026-05-31"}, MustDay(today)); err != nil { // through the real path, not by hand
		t.Fatal(err)
	}
	o = order(t, b, "PO-1", "INR", 20_00_000_00, 0)
	draw(t, b, o, "A1", "2026-02-01", "INR", 10_00_000_00, 90)
	liquidate(t, b, o, "2026-02-11", "pre", "INR", 10_00_000_00, 0)
	if c := ComputeClaim(b, MustDay(today)); c.Drawings[0].DaysCounted != 10 {
		t.Fatalf("%+v", c.Drawings[0])
	}
}

// Misleading way 5: days split across 31 March; each year needs its own UIN.
func TestFinancialYearSplit(t *testing.T) {
	b := fixture(t)
	o := order(t, b, "PO-1", "INR", 20_00_000_00, 0)
	draw(t, b, o, "A1", "2026-03-20", "INR", 10_00_000_00, 90)
	liquidate(t, b, o, "2026-04-10", "pre", "INR", 10_00_000_00, 0)
	c := ComputeClaim(b, MustDay(today))
	if len(c.Years) != 2 || c.Drawings[0].DaysCounted != 21 {
		t.Fatalf("%+v %+v", c.Years, c.Drawings[0])
	}
	// 12 days in March (20-31), 9 in April (1-9). 1e8 x 275 x 12 / 3.65e6 = 90410.96 -> 90411.
	if c.Years[0].AccruedMinor != 90411 || c.Years[1].AccruedMinor != 67808 {
		t.Fatalf("%+v", c.Years)
	}
	if len(c.Drawings[0].Notes) == 0 {
		t.Fatal("carried-over UIN timing not flagged as unchecked")
	}
}

// Misleading way 5: the yearly cap stops the claim, in day order.
func TestYearlyCap(t *testing.T) {
	b := fixture(t)
	o := order(t, b, "PO-BIG", "INR", MaxMinor, 0)
	draw(t, b, o, "A1", "2026-04-01", "INR", MaxMinor*9/10, 365)
	c := ComputeClaim(b, MustDay("2026-09-30"))
	y := c.Years[0]
	if y.ClaimableMinor != y.CapMinor || y.OverCapMinor <= 0 || y.CapReachedOn == "" {
		t.Fatalf("%+v", y)
	}
	// Rs 90 crore x 2.75% / 365 = Rs 67,808.22 a day: 50 lakh is reached on day 74, 13 June 2026.
	if y.CapReachedOn != "2026-06-13" {
		t.Fatalf("cap reached on %s", y.CapReachedOn)
	}
}

func TestPastDueNotCounted(t *testing.T) {
	b := fixture(t)
	o := order(t, b, "PO-1", "INR", 20_00_000_00, 0)
	draw(t, b, o, "A1", "2026-04-01", "INR", 10_00_000_00, 10)
	c := ComputeClaim(b, MustDay("2026-04-30"))
	if c.Drawings[0].DaysCounted != 10 {
		t.Fatalf("%+v", c.Drawings[0])
	}
	p := Replay(b, MustDay("2026-04-30"))
	if p.Drawings[0].Status != "overdue" || p.Drawings[0].DaysToDue != -19 || !hasWarning(p, "overdue:") {
		t.Fatalf("%+v", p.Drawings[0])
	}
	// Repaid on the due date: on time, exactly the period counted.
	liquidate(t, b, o, "2026-04-11", "pre", "INR", 10_00_000_00, 0)
	p = Replay(b, MustDay("2026-04-30"))
	if p.Drawings[0].Status != "liquidated" {
		t.Fatalf("%+v", p.Drawings[0])
	}
	b.Settings.Rules.CountPastDue = true
	if c := ComputeClaim(b, MustDay("2026-04-30")); c.Drawings[0].DaysCounted != 10 {
		t.Fatal("repaid on day 10 must count 10 days either way")
	}
}

// Misleading way 3: money liquidates the right advance, or says it did not.
func TestLiquidationMatching(t *testing.T) {
	b := fixture(t)
	o := order(t, b, "PO-1", "INR", 50_00_000_00, 0)
	o2 := order(t, b, "PO-2", "INR", 50_00_000_00, 0)
	d1 := draw(t, b, o, "A1", "2026-04-01", "INR", 4_00_000_00, 180)
	d2 := draw(t, b, o, "A1", "2026-04-10", "INR", 3_00_000_00, 180)
	other := draw(t, b, o2, "A1", "2026-04-01", "INR", 5_00_000_00, 180)
	d3 := draw(t, b, o, "A1", "2026-06-01", "INR", 2_00_000_00, 180)

	// 5 lakh on 1 May: oldest first on the same order; d3 is later, other order untouched.
	l := liquidate(t, b, o, "2026-05-01", "pre", "INR", 5_00_000_00, 0)
	p := Replay(b, MustDay(today))
	if drawingView(p, d1).OutstandingMn != 0 || drawingView(p, d2).OutstandingMn != 2_00_000_00 || drawingView(p, d3).OutstandingMn != 2_00_000_00 || drawingView(p, other).OutstandingMn != 5_00_000_00 {
		t.Fatalf("%+v", p.Drawings)
	}

	// Named target goes first.
	b2 := fixture(t)
	o = order(t, b2, "PO-1", "INR", 50_00_000_00, 0)
	d1 = draw(t, b2, o, "A1", "2026-04-01", "INR", 4_00_000_00, 180)
	d2 = draw(t, b2, o, "A1", "2026-04-10", "INR", 3_00_000_00, 180)
	liquidate(t, b2, o, "2026-05-01", "pre", "INR", 3_00_000_00, d2)
	p = Replay(b2, MustDay(today))
	if drawingView(p, d2).OutstandingMn != 0 || drawingView(p, d1).OutstandingMn != 4_00_000_00 {
		t.Fatalf("%+v", p.Drawings)
	}

	// Surplus is reported, not moved to another order.
	liquidate(t, b2, o, "2026-05-02", "pre", "INR", 5_00_000_00, 0)
	p = Replay(b2, MustDay(today))
	if !hasWarning(p, "surplus:") || p.Liquidations[1].SurplusMinor != 1_00_000_00 {
		t.Fatalf("%+v", p.Liquidations)
	}

	// Wrong stage repays nothing, loudly.
	liquidate(t, b2, o, "2026-05-03", "post", "INR", 1_00_000_00, 0)
	if p = Replay(b2, MustDay(today)); !hasWarning(p, "unmatched:") {
		t.Fatal("unmatched liquidation was silent")
	}
	_ = l
}

// Trap 16: a liquidation recorded late gives the same result as one recorded in order.
func TestReplayOrderIndependent(t *testing.T) {
	build := func(late bool) Position {
		b := fixture(t)
		o := order(t, b, "PO-1", "INR", 50_00_000_00, 0)
		draw(t, b, o, "A1", "2026-04-01", "INR", 4_00_000_00, 180)
		if !late {
			liquidate(t, b, o, "2026-04-20", "pre", "INR", 1_00_000_00, 0)
		}
		draw(t, b, o, "A1", "2026-05-01", "INR", 3_00_000_00, 180)
		liquidate(t, b, o, "2026-06-01", "pre", "INR", 4_00_000_00, 0)
		if late {
			liquidate(t, b, o, "2026-04-20", "pre", "INR", 1_00_000_00, 0)
		}
		return Replay(b, MustDay(today))
	}
	a, b := build(false), build(true)
	for i := range a.Drawings {
		if a.Drawings[i].OutstandingMn != b.Drawings[i].OutstandingMn || a.Drawings[i].LiquidatedOn != b.Drawings[i].LiquidatedOn {
			t.Fatalf("in order %+v\nlate %+v", a.Drawings[i], b.Drawings[i])
		}
	}
	if a.Drawings[0].OutstandingMn != 0 || a.Drawings[1].OutstandingMn != 2_00_000_00 {
		t.Fatalf("%+v", a.Drawings)
	}
}

// Misleading way 2: drawing power headroom never overstated.
func TestDrawingPower(t *testing.T) {
	b := fixture(t)
	// USD order valued by the bank at Rs 40 lakh, 10% margin: DP Rs 36 lakh.
	o := order(t, b, "PO-USD", "USD", 50_000_00, 40_00_000_00)
	d := draw(t, b, o, "A1", "2026-04-01", "USD", 30_000_00, 90) // INR equivalent 27 lakh (x90)
	draw(t, b, o, "A1", "2026-04-02", "INR", 8_00_000_00, 90)
	p := Replay(b, MustDay(today))
	ov := p.Orders[0]
	if ov.EligibleMinor != 36_00_000_00 || ov.DrawnMinor != 35_00_000_00 || ov.Over {
		t.Fatalf("%+v", ov)
	}
	// Repaying a drawing does not restore headroom here (conservative).
	liquidate(t, b, o, "2026-04-03", "pre", "USD", 30_000_00, d)
	draw(t, b, o, "A1", "2026-04-04", "INR", 2_00_000_00, 90)
	p = Replay(b, MustDay(today))
	if !p.Orders[0].Over || !hasWarning(p, "overdp:") {
		t.Fatalf("%+v", p.Orders[0])
	}
	// Post-shipment drawings do not use packing-credit drawing power.
	b = fixture(t)
	o = order(t, b, "PO-1", "INR", 10_00_000_00, 0)
	draw(t, b, o, "A2", "2026-04-01", "INR", 10_00_000_00, 90)
	if p := Replay(b, MustDay(today)); p.Orders[0].DrawnMinor != 0 {
		t.Fatal("post-shipment drawing counted against DP")
	}
	// Rounded down, never up.
	b = fixture(t)
	must(t, b, Entry{Kind: KindOrder, Order: &Order{Ref: "R", Date: "2026-01-02", Currency: "INR", ValueMinor: 999, MarginBP: 1250, HS: "610910"}})
	if p := Replay(b, MustDay(today)); p.Orders[0].EligibleMinor != 874 {
		t.Fatalf("%d", p.Orders[0].EligibleMinor)
	}
}

// Misleading way 4: credit periods and the 450-day window.
func TestCreditPeriod(t *testing.T) {
	b := fixture(t)
	o := order(t, b, "PO-1", "INR", 50_00_000_00, 0)
	ok := func(date string, days int, enhanced bool) error {
		_, err := b.Append(Entry{Kind: KindDrawing, Drawing: &Drawing{Order: o, Account: "A1", Date: date, Currency: "INR", AmountMinor: 100, PeriodDays: days, Enhanced: enhanced}}, MustDay(today), "now")
		return err
	}
	if err := ok("2026-07-01", 450, true); err == nil || !strings.Contains(err.Error(), "30 June 2026") {
		t.Fatalf("enhanced after 30 June accepted: %v", err)
	}
	if err := ok("2026-06-30", 450, true); err != nil {
		t.Fatal(err)
	}
	if err := ok("2026-06-30", 451, true); err == nil {
		t.Fatal("451 days accepted")
	}
	b.Settings.Rules.OrdinaryMaxDays = 360
	if err := ok("2026-08-01", 400, false); err == nil {
		t.Fatal("over ordinary maximum accepted")
	}
	if err := ok("2026-08-01", 360, false); err != nil {
		t.Fatal(err)
	}
	b.Settings.Rules.OrdinaryMaxDays = 0
	if err := ok("2026-08-02", 400, false); err != nil {
		t.Fatal(err)
	}
	p := Replay(b, MustDay(today))
	last := p.Drawings[len(p.Drawings)-1]
	if len(last.Notes) == 0 || !strings.Contains(last.Notes[0], "not set") {
		t.Fatalf("unset ordinary maximum not flagged: %+v", last)
	}
	if err := ok("2027-07-01", 30, false); err == nil {
		t.Fatal("future disbursal accepted")
	}
	// Review fix: with no maximum set, a 400-day period on credit drawn after
	// 30 June 2026 was accepted with only a note, and the claim was not DRAFT.
	if c := ComputeClaim(b, MustDay(today)); !c.Draft || !strings.Contains(strings.Join(c.DraftReasons, ";"), "longest credit period") {
		t.Fatalf("unchecked periods did not make the claim DRAFT: %v", c.DraftReasons)
	}
	// Setting the maximum afterwards names the drawing that is now over it.
	b.Settings.Rules.OrdinaryMaxDays = 360
	if !hasWarning(Replay(b, MustDay(today)), "period:") {
		t.Fatal("a drawing over the ordinary maximum set later was not flagged")
	}
}

// Misleading way 6 and trap 24: corrections, voids and what they leave behind.
func TestCorrectionsAndConsequences(t *testing.T) {
	b := fixture(t)
	o := order(t, b, "PO-1", "INR", 10_00_000_00, 0)
	if _, err := b.Append(Entry{Kind: KindOrder, Order: &Order{Ref: "po 1", Date: "2026-01-02", Currency: "INR", ValueMinor: 1, HS: "610910"}}, MustDay(today), "now"); err == nil {
		t.Fatal("look-alike order reference accepted")
	}
	d := draw(t, b, o, "A1", "2026-04-01", "INR", 8_00_000_00, 90)
	liquidate(t, b, o, "2026-05-01", "pre", "INR", 8_00_000_00, 0)

	// A correction needs a reason, keeps the original, and the latest version counts.
	corr := Entry{Kind: KindOrder, Supersedes: o, Order: &Order{Ref: "PO-1", Date: "2026-01-02", Currency: "INR", ValueMinor: 5_00_000_00, MarginBP: 1000, HS: "610910"}}
	if _, err := b.Append(corr, MustDay(today), "now"); err == nil {
		t.Fatal("correction without reason accepted")
	}
	before := Replay(b, MustDay(today))
	corr.Reason = "value typed wrong"
	must(t, b, corr)
	after := Replay(b, MustDay(today))
	nw := NewWarnings(before, after)
	if len(nw) != 1 || !strings.HasPrefix(nw[0].Key, "overdp:") {
		t.Fatalf("lowering the order value must name the drawing power breach: %+v", nw)
	}
	if len(b.Entries) != 4 || b.Entries[0].Order.ValueMinor != 10_00_000_00 {
		t.Fatal("the original entry was changed")
	}

	// Voiding the order with drawings on it is refused.
	if _, err := b.Append(Entry{Kind: KindVoid, Supersedes: o, Reason: "x"}, MustDay(today), "now"); err == nil {
		t.Fatal("voided an order that has drawings")
	}
	// Voiding the drawing turns its liquidation into unmatched money, named.
	before = Replay(b, MustDay(today))
	must(t, b, Entry{Kind: KindVoid, Supersedes: d, Reason: "entered twice"})
	nw = NewWarnings(before, Replay(b, MustDay(today)))
	if len(nw) != 1 || !strings.HasPrefix(nw[0].Key, "unmatched:") {
		t.Fatalf("%+v", nw)
	}
	if _, err := b.Append(Entry{Kind: KindDrawing, Supersedes: d, Reason: "x", Drawing: &Drawing{}}, MustDay(today), "now"); err == nil {
		t.Fatal("corrected a voided entry")
	}
	// A correction may not change kind, and may not point at a correction.
	if _, err := b.Append(Entry{Kind: KindDrawing, Supersedes: o, Reason: "x", Drawing: &Drawing{}}, MustDay(today), "now"); err == nil {
		t.Fatal("kind changed by correction")
	}
	if _, err := b.Append(Entry{Kind: KindOrder, Supersedes: 4, Reason: "x", Order: corr.Order}, MustDay(today), "now"); err == nil {
		t.Fatal("superseded a correction")
	}
}

// Trap 3: a changed figure loses its confirmation; the claim is DRAFT until confirmed.
func TestRulesConfirmation(t *testing.T) {
	old := DefaultRules()
	old.CapConfirmed, old.Rates[0].Confirmed = true, true
	next := old
	next.Rates = append([]RateRow(nil), old.Rates...)
	next.CapMinor = 60_00_000_00
	next.Rates[0].BP = 300
	got := Reconfirm(old, next)
	if got.CapConfirmed || got.Rates[0].Confirmed {
		t.Fatal("changed figures kept their confirmation")
	}
	same := Reconfirm(old, old)
	if !same.CapConfirmed || !same.Rates[0].Confirmed {
		t.Fatal("unchanged figures lost their confirmation")
	}
	if len(Changes(old, next)) != 2 {
		t.Fatalf("%v", Changes(old, next))
	}
	if c := ComputeClaim(New(), MustDay(today)); !c.Draft || len(c.DraftReasons) < 4 {
		t.Fatalf("default rules must be draft: %v", c.DraftReasons)
	}
	bad := DefaultRules()
	bad.Rates = append(bad.Rates, RateRow{From: "2026-06-01", BP: 300})
	if bad.Validate() == nil {
		t.Fatal("overlapping rate rows accepted")
	}
	bad = DefaultRules()
	bad.Rates[0].BP = 27500
	if bad.Validate() == nil {
		t.Fatal("2.75 typed as 275% accepted")
	}
}

func TestRateChangeMidPeriod(t *testing.T) {
	b := fixture(t)
	b.Settings.Rules.Rates = []RateRow{{From: "2026-01-02", To: "2026-04-15", BP: 275, Confirmed: true}, {From: "2026-04-16", BP: 300, Confirmed: true}}
	o := order(t, b, "PO-1", "INR", 20_00_000_00, 0)
	draw(t, b, o, "A1", "2026-04-01", "INR", 10_00_000_00, 90)
	liquidate(t, b, o, "2026-05-01", "pre", "INR", 10_00_000_00, 0)
	c := ComputeClaim(b, MustDay(today))
	// 15 days at 275 + 15 at 300: 1e8 x (275x15 + 300x15) / 3.65e6 = 236301.37 -> 236301
	if c.Drawings[0].AccruedMinor != 236301 || c.Lines[0].Rates != "2.75%, 3%" {
		t.Fatalf("%+v %+v", c.Drawings[0], c.Lines[0])
	}
}

func TestDGFTListAndHS(t *testing.T) {
	codes := DGFTList()
	if len(codes) != 4185 || codes[0] != "030111" || codes[len(codes)-1] != "970690" {
		t.Fatalf("%d codes, %s..%s", len(codes), codes[0], codes[len(codes)-1])
	}
	b := New()
	if err := b.SetHSList("me", "today", []string{"6109.10", "610910", "12"}); err == nil {
		t.Fatal("a two-digit code accepted")
	}
	if err := b.SetHSList("me", "today", []string{"6109.10", "610910"}); err != nil || len(b.Settings.HSList.Codes) != 1 {
		t.Fatal(err)
	}
}

func TestClaimCSV(t *testing.T) {
	b := fixture(t)
	b.Settings.Rules.CapConfirmed = false
	if _, err := b.PutAccount(Account{ID: "A1", Label: "=HYPERLINK(1)", Bank: "State Bank", Stage: "pre"}); err != nil {
		t.Fatal(err)
	}
	o := order(t, b, "PO-1", "INR", 20_00_000_00, 0)
	draw(t, b, o, "A1", "2026-04-01", "INR", 10_00_000_00, 90)
	liquidate(t, b, o, "2026-05-01", "pre", "INR", 10_00_000_00, 0)
	var buf bytes.Buffer
	if err := WriteClaimCSV(&buf, ComputeClaim(b, MustDay(today))); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.HasPrefix(strings.TrimLeft(out, "\""), "DRAFT") || !strings.Contains(out, "NOT the RBI or DGFT claim format") || !strings.Contains(out, "2260.27") || strings.Contains(out, ",=HYPERLINK") {
		t.Fatal(out)
	}
}

func TestIntegrityAndUIN(t *testing.T) {
	b := fixture(t)
	order(t, b, "PO-1", "INR", 1_00, 0)
	b.Entries[0].Seq = 7
	if b.CheckIntegrity() == nil {
		t.Fatal("rearranged log accepted")
	}
	// Review fix: TN 13/2026-27 lets FY 2025-26 credit use a UIN generated up
	// to 31 May 2026, after that year ended; refusing it dropped every FY
	// 2025-26 day on the account as "no UIN recorded".
	if err := b.PutUIN(UIN{"A1", 2025, "U", "2026-05-31"}, MustDay(today)); err != nil {
		t.Fatalf("FY 2025-26 UIN generated by 31 May 2026 refused: %v", err)
	}
	if err := b.PutUIN(UIN{"A1", 2025, "U", "2026-06-01"}, MustDay(today)); err == nil {
		t.Fatal("FY 2025-26 UIN generated after 31 May 2026 accepted")
	}
	if err := b.PutUIN(UIN{"A1", 2026, "U", "2027-04-15"}, MustDay(today)); err != nil {
		t.Fatalf("FY 2026-27 UIN within 15 days of a 31 March disbursal refused: %v", err)
	}
	if err := b.PutUIN(UIN{"A1", 2026, "U", "2027-04-16"}, MustDay(today)); err == nil {
		t.Fatal("FY 2026-27 UIN past any 15-day window accepted")
	}
	if _, err := b.PutAccount(Account{Label: "sbi-pc", Bank: "x", Stage: "pre"}); err == nil {
		t.Fatal("look-alike account label accepted")
	}
}

// Review fixes: a running-account drawing dated before its order vanished
// from position and claim for any as-of day in between; a date sent with
// spaces through the API was stored as typed and then compared as text.
func TestDrawingBeforeOrderDateAndDateText(t *testing.T) {
	b := fixture(t)
	o := must(t, b, Entry{Kind: KindOrder, Order: &Order{Ref: "PO-RA", Date: "2026-11-05", Currency: "INR", ValueMinor: 10_00_000_00, MarginBP: 0, HS: "610910"}}).Seq
	d := must(t, b, Entry{Kind: KindDrawing, Drawing: &Drawing{Order: o, Account: "A1", Date: " 2026-10-20 ", Currency: "INR", AmountMinor: 1_00_000_00, PeriodDays: 90}})
	if d.Drawing.Date != "2026-10-20" {
		t.Fatalf("date stored as %q", d.Drawing.Date)
	}
	if v := drawingView(Replay(b, MustDay("2026-10-31")), d.Seq); v.Root != d.Seq {
		t.Fatal("drawing dated before its order missing from the position on 31 October")
	}
	// 20 to 31 October = 12 days x Rs 1,00,000 x 2.75% / 365 = Rs 90.41
	if c := ComputeClaim(b, MustDay("2026-10-31")); len(c.Drawings) != 1 || c.Drawings[0].DaysCounted != 12 || c.Drawings[0].AccruedMinor != 9041 {
		t.Fatalf("%+v", c.Drawings)
	}
}
