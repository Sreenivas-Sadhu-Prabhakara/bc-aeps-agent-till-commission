package till

import (
	"bytes"
	"strings"
	"testing"
)

// openTill sets up a counter with cash and float in it, both confirmed, so a
// test can get at the thing it is actually about.
func openTill(t *testing.T) *Ledger {
	t.Helper()
	l := New()
	l.Rates = confirmedCard(t)
	cash := mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 5000000})
	float := mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 5000000})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: cash.Seq})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: float.Seq})
	return l
}

// ---------- "not reconciled" is not "balanced" ----------

// The whole point. A day with no physical cash count is UNCOUNTED, and the
// close refuses to report a clean tally on it however neat the arithmetic is.
func TestADayWithNoCashCountIsUncountedNotBalanced(t *testing.T) {
	l := openTill(t)
	w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: w.Seq})
	// The float side is counted and agrees exactly; the cash side is not
	// counted at all.
	mustAppend(t, l, Entry{Kind: FloatCount, AmountPaise: 5500000})

	close, err := l.CloseDay(testDay, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if close.CashStatus != Uncounted {
		t.Fatalf("cash status = %q, want %q", close.CashStatus, Uncounted)
	}
	if close.CleanTally {
		t.Fatal("an uncounted day must never be a clean tally")
	}
	if !close.Draft {
		t.Fatal("an uncounted day must be stamped draft")
	}
	if !strings.Contains(close.Verdict, "UNCOUNTED") {
		t.Fatalf("the verdict must say uncounted, got %q", close.Verdict)
	}
	if strings.Contains(strings.ToLower(close.Verdict), "tallies") {
		t.Fatalf("the verdict must not read as a tally, got %q", close.Verdict)
	}
	found := false
	for _, blocker := range close.Blockers {
		if strings.Contains(blocker, "no physical cash count") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the missing count must be named as a blocker, got %v", close.Blockers)
	}
	// And the figure must not read as a zero variance either.
	if close.CashVariancePaise != 0 || close.HasCashCount {
		t.Fatalf("an uncounted day has no variance to report: %+v", close)
	}

	// The exported sheet carries the stamp, so a sheet that has travelled away
	// from this tool still cannot be read as a balanced day.
	var buf bytes.Buffer
	if err := WriteDayCloseCSV(&buf, close); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "DRAFT - NOT A TALLY") {
		t.Fatalf("the export must be stamped, got:\n%s", out)
	}
	if !strings.Contains(out, "NOT COUNTED") {
		t.Fatalf("the export must say the cash was not counted, got:\n%s", out)
	}
}

func TestADayThatActuallyTalliesSaysSo(t *testing.T) {
	l := openTill(t)
	w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000})
	d := mustAppend(t, l, Entry{Kind: AePSDeposit, AmountPaise: 200000})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: w.Seq})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: d.Seq})

	// Rs 50,000 - Rs 5,000 + Rs 2,000 = Rs 47,000 in the drawer.
	// Rs 50,000 + Rs 5,000 - Rs 2,000 = Rs 53,000 of e-value.
	mustAppend(t, l, Entry{Kind: CashCount, AmountPaise: 4700000})
	mustAppend(t, l, Entry{Kind: FloatCount, AmountPaise: 5300000})

	close, err := l.CloseDay(testDay, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if close.ClosingCashPaise != 4700000 || close.ClosingFloatPaise != 5300000 {
		t.Fatalf("derived balances wrong: %d / %d", close.ClosingCashPaise, close.ClosingFloatPaise)
	}
	if !close.CleanTally {
		t.Fatalf("this day should tally; blockers: %v", close.Blockers)
	}
	if close.CashStatus != Tallied || close.FloatStatus != Tallied {
		t.Fatalf("statuses = %q / %q", close.CashStatus, close.FloatStatus)
	}
	if close.Draft {
		t.Fatal("a clean tally is not a draft")
	}

	var buf bytes.Buffer
	if err := WriteDayCloseCSV(&buf, close); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "CLEAN TALLY") {
		t.Fatalf("the export should say so:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "THIS TOOL'S OWN WORKING LAYOUT") {
		t.Fatal("the export must carry the layout notice")
	}
}

