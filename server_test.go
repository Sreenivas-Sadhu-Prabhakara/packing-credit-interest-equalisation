package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/packing-credit-interest-equalisation/internal/credit"
)

func testServer(t *testing.T, path string) *Server {
	t.Helper()
	st, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui, _ := fs.Sub(webFiles, "web")
	s := NewServer(st, ui)
	s.today = func() credit.Day { return credit.MustDay("2026-06-30") }
	s.now = func() time.Time { return time.Date(2026, 6, 30, 9, 0, 0, 0, time.UTC) }
	return s
}

func call(t *testing.T, s *Server, method, path string, body any) (int, map[string]any, string) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(method, path, &buf))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.String()
}

func seed(t *testing.T, s *Server) {
	t.Helper()
	if code, _, raw := call(t, s, "PUT", "/api/account", map[string]any{"label": "SBI PC", "bank": "State Bank", "stage": "pre"}); code != 200 {
		t.Fatal(raw)
	}
	if code, _, raw := call(t, s, "PUT", "/api/uin", map[string]any{"account": "A1", "fy": 2026, "uin": "U26", "generatedOn": "2026-04-01"}); code != 200 {
		t.Fatal(raw)
	}
	if code, _, raw := call(t, s, "POST", "/api/hslist", map[string]any{"action": "dgft"}); code != 200 {
		t.Fatal(raw)
	}
	order := map[string]any{"kind": "order", "order": map[string]any{"ref": "PO-1", "date": "2026-03-01", "currency": "INR", "value": "11,11,112", "margin": "10", "hs": "6109.10"}}
	if code, _, raw := call(t, s, "POST", "/api/entry", order); code != 200 {
		t.Fatal(raw)
	}
}

func TestEntryFlowAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book.json")
	s := testServer(t, path)
	seed(t, s)

	// A badly placed comma is refused, not read as a different number.
	bad := map[string]any{"kind": "drawing", "drawing": map[string]any{"order": 1, "account": "A1", "date": "2026-04-01", "currency": "INR", "amount": "10,00,00", "periodDays": "90"}}
	if code, out, _ := call(t, s, "POST", "/api/entry", bad); code != 400 || !strings.Contains(out["error"].(string), "comma") {
		t.Fatalf("%d %v", code, out)
	}

	// DP is 11,11,112 less 10% = 10,00,000.80. Drawing 10,00,001 goes over: shown first, saved only on confirm.
	over := map[string]any{"kind": "drawing", "drawing": map[string]any{"order": 1, "account": "A1", "date": "2026-04-01", "currency": "INR", "amount": "10,00,001", "periodDays": "90"}}
	code, out, _ := call(t, s, "POST", "/api/entry", over)
	if code != 409 || out["consequences"] == nil {
		t.Fatalf("%d %v", code, out)
	}
	_, st, _ := call(t, s, "GET", "/api/state", nil)
	if n := len(st["book"].(map[string]any)["entries"].([]any)); n != 1 {
		t.Fatalf("an unconfirmed entry was saved: %d entries", n)
	}
	over["confirm"] = true
	if code, _, raw := call(t, s, "POST", "/api/entry", over); code != 200 {
		t.Fatal(raw)
	}

	// Restart: it is all still there.
	s2 := testServer(t, path)
	_, pos, _ := call(t, s2, "GET", "/api/position?asOf=2026-06-30", nil)
	if d := pos["drawings"].([]any); len(d) != 1 || d[0].(map[string]any)["outstandingMinor"].(float64) != 100000100 {
		t.Fatalf("%v", pos)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("data file %v %v", info.Mode(), err)
	}

	// The CSV says DRAFT (nothing confirmed) and carries it in its name.
	rec := httptest.NewRecorder()
	s2.ServeHTTP(rec, httptest.NewRequest("GET", "/api/claim.csv?asOf=2026-06-30", nil))
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "DRAFT") || !strings.Contains(rec.Body.String(), "DRAFT") {
		t.Fatal(rec.Body.String())
	}
}

