package credit

import (
	"fmt"
	"sort"
)

// Application is part of a liquidation repaying part of a drawing.
type Application struct {
	Liquidation int    `json:"liquidation"`
	Drawing     int    `json:"drawing"`
	Date        string `json:"date"`
	AmountMinor int64  `json:"amountMinor"`
}

// DrawingView is a drawing as the replay sees it on the as-of date.
type DrawingView struct {
	Root          int           `json:"root"`
	Drawing       Drawing       `json:"drawing"`
	OrderRef      string        `json:"orderRef"`
	AccountLabel  string        `json:"accountLabel"`
	Stage         string        `json:"stage"`
	Due           string        `json:"due"`
	OutstandingMn int64         `json:"outstandingMinor"`
	Applications  []Application `json:"applications"`
	LiquidatedOn  string        `json:"liquidatedOn"`
	Status        string        `json:"status"` // liquidated, liquidated-late, overdue, due-soon, running
	DaysToDue     int           `json:"daysToDue"`
	Notes         []string      `json:"notes"`
}

// OrderView is an order's drawing power on the as-of date.
type OrderView struct {
	Root          int    `json:"root"`
	Order         Order  `json:"order"`
	EligibleMinor int64  `json:"eligibleInrMinor"`
	DrawnMinor    int64  `json:"drawnInrMinor"`
	HeadroomMinor int64  `json:"headroomInrMinor"`
	Over          bool   `json:"over"`
	Drawings      []int  `json:"drawings"`
	Basis         string `json:"basis"`
}

// LiquidationView is a liquidation and where its money went.
type LiquidationView struct {
	Root         int         `json:"root"`
	Liquidation  Liquidation `json:"liquidation"`
	OrderRef     string      `json:"orderRef"`
	AppliedMinor int64       `json:"appliedMinor"`
	SurplusMinor int64       `json:"surplusMinor"`
	Notes        []string    `json:"notes"`
}

// Warning is something the operator must see. Key identifies it across two
// replays, so a write can say which warnings it would create.
type Warning struct {
	Key   string `json:"key"`
	Level string `json:"level"` // bad or warn
	Text  string `json:"text"`
}

// Position is the replayed state of the book on one day.
type Position struct {
	AsOf         string            `json:"asOf"`
	Drawings     []DrawingView     `json:"drawings"`
	Orders       []OrderView       `json:"orders"`
	Liquidations []LiquidationView `json:"liquidations"`
	Warnings     []Warning         `json:"warnings"`
}