func TestShortAndOverAreNamedWithTheFigure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		counted int64
		want    string
	}{
		{"short", 4400000, Short},
		{"over", 4800000, Over},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := openTill(t)
			w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000})
			mustAppend(t, l, Entry{Kind: Confirm, Ref: w.Seq})
			mustAppend(t, l, Entry{Kind: CashCount, AmountPaise: tc.counted})
			mustAppend(t, l, Entry{Kind: FloatCount, AmountPaise: 5500000})

			close, err := l.CloseDay(testDay, testNow())
			if err != nil {
				t.Fatal(err)
			}
			if close.CashStatus != tc.want {
				t.Fatalf("status = %q, want %q", close.CashStatus, tc.want)
			}
			if close.CleanTally {
				t.Fatal("a day out by a figure is not a clean tally")
			}
			if close.CashVariancePaise != tc.counted-4500000 {
				t.Fatalf("variance = %d", close.CashVariancePaise)
			}
		})
	}
}

// A recount is a new entry that supersedes the earlier one. The earlier count
// stays in the log.
func TestARecountSupersedesWithoutDeleting(t *testing.T) {
	l := openTill(t)
	first := mustAppend(t, l, Entry{Kind: CashCount, AmountPaise: 4000000})
	second := mustAppend(t, l, Entry{Kind: CashCount, AmountPaise: 5000000})

	close, err := l.CloseDay(testDay, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if close.CountedCashSeq != second.Seq {
		t.Fatalf("the latest count should win, got entry %d", close.CountedCashSeq)
	}
	if close.CountedCashPaise != 5000000 {
		t.Fatalf("counted = %d", close.CountedCashPaise)
	}
	if l.Entries[first.Seq-1].AmountPaise != 4000000 {
		t.Fatal("the superseded count must still be in the log exactly as recorded")
	}
}

func TestUnconfirmedTransactionsBlockTheTally(t *testing.T) {
	l := openTill(t)
	mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000}) // left pending
	mustAppend(t, l, Entry{Kind: CashCount, AmountPaise: 4500000})
	mustAppend(t, l, Entry{Kind: FloatCount, AmountPaise: 5500000})

	close, err := l.CloseDay(testDay, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if close.CleanTally {
		t.Fatal("a day with an unconfirmed transaction is not a clean tally")
	}
	if close.PendingCount != 1 || close.PendingFloatPaise != 500000 {
		t.Fatalf("the exposure must be sized: %d / %d", close.PendingCount, close.PendingFloatPaise)
	}
	found := false
	for _, blocker := range close.Blockers {
		if strings.Contains(blocker, "cannot ask the switch") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the blocker must admit the tool cannot ask the switch, got %v", close.Blockers)
	}
}

// An unconfirmed rate is structurally in the way, not a footnote: the day
// cannot be reported as a clean tally while any figure behind it is unchecked.
func TestAnUnconfirmedRateBlocksTheTallyOnlyForAServiceTheDayUsed(t *testing.T) {
	l := openTill(t)
	// Take the confirmation off the DMT rate, and do no DMT business. An agent
	// who never sends money should not be told to confirm a DMT rate before
	// their drawer can tally.
	if err := l.Rates.Put(ServiceRate{Service: DMTSend, FlatPaise: 500, Source: "sheet"}); err != nil {
		t.Fatal(err)
	}
	w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: w.Seq})
	mustAppend(t, l, Entry{Kind: CashCount, AmountPaise: 4500000})
	mustAppend(t, l, Entry{Kind: FloatCount, AmountPaise: 5500000})

	close, err := l.CloseDay(testDay, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if !close.CleanTally {
		t.Fatalf("a service the day never touched must not block it; blockers: %v", close.Blockers)
	}

	// Now send money on that unconfirmed rate, and the day is blocked.
	d := mustAppend(t, l, Entry{Kind: DMTSend, AmountPaise: 100000})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: d.Seq})
	mustAppend(t, l, Entry{Kind: CashCount, AmountPaise: 4600000})

	close, err = l.CloseDay(testDay, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if close.CleanTally {
		t.Fatal("an unconfirmed rate behind the day's commission must block a clean tally")
	}
	found := false
	for _, blocker := range close.Blockers {
		if strings.Contains(blocker, "has not been confirmed") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the unconfirmed rate must be named, got %v", close.Blockers)
	}
}

