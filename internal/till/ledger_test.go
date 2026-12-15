package till

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var testDay = "2026-12-15"

func testNow() time.Time { return time.Date(2026, time.December, 15, 11, 30, 0, 0, time.UTC) }

// confirmedCard is a rate card with invented-for-the-test figures, confirmed so
// the tests can see earnings rather than drafts.
func confirmedCard(t *testing.T) RateCard {
	t.Helper()
	card := RateCard{GST: GST{Bps: 1800, Mode: "inclusive", Source: "test note", Confirmed: true}}
	for _, info := range Services() {
		if err := card.Put(ServiceRate{Service: info.Kind, FlatPaise: 1180, Source: "test sheet", Confirmed: true}); err != nil {
			t.Fatal(err)
		}
	}
	return card
}

func mustAppend(t *testing.T, l *Ledger, in Entry) Entry {
	t.Helper()
	if in.Day == "" {
		in.Day = testDay
	}
	saved, err := l.Append(in, testNow())
	if err != nil {
		t.Fatalf("appending a %s: %v", in.Kind, err)
	}
	return saved
}

// ---------- the two balances move in opposite directions ----------

// This is the whole model, service by service: the drawer and the e-value float
// move in OPPOSITE directions on every customer transaction.
func TestEachServiceMovesBothBalancesInOppositeDirections(t *testing.T) {
	cases := []struct {
		kind      Kind
		wantCash  int64
		wantFloat int64
	}{
		// A cash-out pays the customer from the drawer; the switch credits the
		// agent's e-value.
		{AePSWithdrawal, -500000, 500000},
		// A deposit takes the customer's cash into the drawer; the agent's
		// e-value pays for it.
		{AePSDeposit, 500000, -500000},
		{DMTSend, 500000, -500000},
		{BBPSBillPay, 500000, -500000},
	}
	for _, tc := range cases {
		t.Run(string(tc.kind), func(t *testing.T) {
			l := New()
			l.Rates = confirmedCard(t)
			// Open the day with cash and float, so neither balance can be
			// driven negative by the transaction under test.
			mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 1000000})
			mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 1000000})
			before := l.Replay()

			mustAppend(t, l, Entry{Kind: tc.kind, AmountPaise: 500000, SwitchRef: "RRN123"})
			after := l.Replay()

			if got := after.CashPaise - before.CashPaise; got != tc.wantCash {
				t.Errorf("drawer moved %d, want %d", got, tc.wantCash)
			}
			if got := after.FloatPaise - before.FloatPaise; got != tc.wantFloat {
				t.Errorf("float moved %d, want %d", got, tc.wantFloat)
			}
			if (after.CashPaise-before.CashPaise)*(after.FloatPaise-before.FloatPaise) >= 0 {
				t.Error("the two balances must move in opposite directions on a customer transaction")
			}
		})
	}
}

func TestTreasuryMovements(t *testing.T) {
	l := New()
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 2000000})
	if state := l.Replay(); state.CashPaise != 2000000 || state.FloatPaise != 0 {
		t.Fatalf("cash top-up: %d / %d", state.CashPaise, state.FloatPaise)
	}
	// E-value bought with the agent's own bank money does not touch the drawer.
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 1500000})
	if state := l.Replay(); state.CashPaise != 2000000 || state.FloatPaise != 1500000 {
		t.Fatalf("bank-funded float top-up: %d / %d", state.CashPaise, state.FloatPaise)
	}
	// E-value bought with drawer cash takes the cash out of the drawer.
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 500000, FundedFromDrawer: true})
	if state := l.Replay(); state.CashPaise != 1500000 || state.FloatPaise != 2000000 {
		t.Fatalf("drawer-funded float top-up: %d / %d", state.CashPaise, state.FloatPaise)
	}
	mustAppend(t, l, Entry{Kind: CashBanked, AmountPaise: 500000})
	mustAppend(t, l, Entry{Kind: FloatSettlement, AmountPaise: 200000})
	state := l.Replay()
	if state.CashPaise != 1000000 || state.FloatPaise != 1800000 {
		t.Fatalf("after banking and settling: %d / %d", state.CashPaise, state.FloatPaise)
	}
}