// Replay derives the position on asOf from the log. Only events dated on or
// before asOf count. Liquidations are applied in event-date order (then entry
// order), so a liquidation recorded late gives the same result as one recorded
// on time.
//
// Matching rule (this tool's convention, stated in the interface): a
// liquidation repays drawings on the SAME order, of the stage and currency it
// names, disbursed on or before its date — the target drawing first if one is
// named, then oldest first. Money left over is reported as surplus and never
// moved to another order.
func Replay(b *Book, asOf Day) Position {
	live, _ := b.Live()
	pos := Position{AsOf: asOf.String(), Drawings: []DrawingView{}, Orders: []OrderView{}, Liquidations: []LiquidationView{}, Warnings: []Warning{}}
	rules := b.Settings.Rules

	orders := map[int]*OrderView{}
	var orderRoots, drawRoots, liqRoots []int
	drawnOn := map[int]bool{} // orders with a drawing by asOf: a running-account drawing can precede its order's date
	for _, e := range live {
		if e.Drawing == nil {
			continue
		}
		if d, err := ParseDay(e.Drawing.Date); err == nil && d <= asOf {
			drawnOn[e.Drawing.Order] = true
		}
	}
	for root, e := range live {
		switch {
		case e.Order != nil:
			if d, err := ParseDay(e.Order.Date); err == nil && (d <= asOf || drawnOn[root]) {
				orderRoots = append(orderRoots, root)
			}
		case e.Drawing != nil:
			if d, err := ParseDay(e.Drawing.Date); err == nil && d <= asOf {
				drawRoots = append(drawRoots, root)
			}
		case e.Liquidation != nil:
			if d, err := ParseDay(e.Liquidation.Date); err == nil && d <= asOf {
				liqRoots = append(liqRoots, root)
			}
		}
	}
	sort.Ints(orderRoots)
	for _, root := range orderRoots {
		o := *live[root].Order
		eligible := o.DPValueINRMinor * (10000 - o.MarginBP) / 10000 // rounded down: headroom is never overstated
		orders[root] = &OrderView{Root: root, Order: o, EligibleMinor: eligible, Drawings: []int{},
			Basis: fmt.Sprintf("%s less %s margin = %s", FormatAmount(o.DPValueINRMinor, "INR"), FormatBP(o.MarginBP), FormatAmount(eligible, "INR"))}
	}
	byDate := func(roots []int, date func(int) string) {
		sort.SliceStable(roots, func(i, j int) bool {
			a, b := date(roots[i]), date(roots[j])
			if a != b {
				return a < b
			}
			return roots[i] < roots[j]
		})
	}
	byDate(drawRoots, func(r int) string { return live[r].Drawing.Date })
	byDate(liqRoots, func(r int) string { return live[r].Liquidation.Date })

	views := map[int]*DrawingView{}
	order := []int{}
	for _, root := range drawRoots {
		d := *live[root].Drawing
		ov, ok := orders[d.Order]
		if !ok {
			continue // Append prevents an order that does not exist
		}
		acct, _ := b.Settings.Account(d.Account)
		due := MustDay(d.Date) + Day(d.PeriodDays)
		v := &DrawingView{Root: root, Drawing: d, OrderRef: ov.Order.Ref, AccountLabel: acct.Label, Stage: acct.Stage,
			Due: due.String(), OutstandingMn: d.AmountMinor, Applications: []Application{}, Notes: []string{}}
		if !d.Enhanced && rules.OrdinaryMaxDays == 0 {
			v.Notes = append(v.Notes, "the ordinary maximum credit period is not set under Settings, so this period was not checked against it")
		}
		if !d.Enhanced && rules.OrdinaryMaxDays > 0 && d.PeriodDays > rules.OrdinaryMaxDays { // a maximum set after the drawing was saved
			pos.Warnings = append(pos.Warnings, Warning{Key: fmt.Sprintf("period:%d", root), Level: "bad", Text: fmt.Sprintf("Drawing %d on order %s has a %d-day period, longer than the %d days set under Settings, and is not marked as the enhanced period. Correct it, or the due date and the subvention counted are wrong.", root, ov.Order.Ref, d.PeriodDays, rules.OrdinaryMaxDays)})
		}
		if d.Enhanced {
			v.Notes = append(v.Notes, fmt.Sprintf("enhanced period granted by the bank (allowed only on credit disbursed up to %s)", MustDay(rules.EnhancedLastDisbursal).Human()))
		}
		views[root] = v
		order = append(order, root)
		if acct.Stage == "pre" {
			ov.DrawnMinor += d.INREquivalentMinor
			ov.Drawings = append(ov.Drawings, root)
		}
	}

	for _, root := range liqRoots {
		l := *live[root].Liquidation
		lv := LiquidationView{Root: root, Liquidation: l, Notes: []string{}}
		if ov, ok := orders[l.Order]; ok {
			lv.OrderRef = ov.Order.Ref
		}
		var cands []*DrawingView
		var target *DrawingView
		for _, dr := range order {
			v := views[dr]
			if v.Drawing.Order == l.Order && v.Stage == l.Stage && v.Drawing.Currency == l.Currency && v.Drawing.Date <= l.Date && v.OutstandingMn > 0 {
				if dr == l.Target {
					target = v
				} else {
					cands = append(cands, v)
				}
			}
		}
		if l.Target != 0 {
			if target == nil {
				lv.Notes = append(lv.Notes, fmt.Sprintf("the named drawing %d could not take this money (withdrawn, already repaid, a different stage or currency, or disbursed after %s); oldest drawings were repaid instead", l.Target, l.Date))
			} else {
				cands = append([]*DrawingView{target}, cands...)
			}
		}
		left := l.AmountMinor
		for _, v := range cands {
			if left == 0 {
				break
			}
			take := min(left, v.OutstandingMn)
			v.OutstandingMn -= take
			left -= take
			v.Applications = append(v.Applications, Application{Liquidation: root, Drawing: v.Root, Date: l.Date, AmountMinor: take})
			if v.OutstandingMn == 0 {
				v.LiquidatedOn = l.Date
			}
		}
		lv.AppliedMinor = l.AmountMinor - left
		lv.SurplusMinor = left
		if l.Kind == "other" {
			lv.Notes = append(lv.Notes, "repaid from funds other than export proceeds: ask your bank whether the concessional export-credit terms still apply to the drawings it repaid")
			pos.Warnings = append(pos.Warnings, Warning{Key: fmt.Sprintf("other:%d", root), Level: "warn", Text: fmt.Sprintf("Liquidation %d (%s) was not from export proceeds — check with your bank whether the export-credit terms still apply.", root, lv.OrderRef)})
		}
		switch {
		case lv.AppliedMinor == 0:
			pos.Warnings = append(pos.Warnings, Warning{Key: fmt.Sprintf("unmatched:%d", root), Level: "bad", Text: fmt.Sprintf("Liquidation %d on order %s (%s, %s credit) repaid NOTHING: no %s %s-shipment drawing on that order was outstanding on %s.", root, lv.OrderRef, FormatAmount(l.AmountMinor, l.Currency), l.Stage, l.Currency, l.Stage, l.Date)})
		case left > 0:
			pos.Warnings = append(pos.Warnings, Warning{Key: fmt.Sprintf("surplus:%d:%d", root, left), Level: "warn", Text: fmt.Sprintf("Liquidation %d on order %s: %s was more than that order's outstanding %s-shipment drawings and was not applied anywhere.", root, lv.OrderRef, FormatAmount(left, l.Currency), l.Stage)})
		}
		pos.Liquidations = append(pos.Liquidations, lv)
	}

	for _, root := range order {
		v := views[root]
		due := MustDay(v.Due)
		switch {
		case v.OutstandingMn == 0:
			v.Status = "liquidated"
			if lq := MustDay(v.LiquidatedOn); lq > due {
				v.Status = "liquidated-late"
				v.DaysToDue = int(due - lq)
				v.Notes = append(v.Notes, fmt.Sprintf("repaid %d days after the due date %s", lq-due, due.Human()))
			}
		default:
			v.DaysToDue = int(due - asOf)
			switch {
			case v.DaysToDue < 0:
				v.Status = "overdue"
				pos.Warnings = append(pos.Warnings, Warning{Key: fmt.Sprintf("overdue:%d", root), Level: "bad", Text: fmt.Sprintf("Drawing %d on order %s is %d days past its due date %s with %s outstanding. Your sanction letter sets the rate the bank now charges and from which date.", root, v.OrderRef, -v.DaysToDue, due.Human(), FormatAmount(v.OutstandingMn, v.Drawing.Currency))})
			case v.DaysToDue <= rules.WarnDays:
				v.Status = "due-soon"
				pos.Warnings = append(pos.Warnings, Warning{Key: fmt.Sprintf("due:%d", root), Level: "warn", Text: fmt.Sprintf("Drawing %d on order %s falls due on %s (%d days) with %s outstanding.", root, v.OrderRef, due.Human(), v.DaysToDue, FormatAmount(v.OutstandingMn, v.Drawing.Currency))})
			default:
				v.Status = "running"
			}
		}
		pos.Drawings = append(pos.Drawings, *v)
	}

	for _, root := range orderRoots {
		ov := orders[root]
		ov.HeadroomMinor = ov.EligibleMinor - ov.DrawnMinor
		if ov.HeadroomMinor < 0 {
			ov.Over = true
			pos.Warnings = append(pos.Warnings, Warning{Key: fmt.Sprintf("overdp:%d:%d", root, ov.DrawnMinor), Level: "bad", Text: fmt.Sprintf("Order %s: %s drawn against drawing power of %s — %s over.", ov.Order.Ref, FormatAmount(ov.DrawnMinor, "INR"), FormatAmount(ov.EligibleMinor, "INR"), FormatAmount(-ov.HeadroomMinor, "INR"))})
		}
		pos.Orders = append(pos.Orders, *ov)
	}
	return pos
}

// NewWarnings lists warnings present in after but not in before: what a write
// would cause, shown to the operator before it is saved.
func NewWarnings(before, after Position) []Warning {
	had := map[string]bool{}
	for _, w := range before.Warnings {
		had[w.Key] = true
	}
	out := []Warning{}
	for _, w := range after.Warnings {
		if !had[w.Key] {
			out = append(out, w)
		}
	}
	return out
}
