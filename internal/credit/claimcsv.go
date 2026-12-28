package credit

import (
	"bufio"
	_ "embed"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// This file holds the ONLY export layout. It is this tool's own working sheet,
// not a form prescribed by RBI or DGFT, and its first lines say so.

// WriteClaimCSV writes the claim working: a heading that says DRAFT or not,
// one row per drawing per month, then account-month and year totals.
func WriteClaimCSV(w io.Writer, c Claim) error {
	cw := csv.NewWriter(w)
	status := "WORKING SHEET"
	if c.Draft {
		status = "DRAFT — figures not confirmed: " + strings.Join(c.DraftReasons, "; ")
	}
	rows := [][]string{
		{status},
		{"Interest subvention working as of " + c.AsOf + ". This tool's own layout: NOT the RBI or DGFT claim format. Check every figure with your bank."},
		{},
		{"section", "month", "financial year", "account", "bank", "stage", "UIN", "drawing", "order", "days counted", "rate", "accrued (INR)", "within cap (INR)"},
	}
	for _, l := range c.Lines {
		rows = append(rows, []string{"line", l.Month, FYLabel(l.FY), l.AccountLabel, l.Bank, l.Stage, l.UIN, fmt.Sprint(l.Drawing), l.OrderRef,
			fmt.Sprint(l.Days), l.Rates, rupees(l.AccruedMinor), rupees(l.ClaimableMinor)})
	}
	for _, a := range c.Accounts {
		rows = append(rows, []string{"account-month", a.Month, FYLabel(a.FY), a.AccountLabel, a.Bank, a.Stage, a.UIN, "", "", "", "", rupees(a.AccruedMinor), rupees(a.ClaimableMinor)})
	}
	for _, y := range c.Years {
		rows = append(rows, []string{"year", "", y.Label, "all accounts", "", "", "", "", "", "", "cap " + rupees(y.CapMinor), rupees(y.AccruedMinor), rupees(y.ClaimableMinor)})
	}
	for _, d := range c.Drawings {
		if !d.Counted {
			rows = append(rows, []string{"not counted", "", "", d.AccountLabel, "", d.Stage, "", fmt.Sprint(d.Root), d.OrderRef, "0", "", "", strings.Join(d.NotCounted, "; ")})
		}
	}
	for _, row := range rows {
		if err := cw.Write(safeRow(row)); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// rupees prints paise as a plain decimal for a spreadsheet: 12345.67.
func rupees(minor int64) string { return fmt.Sprintf("%d.%02d", minor/100, minor%100) }

// safeRow stops a typed label beginning with = + - @ from running as a
// spreadsheet formula when the CSV is opened.
func safeRow(row []string) []string {
	out := make([]string, len(row))
	for i, v := range row {
		if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
			v = "'" + v
		}
		out[i] = v
	}
	return out
}

//go:embed hs_tn20_2025_26.txt
var tn20List string

// DGFTListSource and DGFTListVersion stamp the built-in list.
const (
	DGFTListSource  = "DGFT Trade Notice No. 20/2025-26, Annexure-II"
	DGFTListVersion = "as issued 2 January 2026; later amendments not checked by this tool"
)

// DGFTList returns the six-digit codes of the positive list as published with
// Trade Notice 20/2025-26.
func DGFTList() []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(tn20List))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}