func TestCustomerFeeGoesToTheDrawerAndNotTheFloat(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 1000000})
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 1000000})
	mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000, FeePaise: 1000})
	state := l.Replay()
	// Rs 10,000 cash out, Rs 10 fee in: the drawer is down Rs 4,990 net.
	if state.CashPaise != 1000000-500000+1000 {
		t.Fatalf("drawer = %d", state.CashPaise)
	}
	if state.FloatPaise != 1500000 {
		t.Fatalf("a customer fee must not touch the float, got %d", state.FloatPaise)
	}

	// A fee has no place on the agent's own treasury movements.
	if _, err := l.Append(Entry{Kind: CashTopUp, AmountPaise: 100, FeePaise: 10, Day: testDay}, testNow()); err == nil {
		t.Fatal("a fee on a cash top-up should have been refused")
	}
}

// ---------- replaying twice gives the same answer ----------

// There is no stored total anywhere in this tool. Everything is replayed, and
// replaying is pure: the same log always produces the same balances, and a
// round trip through the data file changes nothing.
func TestReplayIsPureAndRepeatable(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	l.Settings.FloatFloorPaise = 200000
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 3000000})
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 4000000})
	w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000, SwitchRef: "A1"})
	mustAppend(t, l, Entry{Kind: AePSDeposit, AmountPaise: 250000, SwitchRef: "A2"})
	mustAppend(t, l, Entry{Kind: DMTSend, AmountPaise: 300000, FeePaise: 2000, SwitchRef: "A3"})
	mustAppend(t, l, Entry{Kind: BBPSBillPay, AmountPaise: 120000, SwitchRef: "A4"})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: w.Seq})
	mustAppend(t, l, Entry{Kind: CashCount, AmountPaise: 1}) // a figure, deliberately wrong

	first := l.Replay()
	second := l.Replay()
	if first.CashPaise != second.CashPaise || first.FloatPaise != second.FloatPaise {
		t.Fatalf("two replays disagreed: %d/%d vs %d/%d",
			first.CashPaise, first.FloatPaise, second.CashPaise, second.FloatPaise)
	}
	if !reflect.DeepEqual(first.Status, second.Status) {
		t.Fatal("two replays produced different statuses")
	}
	if !reflect.DeepEqual(first.Basis, second.Basis) {
		t.Fatal("two replays produced different derivations")
	}

	// And a round trip through the data file produces the same balances, so
	// nothing in the figures depends on anything held in memory.
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	reloaded := New()
	if err := json.Unmarshal(raw, reloaded); err != nil {
		t.Fatal(err)
	}
	reloaded.Normalise()
	third := reloaded.Replay()
	if third.CashPaise != first.CashPaise || third.FloatPaise != first.FloatPaise ||
		third.FloatVerifiedPaise != first.FloatVerifiedPaise {
		t.Fatalf("a reloaded ledger replayed differently: %+v vs %+v", third, first)
	}
}

func TestBalancesShowWhatTheyWereDerivedFrom(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 1000000})
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 1000000})
	mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 100000})
	mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 200000})
	state := l.Replay()

	var withdrawals *BasisLine
	for i := range state.Basis {
		if state.Basis[i].Kind == AePSWithdrawal {
			withdrawals = &state.Basis[i]
		}
	}
	if withdrawals == nil {
		t.Fatal("the derivation must have a line for the withdrawals")
	}
	if withdrawals.Count != 2 || withdrawals.CashPaise != -300000 || withdrawals.FloatPaise != 300000 {
		t.Fatalf("withdrawal derivation line wrong: %+v", withdrawals)
	}
	if !strings.Contains(state.CashBasis, FormatRupees(state.CashPaise)) {
		t.Fatalf("the cash basis must quote the figure it derives, got %q", state.CashBasis)
	}
	if !strings.Contains(state.FloatBasis, "cannot check them for you") {
		t.Fatalf("the float basis must admit the tool cannot confirm at the switch, got %q", state.FloatBasis)
	}
}

// ---------- the two impossibilities, which mean different things ----------

// The float cannot go below zero: the switch would have declined it. So the
// entry is REFUSED, with the fix named, and nothing is written.
func TestFloatBelowZeroIsRefusedWithTheFixNamed(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 5000000})
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 100000})

	_, err := l.Append(Entry{Kind: AePSDeposit, AmountPaise: 200000, Day: testDay}, testNow())
	if err == nil {
		t.Fatal("a deposit with no e-value behind it should have been refused")
	}
	if !errors.Is(err, ErrFloatWouldGoNegative) {
		t.Fatalf("the refusal must be the named float error, got %v", err)
	}
	if !strings.Contains(err.Error(), "Record the float top-up first") {
		t.Fatalf("the refusal must name the fix, got %q", err.Error())
	}
	if len(l.Entries) != 2 {
		t.Fatalf("a refused entry must not be written: %d entries", len(l.Entries))
	}
}