func TestSettingsReconfirmAndHistory(t *testing.T) {
	s := testServer(t, filepath.Join(t.TempDir(), "book.json"))
	body := map[string]any{"exporterName": "X", "msmeAttested": true, "rates": []any{map[string]any{"from": "2026-01-02", "rate": "2.75", "confirmed": true}},
		"cap": "50,00,000", "capConfirmed": true, "uinWindowDays": "15", "uinFirstYearDeadline": "2026-05-31", "uinConfirmed": true,
		"enhancedDays": "450", "enhancedLastDisbursal": "2026-06-30", "enhancedConfirmed": true, "ordinaryMaxDays": "", "warnDays": "30"}
	if code, _, raw := call(t, s, "PUT", "/api/settings", body); code != 200 {
		t.Fatal(raw)
	}
	body["cap"] = "60,00,000"
	_, out, _ := call(t, s, "PUT", "/api/settings", body)
	rules := out["book"].(map[string]any)["settings"].(map[string]any)["rules"].(map[string]any)
	if rules["capConfirmed"] != false || rules["rates"].([]any)[0].(map[string]any)["confirmed"] != true {
		t.Fatalf("%v", rules)
	}
	if h := out["book"].(map[string]any)["settingsHistory"].([]any); len(h) != 2 {
		t.Fatalf("%v", h)
	}
	body["rates"] = []any{map[string]any{"from": "2026-01-02", "rate": "275", "confirmed": true}}
	if code, _, _ := call(t, s, "PUT", "/api/settings", body); code != 400 {
		t.Fatal("275% accepted")
	}
}

func TestDamagedFileRefused(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"empty.json": "", "cut.json": `{"settings":{`, "edited.json": `{"entries":[{"seq":2,"kind":"void","supersedes":1}]}`,
		// Review fix: these opened as an empty book, and the first save overwrote them.
		"foreign.json": `{"jobs":[{"id":1}],"settings":{"theme":"dark"}}`, "null.json": `null`, "bare.json": `{}`} {
		p := filepath.Join(dir, name)
		_ = os.WriteFile(p, []byte(content), 0o600)
		if _, err := OpenStore(p); err == nil {
			t.Errorf("%s opened", name)
		}
	}
	// A failed write leaves memory and disk as they were.
	p := filepath.Join(dir, "ok.json")
	s := testServer(t, p)
	seed(t, s)
	before, _ := os.ReadFile(p)
	call(t, s, "POST", "/api/entry", map[string]any{"kind": "order", "order": map[string]any{"ref": "po 1", "date": "2026-03-01", "currency": "INR", "value": "1", "margin": "0", "hs": "610910"}})
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Fatal("a refused write changed the file")
	}
}

func TestUIServedAndOffline(t *testing.T) {
	s := testServer(t, filepath.Join(t.TempDir(), "b.json"))
	code, _, raw := call(t, s, "GET", "/", nil)
	if code != 200 || !strings.Contains(raw, "Content-Security-Policy") {
		t.Fatal(code)
	}
}

func TestOwnDueStatusDoesNotGate(t *testing.T) {
	s := testServer(t, filepath.Join(t.TempDir(), "b.json"))
	seed(t, s)
	// Drawn 1 April for 30 days: overdue on 30 June. Saved at once, warning returned.
	old := map[string]any{"kind": "drawing", "drawing": map[string]any{"order": 1, "account": "A1", "date": "2026-04-01", "currency": "INR", "amount": "1,000", "periodDays": "30"}}
	code, out, raw := call(t, s, "POST", "/api/entry", old)
	if code != 200 || len(out["warnings"].([]any)) != 1 {
		t.Fatal(raw)
	}
	// A correction that makes a drawing overdue is a consequence and does gate.
	if code, _, raw := call(t, s, "POST", "/api/entry", map[string]any{"kind": "drawing", "drawing": map[string]any{"order": 1, "account": "A1", "date": "2026-06-01", "currency": "INR", "amount": "1,000", "periodDays": "100"}}); code != 200 {
		t.Fatal(raw)
	}
	fix := map[string]any{"kind": "drawing", "supersedes": 3, "reason": "period is 20 days", "drawing": map[string]any{"order": 1, "account": "A1", "date": "2026-06-01", "currency": "INR", "amount": "1,000", "periodDays": "20"}}
	if code, _, raw := call(t, s, "POST", "/api/entry", fix); code != 409 {
		t.Fatal(code, raw)
	}
}

// Review fix: a claim as of a later day counted days still to come as if
// nothing were repaid, and was stamped a working sheet, not DRAFT.
func TestFutureAsOfClaimIsDraft(t *testing.T) {
	s := testServer(t, filepath.Join(t.TempDir(), "d.json")) // today is 2026-06-30
	_, out, _ := call(t, s, "GET", "/api/claim?asOf=2026-09-30", nil)
	reasons, _ := json.Marshal(out["draftReasons"])
	if out["draft"] != true || !strings.Contains(string(reasons), "after today") {
		t.Fatalf("%v", out)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", "/api/claim.csv?asOf=2026-09-30", nil))
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "DRAFT") || !strings.Contains(rec.Body.String(), "after today") {
		t.Fatal(rec.Header().Get("Content-Disposition"), rec.Body.String())
	}
}
