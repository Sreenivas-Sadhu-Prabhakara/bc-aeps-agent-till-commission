package till

import "testing"

// The rounding rule, stated in money.go, proven here: a percentage of an amount
// is rounded HALF UP at the paise. These cases sit either side of the halfway
// point on purpose.
func TestPercentOfRoundsHalfUp(t *testing.T) {
	cases := []struct {
		name   string
		amount int64
		bps    int64
		want   int64
	}{
		{"nothing of nothing", 0, 150, 0},
		{"no rate", 100000, 0, 0},
		{"exact", 100000, 150, 1500},                     // 1.5% of Rs 1000.00 = Rs 15.00
		{"below the half rounds down", 12345, 150, 185},  // 185.175 paise
		{"exactly the half rounds up", 37100, 50, 186},   // 185.5 paise
		{"just over the half rounds up", 37101, 50, 186}, // 185.505 paise
		{"just under the half rounds down", 37099, 50, 185},
		{"one paise of a big amount", 2, 5000, 1}, // 1.0 paise
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := percentOf(tc.amount, tc.bps); got != tc.want {
				t.Fatalf("percentOf(%d, %d) = %d, want %d", tc.amount, tc.bps, got, tc.want)
			}
		})
	}
}

func TestGSTInclusiveExtractsFromGross(t *testing.T) {
	// A gross of Rs 11.80 inclusive of 18% GST holds Rs 1.80 of GST.
	if got := gstInclusive(1180, 1800); got != 180 {
		t.Fatalf("gstInclusive(1180, 1800) = %d, want 180", got)
	}
	// And the extraction rounds half up like everything else: 500 x 1800 /
	// 11800 = 76.27 paise.
	if got := gstInclusive(500, 1800); got != 76 {
		t.Fatalf("gstInclusive(500, 1800) = %d, want 76", got)
	}
	if got := gstInclusive(1000, 0); got != 0 {
		t.Fatalf("no rate must extract nothing, got %d", got)
	}
}

func TestParseRupees(t *testing.T) {
	ok := []struct {
		text string
		want int64
	}{
		{"1500", 150000},
		{"1500.50", 150050},
		{"1,500.5", 150050},
		{" ₹2000 ", 200000},
		{"0.01", 1},
		{".5", 50},
		{"-10.25", -1025},
	}
	for _, tc := range ok {
		got, err := ParseRupees(tc.text)
		if err != nil {
			t.Fatalf("ParseRupees(%q): %v", tc.text, err)
		}
		if got != tc.want {
			t.Fatalf("ParseRupees(%q) = %d, want %d", tc.text, got, tc.want)
		}
	}

	// A third decimal place is refused rather than quietly dropped: a dropped
	// digit is a wrong amount, and a wrong amount here is somebody's money.
	for _, bad := range []string{"", "abc", "10.005", "1.2.3", "Rs ten"} {
		if _, err := ParseRupees(bad); err == nil {
			t.Fatalf("ParseRupees(%q) should have been refused", bad)
		}
	}
}

func TestFormatRupees(t *testing.T) {
	cases := map[int64]string{0: "0.00", 1: "0.01", 150050: "1500.50", -1025: "-10.25", 100: "1.00"}
	for paise, want := range cases {
		if got := FormatRupees(paise); got != want {
			t.Fatalf("FormatRupees(%d) = %q, want %q", paise, got, want)
		}
	}
	if got := FormatBps(1800); got != "18.00%" {
		t.Fatalf("FormatBps(1800) = %q", got)
	}
	if got := FormatBps(25); got != "0.25%" {
		t.Fatalf("FormatBps(25) = %q", got)
	}
}