// The drawer going below zero is a different animal: the cash really moved, so
// the record stands and the inconsistency is reported — loudly, by name, at the
// entry where it happened — instead of being clamped to a comfortable zero.
func TestCashBelowZeroIsRecordedAndReportedNotClamped(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 5000000})
	// No cash was ever put in the drawer, and a cash-out is recorded anyway.
	paid := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 300000})

	state := l.Replay()
	if state.CashPaise != -300000 {
		t.Fatalf("the shortfall must be carried, not clamped: got %d", state.CashPaise)
	}
	var found *ReconError
	for i := range state.Recon {
		if state.Recon[i].Code == "cash-negative" {
			found = &state.Recon[i]
		}
	}
	if found == nil {
		t.Fatalf("a drawer below zero must be a named reconciliation error, got %+v", state.Recon)
	}
	if found.Seq != paid.Seq {
		t.Fatalf("the error must name the entry where it happened, got %d", found.Seq)
	}
	if !strings.Contains(found.Meaning, "never written down") {
		t.Fatalf("the meaning must explain the physical cause, got %q", found.Meaning)
	}
}

// A float below zero can only reach the log by somebody editing the data file.
// Replay still reports it, and says exactly that.
func TestFloatBelowZeroInAHandEditedFileIsStillReported(t *testing.T) {
	l := &Ledger{Entries: []Entry{
		{Seq: 1, Day: testDay, Kind: AePSDeposit, AmountPaise: 400000},
	}}
	state := l.Replay()
	if state.FloatPaise != -400000 {
		t.Fatalf("float = %d", state.FloatPaise)
	}
	var found *ReconError
	for i := range state.Recon {
		if state.Recon[i].Code == "float-negative" {
			found = &state.Recon[i]
		}
	}
	if found == nil {
		t.Fatalf("a float below zero must be reported, got %+v", state.Recon)
	}
	if !strings.Contains(found.Meaning, "cannot happen at the switch") {
		t.Fatalf("the meaning must say it is impossible at the switch, got %q", found.Meaning)
	}
	if !strings.Contains(found.Meaning, "edited outside it") {
		t.Fatalf("the meaning must point at the data file, got %q", found.Meaning)
	}
}

// ---------- pending, confirmed, reversed ----------

func TestNothingIsSettledUntilTheAgentSaysSo(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	cash := mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 2000000})
	float := mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 2000000})
	// A top-up needs confirming too — the agent paid their BC and the e-value
	// is supposed to have landed, which is not the same as having landed.
	mustAppend(t, l, Entry{Kind: Confirm, Ref: cash.Seq})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: float.Seq})

	w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000})

	state := l.Replay()
	if state.Status[w.Seq] != Pending {
		t.Fatalf("a new transaction must start pending, got %q", state.Status[w.Seq])
	}
	// The cash moved, so the drawer counts it; the float credit is not yet
	// verified, so the verified float does not.
	if state.CashPaise != 1500000 {
		t.Fatalf("drawer = %d", state.CashPaise)
	}
	if state.FloatPaise != 2500000 {
		t.Fatalf("the switch's view of the float = %d", state.FloatPaise)
	}
	if state.UnverifiedFloatPaise != 500000 {
		t.Fatalf("unverified float = %d, want 500000", state.UnverifiedFloatPaise)
	}
	if state.FloatVerifiedPaise != 2000000 {
		t.Fatalf("only the confirmed top-up is verified, got %d", state.FloatVerifiedPaise)
	}
	if state.PendingCount != 1 {
		t.Fatalf("pending count = %d, want 1", state.PendingCount)
	}

	mustAppend(t, l, Entry{Kind: Confirm, Ref: w.Seq})
	state = l.Replay()
	if state.Status[w.Seq] != ConfirmedByAgent {
		t.Fatalf("status = %q", state.Status[w.Seq])
	}
	if state.UnverifiedFloatPaise != 0 || state.PendingCount != 0 {
		t.Fatalf("after confirming: unverified %d, pending %d", state.UnverifiedFloatPaise, state.PendingCount)
	}
	if state.FloatVerifiedPaise != state.FloatPaise {
		t.Fatalf("with nothing pending the two float figures must agree: %d vs %d", state.FloatVerifiedPaise, state.FloatPaise)
	}

	// A transaction is annotated once.
	if _, err := l.Append(Entry{Kind: Confirm, Ref: w.Seq, Day: testDay}, testNow()); err == nil {
		t.Fatal("confirming twice should have been refused")
	}
	if _, err := l.Append(Entry{Kind: Reverse, Ref: w.Seq, Day: testDay}, testNow()); err == nil {
		t.Fatal("reversing a confirmed transaction should have been refused")
	}
	if _, err := l.Append(Entry{Kind: Confirm, Ref: 999, Day: testDay}, testNow()); err == nil {
		t.Fatal("confirming an entry that is not there should have been refused")
	}
}

