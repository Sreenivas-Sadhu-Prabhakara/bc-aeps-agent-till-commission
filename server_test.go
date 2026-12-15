package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/bc-aeps-agent-till-commission/internal/till"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "till.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(store, os.DirFS("web"))
	s.now = func() time.Time { return time.Date(2026, time.December, 15, 11, 30, 0, 0, time.UTC) }
	return s
}

func do(t *testing.T, s *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body.String(), err)
	}
	return out
}

func TestStateStartsEmptyAndNamesEveryGap(t *testing.T) {
	s := testServer(t)
	state := decode[map[string]any](t, do(t, s, "GET", "/api/state", nil))

	if state["today"] != "2026-12-15" {
		t.Fatalf("today = %v", state["today"])
	}
	rates := state["rates"].(map[string]any)["rates"].([]any)
	if len(rates) != 0 {
		t.Fatalf("a fresh till must ship no commission rate at all, got %v", rates)
	}
	gst := state["rates"].(map[string]any)["gst"].(map[string]any)
	if gst["bps"].(float64) != 0 || gst["mode"] != "" {
		t.Fatalf("a fresh till must ship no GST figure, got %v", gst)
	}
	if state["settings"].(map[string]any)["floatFloorPaise"].(float64) != 0 {
		t.Fatal("a fresh till must ship no float floor")
	}
	if len(state["unconfirmed"].([]any)) != 5 {
		t.Fatalf("every unset figure must be named: %v", state["unconfirmed"])
	}
	balances := state["balances"].(map[string]any)
	if balances["cashPaise"].(float64) != 0 || balances["floatPaise"].(float64) != 0 {
		t.Fatal("an empty till is empty")
	}
}

func TestAppendMovesBothBalances(t *testing.T) {
	s := testServer(t)
	do(t, s, "POST", "/api/entry", map[string]any{"kind": "cash-topup", "amountPaise": 2000000})
	do(t, s, "POST", "/api/entry", map[string]any{"kind": "float-topup", "amountPaise": 2000000})

	rec := do(t, s, "POST", "/api/entry", map[string]any{
		"kind": "aeps-withdrawal", "amountPaise": 500000, "switchRef": "RRN-1", "customerRef": "Ravi",
	})
	out := decode[appendResponse](t, rec)
	if out.Entry.Seq != 3 {
		t.Fatalf("seq = %d", out.Entry.Seq)
	}
	if out.Balances.CashPaise != 1500000 || out.Balances.FloatPaise != 2500000 {
		t.Fatalf("balances = %d / %d", out.Balances.CashPaise, out.Balances.FloatPaise)
	}
	if out.Balances.PendingCount == 0 {
		t.Fatal("a new transaction is pending")
	}
	// The commission snapshot was taken with no rate set, so it is a named
	// problem rather than a zero.
	if out.Entry.Commission.Earned() {
		t.Fatalf("no rate was set: %+v", out.Entry.Commission)
	}
}

// Nothing the client sends can write a sequence number, a recording time or an
// earnings figure.
func TestClientCannotForgeTheToolsOwnFields(t *testing.T) {
	s := testServer(t)
	rec := do(t, s, "POST", "/api/entry", map[string]any{
		"kind": "cash-topup", "amountPaise": 100000,
		"seq": 99, "recordedAt": "2001-01-01T00:00:00Z",
		"commission": map[string]any{"grossPaise": 999999, "netPaise": 999999},
	})
	out := decode[appendResponse](t, rec)
	if out.Entry.Seq != 1 {
		t.Fatalf("the tool assigns the sequence number, got %d", out.Entry.Seq)
	}
	if out.Entry.RecordedAt.Year() != 2026 {
		t.Fatalf("the tool assigns the recording time, got %v", out.Entry.RecordedAt)
	}
	if out.Entry.Commission.GrossPaise != 0 {
		t.Fatalf("a commission figure cannot be posted in, got %+v", out.Entry.Commission)
	}
}

func TestAppendRefusalsComeBackAsBadRequests(t *testing.T) {
	s := testServer(t)
	do(t, s, "POST", "/api/entry", map[string]any{"kind": "cash-topup", "amountPaise": 500000})

	// No e-value behind it.
	rec := do(t, s, "POST", "/api/entry", map[string]any{"kind": "bbps-billpay", "amountPaise": 100000})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "float below zero") {
		t.Fatalf("the refusal must explain itself: %s", rec.Body.String())
	}

	// An unknown kind — what a select that posts its label text would send.
	rec = do(t, s, "POST", "/api/entry", map[string]any{"kind": "— choose a service —", "amountPaise": 100})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown kind must be refused, got %d", rec.Code)
	}

	// An Aadhaar-looking customer note.
	rec = do(t, s, "POST", "/api/entry", map[string]any{"kind": "cash-topup", "amountPaise": 100, "customerRef": "1234 5678 9012"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an Aadhaar-looking note must be refused, got %d", rec.Code)
	}

	// A field the API does not know is refused rather than ignored.
	rec = do(t, s, "POST", "/api/entry", map[string]any{"kind": "cash-topup", "amountPaise": 100, "whatever": 1})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown field must be refused, got %d", rec.Code)
	}
}

func TestThereIsNoEditOrDeleteEndpoint(t *testing.T) {
	s := testServer(t)
	do(t, s, "POST", "/api/entry", map[string]any{"kind": "cash-topup", "amountPaise": 100000})
	for _, method := range []string{"DELETE", "PATCH", "PUT"} {
		rec := do(t, s, method, "/api/entry", map[string]any{"kind": "cash-topup", "amountPaise": 1})
		if rec.Code == http.StatusOK {
			t.Fatalf("%s /api/entry must not exist", method)
		}
	}
}