func TestOpeningBalancesComeFromEarlierDays(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	yesterday := "2026-12-14"
	cash := mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 3000000, Day: yesterday})
	float := mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 3000000, Day: yesterday})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: cash.Seq, Day: yesterday})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: float.Seq, Day: yesterday})

	w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000, Day: testDay})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: w.Seq, Day: testDay})
	mustAppend(t, l, Entry{Kind: CashCount, AmountPaise: 2500000, Day: testDay})
	mustAppend(t, l, Entry{Kind: FloatCount, AmountPaise: 3500000, Day: testDay})

	close, err := l.CloseDay(testDay, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if close.OpeningCashPaise != 3000000 || close.OpeningFloatPaise != 3000000 {
		t.Fatalf("opening balances = %d / %d", close.OpeningCashPaise, close.OpeningFloatPaise)
	}
	if close.DayCashPaise != -500000 || close.DayFloatPaise != 500000 {
		t.Fatalf("the day's movements = %d / %d", close.DayCashPaise, close.DayFloatPaise)
	}
	if !close.CleanTally {
		t.Fatalf("this day should tally; blockers: %v", close.Blockers)
	}
	if !strings.Contains(close.CashBasis, "opening") {
		t.Fatalf("the basis must derive the closing figure, got %q", close.CashBasis)
	}
	if days := l.Days(); len(days) != 2 || days[0] != testDay || days[1] != yesterday {
		t.Fatalf("Days() = %v", days)
	}
}

func TestCloseDayRefusesAFutureDay(t *testing.T) {
	l := openTill(t)
	if _, err := l.CloseDay("2099-01-01", testNow()); err == nil {
		t.Fatal("a day that has not happened cannot be closed")
	}
}

// ---------- the float warning ----------

func TestFloatRunwayWithNoSampleWillNotGuess(t *testing.T) {
	l := New()
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 1000000})

	runway := l.FloatRunway()
	if runway.HasSample {
		t.Fatal("no withdrawal has been recorded, so there is no sample")
	}
	if runway.MoreCashOuts != 0 {
		t.Fatalf("with no average there is no count to report, got %d", runway.MoreCashOuts)
	}
	if !strings.Contains(runway.Basis, "will not guess") {
		t.Fatalf("the basis must refuse to guess, got %q", runway.Basis)
	}
	if !strings.Contains(runway.Basis, "set a floor") {
		t.Fatalf("with no floor set the basis must say so, got %q", runway.Basis)
	}
	if runway.Warn {
		t.Fatal("a float with money in it and no floor set is not itself a warning")
	}
}