// A reversal restores both balances through a NEW entry. The original is never
// touched — and the cash the agent already handed over only comes back if it
// actually came back.
func TestReversalRestoresThroughANewEntryAndNeverDeletes(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 2000000})
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 2000000})
	w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000, SwitchRef: "RRN-9", CustomerRef: "Lakshmi, ward 4"})
	original := l.Entries[w.Seq-1]

	// The customer hands the whole Rs 5,000 back across the counter.
	mustAppend(t, l, Entry{Kind: Reverse, Ref: w.Seq, CashReturnedPaise: 500000, Note: "switch reversed it"})

	if len(l.Entries) != 4 {
		t.Fatalf("a reversal is a new entry: %d entries", len(l.Entries))
	}
	if !reflect.DeepEqual(l.Entries[w.Seq-1], original) {
		t.Fatal("the original entry must be byte-for-byte what it was")
	}

	state := l.Replay()
	if state.Status[w.Seq] != Reversed {
		t.Fatalf("status = %q", state.Status[w.Seq])
	}
	if state.CashPaise != 2000000 {
		t.Fatalf("with the cash returned the drawer is back to 2000000, got %d", state.CashPaise)
	}
	if state.FloatPaise != 2000000 {
		t.Fatalf("the float credit must be clawed back, got %d", state.FloatPaise)
	}
	if state.ReversalCashGapPaise != 0 {
		t.Fatalf("nothing is missing, got a gap of %d", state.ReversalCashGapPaise)
	}
}

// The reversal that actually breaks a till: the switch reverses it and the
// customer has walked off with the notes. The float comes back; the cash does
// not, and the hole is named rather than netted away.
func TestAReversalWithNoCashBackLeavesANamedHole(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 2000000})
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 2000000})
	w := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000})
	mustAppend(t, l, Entry{Kind: Reverse, Ref: w.Seq})

	state := l.Replay()
	if state.CashPaise != 1500000 {
		t.Fatalf("the cash did not come back, so the drawer stays down: %d", state.CashPaise)
	}
	if state.FloatPaise != 2000000 {
		t.Fatalf("the float credit must be clawed back, got %d", state.FloatPaise)
	}
	if state.ReversalCashGapPaise != 500000 {
		t.Fatalf("the hole must be named and sized, got %d", state.ReversalCashGapPaise)
	}

	// More cash cannot come back than went across the counter.
	d := mustAppend(t, l, Entry{Kind: AePSDeposit, AmountPaise: 100000})
	if _, err := l.Append(Entry{Kind: Reverse, Ref: d.Seq, CashReturnedPaise: 200000, Day: testDay}, testNow()); err == nil {
		t.Fatal("returning more than was taken should have been refused")
	}
	// Reversing a deposit pays the customer's cash back out of the drawer.
	mustAppend(t, l, Entry{Kind: Reverse, Ref: d.Seq, CashReturnedPaise: 100000})
	state = l.Replay()
	if state.CashPaise != 1500000 {
		t.Fatalf("after giving the deposit back the drawer is 1500000, got %d", state.CashPaise)
	}
}

// ---------- the commission snapshot ----------