func TestRateAndSettingsRoundTrip(t *testing.T) {
	s := testServer(t)
	rec := do(t, s, "PUT", "/api/rate", map[string]any{
		"service": "aeps-withdrawal", "flatPaise": 1180,
		"source": "my BC rate sheet", "effectiveFrom": "2026-04-01", "confirmed": true,
	})
	state := decode[stateResponse](t, rec)
	if len(state.Rates.Rates) != 1 || state.Rates.Rates[0].FlatPaise != 1180 {
		t.Fatalf("rate not stored: %+v", state.Rates)
	}

	// A confirmed rate with no source is refused.
	rec = do(t, s, "PUT", "/api/rate", map[string]any{"service": "dmt-send", "flatPaise": 500, "confirmed": true})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an unsourced confirmed rate must be refused, got %d: %s", rec.Code, rec.Body.String())
	}

	// A rate against something that is not a customer service is refused.
	rec = do(t, s, "PUT", "/api/rate", map[string]any{"service": "cash-topup", "flatPaise": 500})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a rate on a treasury movement must be refused, got %d", rec.Code)
	}

	rec = do(t, s, "PUT", "/api/settings", map[string]any{
		"settings": map[string]any{"agentLabel": "Ward 4 counter", "floatFloorPaise": 500000},
		"gst":      map[string]any{"bps": 1800, "mode": "inclusive", "source": "checked today", "confirmed": true},
	})
	state = decode[stateResponse](t, rec)
	if state.Settings.FloatFloorPaise != 500000 || state.Rates.GST.Bps != 1800 {
		t.Fatalf("settings not stored: %+v / %+v", state.Settings, state.Rates.GST)
	}

	rec = do(t, s, "PUT", "/api/settings", map[string]any{"gst": map[string]any{"mode": "sometimes"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an invented GST mode must be refused, got %d", rec.Code)
	}
}

func TestDayCloseOverHTTPRefusesToCallAnUncountedDayBalanced(t *testing.T) {
	s := testServer(t)
	do(t, s, "POST", "/api/entry", map[string]any{"kind": "cash-topup", "amountPaise": 2000000})

	close := decode[till.DayClose](t, do(t, s, "GET", "/api/day-close?day=2026-12-15", nil))
	if close.CleanTally {
		t.Fatal("nothing was counted")
	}
	if close.CashStatus != till.Uncounted {
		t.Fatalf("cash status = %q", close.CashStatus)
	}
	if len(close.Blockers) == 0 {
		t.Fatal("the blockers must say why")
	}

	rec := do(t, s, "GET", "/api/day-close?day=not-a-date", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a bad date must be refused, got %d", rec.Code)
	}
	rec = do(t, s, "GET", "/api/day-close?day=2099-01-01", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a future day must be refused, got %d", rec.Code)
	}
}

func TestExportsCarryTheNoticeAndNoIdentifierInTheFilename(t *testing.T) {
	s := testServer(t)
	do(t, s, "POST", "/api/entry", map[string]any{"kind": "cash-topup", "amountPaise": 100000})

	rec := do(t, s, "GET", "/api/ledger.csv", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="bc-till-ledger.csv"` {
		t.Fatalf("filename = %q", got)
	}
	if !strings.HasPrefix(rec.Body.String(), "THIS TOOL'S OWN WORKING LAYOUT") {
		t.Fatalf("the notice must lead the file:\n%s", rec.Body.String())
	}

	rec = do(t, s, "GET", "/api/day-close.csv?day=2026-12-15", nil)
	if !strings.Contains(rec.Body.String(), "DRAFT - NOT A TALLY") {
		t.Fatalf("an uncounted day must export as a draft:\n%s", rec.Body.String())
	}
}

func TestEarningsWindow(t *testing.T) {
	s := testServer(t)
	do(t, s, "PUT", "/api/rate", map[string]any{"service": "dmt-send", "flatPaise": 1180, "source": "sheet", "confirmed": true})
	do(t, s, "PUT", "/api/settings", map[string]any{"gst": map[string]any{"bps": 1800, "mode": "inclusive", "source": "note", "confirmed": true}})
	do(t, s, "POST", "/api/entry", map[string]any{"kind": "float-topup", "amountPaise": 2000000})
	do(t, s, "POST", "/api/entry", map[string]any{"kind": "dmt-send", "amountPaise": 500000})
	do(t, s, "POST", "/api/entry", map[string]any{"kind": "confirm", "ref": 2})

	earnings := decode[till.Earnings](t, do(t, s, "GET", "/api/earnings?from=2026-12-15&to=2026-12-15", nil))
	if earnings.NetPaise != 1000 || earnings.GSTPaise != 180 {
		t.Fatalf("earnings = %+v", earnings)
	}
	if earnings.Draft {
		t.Fatalf("everything behind this is confirmed, so it is not a draft: %v", earnings.Blockers)
	}

	rec := do(t, s, "GET", "/api/earnings?from=15-12-2026", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a bad date must be refused, got %d", rec.Code)
	}
}

func TestTheInterfaceIsServedFromTheBinary(t *testing.T) {
	s := testServer(t)
	rec := do(t, s, "GET", "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<title>") {
		t.Fatal("the interface should be an HTML page")
	}
	// No CDN, no external font, no outbound anything.
	for _, forbidden := range []string{"http://", "https://cdn", "googleapis", "unpkg", "jsdelivr"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("the page must make no outbound request: found %q", forbidden)
		}
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("responses must not be cached")
	}
}
