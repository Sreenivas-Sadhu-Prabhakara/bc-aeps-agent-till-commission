package till

import (
	"strings"
	"testing"
)

// Every rate in these tests is INVENTED FOR THE TEST. They prove the
// arithmetic, not any BC's rate sheet, and no figure here is shipped in the
// tool: a fresh ledger has no rate at all.

func TestNoRateIsNeverAQuietZero(t *testing.T) {
	card := RateCard{}
	got := card.Compute(AePSWithdrawal, 500000)
	if got.Earned() {
		t.Fatal("a service with no rate must not report an earned commission")
	}
	if got.NetPaise != 0 || got.GrossPaise != 0 {
		t.Fatalf("figures should be zero alongside the problem, got %+v", got)
	}
	if !strings.Contains(got.Problem, ErrNoRate.Error()) {
		t.Fatalf("the problem must name the missing rate, got %q", got.Problem)
	}
	if !got.Draft {
		t.Fatal("a commission with no rate behind it must be draft")
	}
}

func TestFlatAndPercentRates(t *testing.T) {
	card := RateCard{}
	// Flat per transaction.
	if err := card.Put(ServiceRate{Service: AePSWithdrawal, FlatPaise: 500, Source: "test sheet", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	flat := card.Compute(AePSWithdrawal, 1000000)
	if flat.GrossPaise != 500 {
		t.Fatalf("flat gross = %d, want 500", flat.GrossPaise)
	}
	if !strings.Contains(flat.Basis, "flat per transaction") {
		t.Fatalf("the basis must derive the figure, got %q", flat.Basis)
	}

	// Percentage of the amount.
	if err := card.Put(ServiceRate{Service: DMTSend, Bps: 50, Source: "test sheet", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	percent := card.Compute(DMTSend, 1000000) // 0.5% of Rs 10,000
	if percent.GrossPaise != 5000 {
		t.Fatalf("percent gross = %d, want 5000", percent.GrossPaise)
	}

	// Flat plus percentage together.
	if err := card.Put(ServiceRate{Service: BBPSBillPay, FlatPaise: 200, Bps: 25, Source: "test sheet", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	both := card.Compute(BBPSBillPay, 400000) // Rs 2 + 0.25% of Rs 4000 = Rs 2 + Rs 10
	if both.GrossPaise != 1200 {
		t.Fatalf("flat+percent gross = %d, want 1200", both.GrossPaise)
	}
}

func TestFloorAndCapClampAndSaySo(t *testing.T) {
	card := RateCard{}
	if err := card.Put(ServiceRate{Service: AePSDeposit, Bps: 100, MinPaise: 300, MaxPaise: 2000, Source: "s", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	low := card.Compute(AePSDeposit, 10000) // 1% of Rs 100 = Rs 1, below the Rs 3 floor
	if low.GrossPaise != 300 {
		t.Fatalf("floor should lift it to 300, got %d", low.GrossPaise)
	}
	if !strings.Contains(low.Basis, "floor") {
		t.Fatalf("the basis must say the floor applied, got %q", low.Basis)
	}
	high := card.Compute(AePSDeposit, 1000000) // 1% of Rs 10,000 = Rs 100, above the Rs 20 cap
	if high.GrossPaise != 2000 {
		t.Fatalf("cap should hold it at 2000, got %d", high.GrossPaise)
	}
	if !strings.Contains(high.Basis, "cap") {
		t.Fatalf("the basis must say the cap applied, got %q", high.Basis)
	}
}

func TestSlabsAndTheMissThatIsNotZero(t *testing.T) {
	card := RateCard{}
	rate := ServiceRate{
		Service: AePSWithdrawal,
		Bands: []Band{
			{FromPaise: 10000, ToPaise: 50000, FlatPaise: 400},
			{FromPaise: 50001, ToPaise: 100000, FlatPaise: 700},
			{FromPaise: 100001, ToPaise: 0, Bps: 60},
		},
		Source: "test sheet", Confirmed: true,
	}
	if err := card.Put(rate); err != nil {
		t.Fatal(err)
	}

	inFirst := card.Compute(AePSWithdrawal, 30000)
	if inFirst.GrossPaise != 400 {
		t.Fatalf("first slab = %d, want 400", inFirst.GrossPaise)
	}
	onBoundary := card.Compute(AePSWithdrawal, 50000)
	if onBoundary.GrossPaise != 400 {
		t.Fatalf("the slab's own upper bound belongs to it, got %d", onBoundary.GrossPaise)
	}
	justOver := card.Compute(AePSWithdrawal, 50001)
	if justOver.GrossPaise != 700 {
		t.Fatalf("second slab = %d, want 700", justOver.GrossPaise)
	}
	openEnded := card.Compute(AePSWithdrawal, 500000) // 0.6% of Rs 5000
	if openEnded.GrossPaise != 3000 {
		t.Fatalf("open-ended slab = %d, want 3000", openEnded.GrossPaise)
	}

	// An amount below every slab must be a NAMED MISS, never a zero that
	// reads as "this one pays nothing".
	miss := card.Compute(AePSWithdrawal, 5000)
	if miss.Earned() {
		t.Fatal("an amount outside every slab must not report an earned commission")
	}
	if !strings.Contains(miss.Problem, ErrNoBandForAmount.Error()) {
		t.Fatalf("the problem must name the slab miss, got %q", miss.Problem)
	}
	if !strings.Contains(miss.Basis, "will not guess") {
		t.Fatalf("the basis must refuse to guess, got %q", miss.Basis)
	}
}

func TestRateValidation(t *testing.T) {
	bad := []struct {
		name string
		rate ServiceRate
	}{
		{"not a service", ServiceRate{Service: CashTopUp, FlatPaise: 100}},
		{"negative", ServiceRate{Service: DMTSend, FlatPaise: -1}},
		{"floor above cap", ServiceRate{Service: DMTSend, MinPaise: 500, MaxPaise: 100}},
		{"confirmed with no source", ServiceRate{Service: DMTSend, FlatPaise: 100, Confirmed: true}},
		{"slab ends before it starts", ServiceRate{Service: DMTSend, Bands: []Band{{FromPaise: 500, ToPaise: 100}}}},
		{"open-ended slab not last", ServiceRate{Service: DMTSend, Bands: []Band{
			{FromPaise: 100, ToPaise: 0}, {FromPaise: 200, ToPaise: 300},
		}}},
		{"overlapping slabs", ServiceRate{Service: DMTSend, Bands: []Band{
			{FromPaise: 100, ToPaise: 500}, {FromPaise: 400, ToPaise: 900},
		}}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.rate.Validate(); err == nil {
				t.Fatal("should have been refused")
			}
		})
	}
	good := ServiceRate{Service: DMTSend, FlatPaise: 100, Bps: 10, MinPaise: 50, MaxPaise: 5000, Source: "my BC rate sheet 2026-04-01", Confirmed: true}
	if err := good.Validate(); err != nil {
		t.Fatalf("a usable rate was refused: %v", err)
	}
}

func TestGSTNettingBothWays(t *testing.T) {
	base := ServiceRate{Service: BBPSBillPay, FlatPaise: 1180, Source: "s", Confirmed: true}

	inclusive := RateCard{GST: GST{Bps: 1800, Mode: "inclusive", Source: "operator note", Confirmed: true}}
	if err := inclusive.Put(base); err != nil {
		t.Fatal(err)
	}
	got := inclusive.Compute(BBPSBillPay, 100000)
	if got.GrossPaise != 1180 || got.GSTPaise != 180 || got.NetPaise != 1000 {
		t.Fatalf("inclusive netting wrong: %+v", got)
	}
	if got.Draft {
		t.Fatal("a confirmed rate and a confirmed GST setting should not be draft")
	}

	exclusive := RateCard{GST: GST{Bps: 1800, Mode: "exclusive", Source: "operator note", Confirmed: true}}
	if err := exclusive.Put(base); err != nil {
		t.Fatal(err)
	}
	got = exclusive.Compute(BBPSBillPay, 100000)
	if got.GrossPaise != 1180 || got.GSTPaise != 212 || got.NetPaise != 1180 {
		t.Fatalf("exclusive netting wrong: %+v", got)
	}
}

func TestUnsetGSTIsDraftAndSaysSo(t *testing.T) {
	card := RateCard{}
	if err := card.Put(ServiceRate{Service: DMTSend, FlatPaise: 500, Source: "s", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	got := card.Compute(DMTSend, 100000)
	if !got.Draft {
		t.Fatal("an unset GST setting must leave the figure draft")
	}
	if got.GSTPaise != 0 || got.NetPaise != 500 {
		t.Fatalf("with GST unset the net is the gross, got %+v", got)
	}
	if !strings.Contains(got.Basis, "check the rules") {
		t.Fatalf("the basis must tell the operator to check the rules, got %q", got.Basis)
	}
}

func TestUnconfirmedNamesEveryGap(t *testing.T) {
	card := RateCard{}
	gaps := card.Unconfirmed(nil)
	// Four services with no rate, plus GST.
	if len(gaps) != 5 {
		t.Fatalf("an empty card should name 5 gaps, got %d: %v", len(gaps), gaps)
	}

	for _, info := range Services() {
		if err := card.Put(ServiceRate{Service: info.Kind, FlatPaise: 100, Source: "s", Confirmed: true}); err != nil {
			t.Fatal(err)
		}
	}
	card.GST = GST{Bps: 1800, Mode: "inclusive", Source: "s", Confirmed: true}
	if gaps := card.Unconfirmed(nil); len(gaps) != 0 {
		t.Fatalf("a fully confirmed card should name no gaps, got %v", gaps)
	}

	// An entered but unconfirmed rate is still a gap: entering a figure is not
	// checking it.
	if err := card.Put(ServiceRate{Service: DMTSend, FlatPaise: 100, Source: "s"}); err != nil {
		t.Fatal(err)
	}
	if gaps := card.Unconfirmed(nil); len(gaps) != 1 {
		t.Fatalf("an unconfirmed rate must still be a gap, got %v", gaps)
	}
}

func TestGSTValidation(t *testing.T) {
	bad := []GST{
		{Mode: "maybe"},
		{Bps: -100},
		{Confirmed: true},
		{Mode: "inclusive", Bps: 1800, Confirmed: true},
	}
	for i, g := range bad {
		if err := g.Validate(); err == nil {
			t.Fatalf("GST case %d should have been refused: %+v", i, g)
		}
	}
	if err := (GST{Mode: "inclusive", Bps: 1800, Source: "note", Confirmed: true}).Validate(); err != nil {
		t.Fatalf("a usable GST setting was refused: %v", err)
	}
}