// A rate change cannot rewrite what a past transaction earned. The snapshot was
// taken when the entry was recorded and it is never recomputed.
func TestARateChangeCannotRewritePastEarnings(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t) // Rs 11.80 flat, 18% inclusive
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 5000000})
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 5000000})
	first := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: first.Seq})

	if first.Commission.GrossPaise != 1180 || first.Commission.NetPaise != 1000 {
		t.Fatalf("the snapshot is wrong: %+v", first.Commission)
	}
	before := l.EarningsBetween(testDay, testDay)

	// The BC changes the rate. Nothing about yesterday changes.
	if err := l.Rates.Put(ServiceRate{Service: AePSWithdrawal, FlatPaise: 50000, Source: "new sheet", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	if l.Entries[first.Seq-1].Commission.GrossPaise != 1180 {
		t.Fatalf("the stored snapshot moved: %+v", l.Entries[first.Seq-1].Commission)
	}
	after := l.EarningsBetween(testDay, testDay)
	if after.NetPaise != before.NetPaise {
		t.Fatalf("earnings moved with the rate: %d then %d", before.NetPaise, after.NetPaise)
	}

	// A transaction recorded from now on carries the new rate.
	second := mustAppend(t, l, Entry{Kind: AePSWithdrawal, AmountPaise: 500000})
	if second.Commission.GrossPaise != 50000 {
		t.Fatalf("the new rate should apply from now on, got %+v", second.Commission)
	}

	// The indicative figure says what the window would pay at today's card,
	// and is kept apart from earnings.
	latest := l.EarningsBetween(testDay, testDay)
	if latest.IndicativeNetPaise == latest.NetPaise {
		t.Fatal("the indicative recomputation must not be the same thing as earnings")
	}
	if !strings.Contains(latest.IndicativeBasis, "not earnings") {
		t.Fatalf("the indicative basis must say what it is not, got %q", latest.IndicativeBasis)
	}
}

func TestATransactionRecordedBeforeAnyRateIsNotBackFilled(t *testing.T) {
	l := New()
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 5000000})
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 5000000})
	early := mustAppend(t, l, Entry{Kind: BBPSBillPay, AmountPaise: 100000})
	if early.Commission.Earned() {
		t.Fatal("there was no rate, so nothing was computed")
	}
	mustAppend(t, l, Entry{Kind: Confirm, Ref: early.Seq})

	l.Rates = confirmedCard(t)
	earnings := l.EarningsBetween(testDay, testDay)
	if earnings.NotComputed != 1 {
		t.Fatalf("the uncomputed transaction must be counted, got %d", earnings.NotComputed)
	}
	if !earnings.Draft {
		t.Fatal("a window holding an uncomputed transaction must be draft")
	}
	if earnings.NetPaise != 0 {
		t.Fatalf("nothing was earned on it, got %d", earnings.NetPaise)
	}
	if l.Entries[early.Seq-1].Commission.Earned() {
		t.Fatal("setting a rate must not back-fill a snapshot")
	}
}

func TestPendingCommissionIsNeverCountedAsEarned(t *testing.T) {
	l := New()
	l.Rates = confirmedCard(t)
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 5000000})
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 5000000})
	a := mustAppend(t, l, Entry{Kind: DMTSend, AmountPaise: 100000})
	b := mustAppend(t, l, Entry{Kind: DMTSend, AmountPaise: 100000})
	mustAppend(t, l, Entry{Kind: Confirm, Ref: a.Seq})
	mustAppend(t, l, Entry{Kind: Reverse, Ref: b.Seq, CashReturnedPaise: 100000})

	earnings := l.EarningsBetween("", "")
	if earnings.NetPaise != 1000 {
		t.Fatalf("only the confirmed one is earned, got %d", earnings.NetPaise)
	}
	if earnings.ReversedCount != 1 {
		t.Fatalf("reversed count = %d", earnings.ReversedCount)
	}

	c := mustAppend(t, l, Entry{Kind: DMTSend, AmountPaise: 100000})
	_ = c
	earnings = l.EarningsBetween("", "")
	if earnings.NetPaise != 1000 {
		t.Fatalf("a pending transaction must not be added to earnings, got %d", earnings.NetPaise)
	}
	if earnings.PendingCount != 1 || earnings.PendingNetPaise != 1000 {
		t.Fatalf("the pending figure must be kept apart: %d / %d", earnings.PendingCount, earnings.PendingNetPaise)
	}
	if !strings.Contains(earnings.Basis, "NOT counted as earned") {
		t.Fatalf("the basis must say pending is not earned, got %q", earnings.Basis)
	}
}

// ---------- what this tool refuses to hold ----------

