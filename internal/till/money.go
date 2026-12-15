// Package till is the whole of the BC/AePS agent till: the append-only entry
// log, the two balances replayed from it, the commission snapshot taken when an
// entry is recorded, and the day close that refuses to call an uncounted day
// balanced.
//
// Nothing in this package reads the clock except where it is handed one, makes
// a network call, or writes a file. It is pure arithmetic over entries, so
// every rule in it is covered by a test.
package till

import (
	"fmt"
	"strconv"
	"strings"
)

// Money in this tool is always an int64 count of paise. There is no float64
// anywhere near an amount: a drawer short by one paise after a day of
// percentages is a drawer the agent cannot explain, and binary floating point
// produces exactly that. Rupees exist only at the edges — in what the operator
// types and in what the interface prints.
//
// ROUNDING RULE, stated once and tested: a percentage of an amount is rounded
// HALF UP at the paise. Amounts in this tool are never negative, so half up and
// half away from zero are the same thing here; the sign cases that separate them
// cannot arise. Addition, subtraction and clamping are exact.

// RupeesPerPaise is 100. Named so the conversions below read as conversions.
const RupeesPerPaise = 100

// percentOf returns bps basis points of amount, rounded half up at the paise.
// 10000 bps is 100 per cent, so 150 bps is 1.5 per cent.
func percentOf(amountPaise, bps int64) int64 {
	if bps == 0 || amountPaise == 0 {
		return 0
	}
	return (amountPaise*bps + 5000) / 10000
}

// gstInclusive extracts the GST already inside a gross figure: gross × bps /
// (10000 + bps), rounded half up at the paise. This is the netting a BC agent
// actually needs, because commission is usually credited inclusive of GST and
// what reaches the agent is the remainder.
func gstInclusive(grossPaise, bps int64) int64 {
	if bps <= 0 || grossPaise == 0 {
		return 0
	}
	divisor := 10000 + bps
	return (grossPaise*bps + divisor/2) / divisor
}

// FormatRupees prints paise as a plain rupee figure with two decimals. It is
// used in the derivation sentences this package returns, so the operator reads
// the same number the interface shows.
func FormatRupees(paise int64) string {
	sign := ""
	if paise < 0 {
		sign = "-"
		paise = -paise
	}
	return fmt.Sprintf("%s%d.%02d", sign, paise/RupeesPerPaise, paise%RupeesPerPaise)
}

// ParseRupees reads an amount the operator typed — "1500", "1500.50", "₹1,500.5"
// — into paise. It refuses anything with more than two decimal places rather
// than silently dropping the third, because a dropped digit is a wrong amount
// and a wrong amount in this register is somebody's money.
func ParseRupees(text string) (int64, error) {
	raw := strings.TrimSpace(text)
	raw = strings.ReplaceAll(raw, ",", "")
	raw = strings.ReplaceAll(raw, "₹", "")
	raw = strings.ReplaceAll(raw, " ", "")
	if raw == "" {
		return 0, fmt.Errorf("no amount was given")
	}
	negative := false
	if strings.HasPrefix(raw, "-") {
		negative, raw = true, raw[1:]
	}
	whole, frac, hasFrac := strings.Cut(raw, ".")
	if whole == "" {
		whole = "0"
	}
	rupees, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not an amount", text)
	}
	var paise int64
	if hasFrac {
		if len(frac) > 2 {
			return 0, fmt.Errorf("%q has more than two decimal places; amounts here are rupees and paise", text)
		}
		for len(frac) < 2 {
			frac += "0"
		}
		paise, err = strconv.ParseInt(frac, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%q is not an amount", text)
		}
	}
	total := rupees*RupeesPerPaise + paise
	if negative {
		total = -total
	}
	return total, nil
}

// FormatBps prints basis points as a percentage, for the derivation sentences.
func FormatBps(bps int64) string {
	sign := ""
	if bps < 0 {
		sign = "-"
		bps = -bps
	}
	return fmt.Sprintf("%s%d.%02d%%", sign, bps/100, bps%100)
}