func TestFloatRunwayCountsRemainingCashOuts(t *testing.T) {
	l := openTill(t)
	l.Settings.FloatFloorPaise = 1000000
	for _, amount := range []int64{200000, 300000, 400000} {
		mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: amount})
	}
	// Float is Rs 50,000 + Rs 9,000 of credits = Rs 59,000.
	runway := l.FloatRunway()
	if runway.FloatPaise != 5900000 {
		t.Fatalf("float = %d", runway.FloatPaise)
	}
	if runway.SampleCount != 3 || runway.AverageCashOutPaise != 300000 {
		t.Fatalf("sample = %d, average = %d", runway.SampleCount, runway.AverageCashOutPaise)
	}
	if runway.HeadroomPaise != 4900000 {
		t.Fatalf("headroom = %d", runway.HeadroomPaise)
	}
	if runway.MoreCashOuts != 16 {
		t.Fatalf("more cash-outs = %d, want 16", runway.MoreCashOuts)
	}
	if runway.Warn {
		t.Fatal("there is plenty of headroom here")
	}
	if !strings.Contains(runway.Basis, "rounded half up") {
		t.Fatalf("the basis must state the rounding, got %q", runway.Basis)
	}
}

func TestFloatRunwayWarnsAtTheFloorAndAtTheLastCashOut(t *testing.T) {
	l := openTill(t)
	l.Settings.FloatFloorPaise = 6000000 // a floor above the float
	mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 100000})
	runway := l.FloatRunway()
	if !runway.Warn {
		t.Fatal("a float below the operator's own floor must warn")
	}
	if runway.HeadroomPaise >= 0 {
		t.Fatalf("headroom should be negative, got %d", runway.HeadroomPaise)
	}

	// And with no floor set, a float too small for one more average cash-out
	// still warns rather than staying quiet.
	bare := New()
	bare.Rates = confirmedCard(t)
	mustAppend(t, bare, Entry{Kind: FloatTopUp, AmountPaise: 1000000})
	mustAppend(t, bare, Entry{Kind: CashTopUp, AmountPaise: 5000000})
	mustAppend(t, bare, Entry{Kind: AePSDeposit, AmountPaise: 900000})
	mustAppend(t, bare, Entry{Kind: AePSWithdrawal, AmountPaise: 500000})
	// Float is Rs 10,000 - Rs 9,000 + Rs 5,000 = Rs 6,000 against an average
	// withdrawal of Rs 5,000, which is fine...
	if bare.FloatRunway().Warn {
		t.Fatal("Rs 6,000 covers one more Rs 5,000 cash-out")
	}
	mustAppend(t, bare, Entry{Kind: AePSDeposit, AmountPaise: 300000})
	// ...and Rs 3,000 does not.
	runway = bare.FloatRunway()
	if !runway.Warn {
		t.Fatalf("a float below one average cash-out must warn: %+v", runway)
	}
}

func TestAReversedWithdrawalLeavesTheRunwaySample(t *testing.T) {
	l := openTill(t)
	a := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 200000})
	mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 400000})
	mustAppend(t, l, Entry{Kind: Reverse, Ref: a.Seq, CashReturnedPaise: 200000})

	runway := l.FloatRunway()
	if runway.SampleCount != 1 || runway.AverageCashOutPaise != 400000 {
		t.Fatalf("a reversed withdrawal must not shape the average: %+v", runway)
	}
}

// ---------- the ledger export ----------

func TestLedgerCSVCarriesStatusAndTheLayoutNotice(t *testing.T) {
	l := openTill(t)
	w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000, SwitchRef: "RRN-7", CustomerRef: "Ravi"})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: w.Seq})

	var buf bytes.Buffer
	if err := WriteLedgerCSV(&buf, l); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "THIS TOOL'S OWN WORKING LAYOUT") {
		t.Fatalf("the notice must be the first line:\n%s", out)
	}
	if !strings.Contains(out, "confirmed-by-agent") {
		t.Fatalf("the derived status must be in the export:\n%s", out)
	}
	if !strings.Contains(out, "RRN-7") {
		t.Fatalf("the switch reference must be in the export:\n%s", out)
	}
	// Legs are exported so the two balances can be rebuilt from the sheet.
	if !strings.Contains(out, "cash_leg_paise") || !strings.Contains(out, "float_leg_paise") {
		t.Fatalf("both legs must be columns:\n%s", out)
	}
}