func TestAadhaarLikeInputIsRefused(t *testing.T) {
	l := New()
	for _, bad := range []string{"123456789012", "1234 5678 9012", "1234-5678-9012", "aadhaar 123456789012 ok"} {
		if _, err := l.Append(Entry{Kind: CashTopUp, AmountPaise: 100, CustomerRef: bad, Day: testDay}, testNow()); err == nil {
			t.Fatalf("%q should have been refused as a customer note", bad)
		}
	}
	if _, err := l.Append(Entry{Kind: CashTopUp, AmountPaise: 100, Note: "ref 9876 5432 1098", Day: testDay}, testNow()); err == nil {
		t.Fatal("an Aadhaar-looking free note should have been refused")
	}
	// A name, a landmark or an RRN is fine.
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 100, CustomerRef: "Lakshmi, ward 4", SwitchRef: "RRN 123456789012"})
}

func TestEntryValidation(t *testing.T) {
	l := New()
	mustAppend(t, l, Entry{Kind: FloatTopUp, AmountPaise: 1000000})
	mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 1000000})

	bad := []struct {
		name  string
		entry Entry
	}{
		{"no kind", Entry{AmountPaise: 100}},
		// A select that posts its own label text instead of a value must fail
		// loudly rather than landing in the register as something else.
		{"a label instead of a value", Entry{Kind: Kind("— choose a service —"), AmountPaise: 100}},
		{"zero amount", Entry{Kind: AePSDeposit}},
		{"negative amount", Entry{Kind: AePSDeposit, AmountPaise: -1}},
		{"negative fee", Entry{Kind: AePSDeposit, AmountPaise: 100, FeePaise: -1}},
		{"a movement referencing another entry", Entry{Kind: AePSDeposit, AmountPaise: 100, Ref: 1}},
		{"funded from the drawer on the wrong kind", Entry{Kind: CashTopUp, AmountPaise: 100, FundedFromDrawer: true}},
		{"an amount on a confirmation", Entry{Kind: Confirm, Ref: 1, AmountPaise: 100}},
		{"cash returned on a confirmation", Entry{Kind: Confirm, Ref: 1, CashReturnedPaise: 100}},
		{"a negative count", Entry{Kind: CashCount, AmountPaise: -1}},
		{"a reference on a count", Entry{Kind: CashCount, AmountPaise: 100, Ref: 1}},
		{"a future business day", Entry{Kind: CashTopUp, AmountPaise: 100, Day: "2099-01-01"}},
		{"a day that is not a date", Entry{Kind: CashTopUp, AmountPaise: 100, Day: "15/12/2026"}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			entry := tc.entry
			if entry.Day == "" {
				entry.Day = testDay
			}
			if _, err := l.Append(entry, testNow()); err == nil {
				t.Fatal("should have been refused")
			}
		})
	}
}

// The recording time is the tool's and the business day is the operator's, and
// they are kept apart. An earlier business day is allowed; the future is not.
func TestRecordingTimeAndBusinessDayAreSeparate(t *testing.T) {
	l := New()
	saved := mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 100, Day: "2026-12-14", OccurredAt: "about 9 in the morning"})
	if saved.Day != "2026-12-14" {
		t.Fatalf("the operator's day was not kept: %q", saved.Day)
	}
	if !saved.RecordedAt.Equal(testNow()) {
		t.Fatalf("the recording time must be the tool's: %v", saved.RecordedAt)
	}
	if saved.OccurredAt != "about 9 in the morning" {
		t.Fatalf("the operator's own time note was not kept: %q", saved.OccurredAt)
	}
	// An empty day means today.
	today := mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: 100, Day: ""})
	if today.Day != testDay {
		t.Fatalf("an empty day should mean today, got %q", today.Day)
	}
}

func TestSequenceNumbersAreTheRecordingOrder(t *testing.T) {
	l := New()
	for i := 1; i <= 4; i++ {
		saved := mustAppend(t, l, Entry{Kind: CashTopUp, AmountPaise: int64(i) * 100})
		if saved.Seq != i {
			t.Fatalf("entry %d got sequence %d", i, saved.Seq)
		}
	}
}

func TestParseKindRefusesAnythingUnknown(t *testing.T) {
	if _, err := ParseKind("aeps-withdrawal"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseKind("AePS-Withdrawal"); err != nil {
		t.Fatalf("case should not matter: %v", err)
	}
	for _, bad := range []string{"", "   ", "withdrawal", "— choose —"} {
		if _, err := ParseKind(bad); err == nil {
			t.Fatalf("%q should have been refused", bad)
		}
	}
}
