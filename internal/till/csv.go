package till

import (
	"encoding/csv"
	"fmt"
	"io"
	"time"
)

// The exports below are THIS TOOL'S OWN working layout. They are not a
// prescribed register, a statutory return or a format any BC, bank or scheme
// has published. Check anything you are asked to file against the form you are
// asked to file it on. The header row of every export says so in its own
// first line, so a sheet that has travelled away from this tool still carries
// the warning.

const exportNotice = "THIS TOOL'S OWN WORKING LAYOUT - not a prescribed register or return; check against the form you are asked to file"

// WriteLedgerCSV writes the whole append-only log, with each entry's derived
// status and its commission snapshot.
func WriteLedgerCSV(w io.Writer, l *Ledger) error {
	state := l.Replay()
	out := csv.NewWriter(w)
	if err := out.Write([]string{exportNotice}); err != nil {
		return err
	}
	if err := out.Write([]string{
		"seq", "recorded_at_utc", "business_day", "time_of_day_note", "kind", "kind_label",
		"amount_paise", "customer_fee_paise", "funded_from_drawer", "references_entry",
		"cash_returned_paise", "cash_leg_paise", "float_leg_paise", "status",
		"commission_gross_paise", "commission_gst_paise", "commission_net_paise",
		"commission_draft", "commission_problem", "switch_ref", "customer_note", "note",
	}); err != nil {
		return err
	}
	for _, entry := range l.Entries {
		legsOf := state.applied[entry.Seq]
		status := string(state.Status[entry.Seq])
		if !entry.Kind.IsMovement() {
			status = ""
		}
		if err := out.Write([]string{
			fmt.Sprint(entry.Seq),
			entry.RecordedAt.UTC().Format(time.RFC3339),
			entry.Day,
			entry.OccurredAt,
			string(entry.Kind),
			entry.Kind.Label(),
			fmt.Sprint(entry.AmountPaise),
			fmt.Sprint(entry.FeePaise),
			boolText(entry.FundedFromDrawer),
			refText(entry.Ref),
			fmt.Sprint(entry.CashReturnedPaise),
			fmt.Sprint(legsOf[0]),
			fmt.Sprint(legsOf[1]),
			status,
			fmt.Sprint(entry.Commission.GrossPaise),
			fmt.Sprint(entry.Commission.GSTPaise),
			fmt.Sprint(entry.Commission.NetPaise),
			boolText(entry.Commission.Draft),
			entry.Commission.Problem,
			entry.SwitchRef,
			entry.CustomerRef,
			entry.Note,
		}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

// WriteDayCloseCSV writes one day's tally. A day that is not a clean tally is
// stamped DRAFT on its first line and every blocker is written out, so nobody
// can read a sheet from this tool as a balanced day when it was not one.
func WriteDayCloseCSV(w io.Writer, close DayClose) error {
	out := csv.NewWriter(w)
	stamp := "CLEAN TALLY"
	if close.Draft {
		stamp = "DRAFT - NOT A TALLY"
	}
	rows := [][]string{
		{exportNotice},
		{"status", stamp},
		{"business_day", close.Day},
		{"verdict", close.Verdict},
		{""},
		{"figure", "paise", "basis"},
		{"opening_cash", fmt.Sprint(close.OpeningCashPaise), ""},
		{"cash_moved_on_the_day", fmt.Sprint(close.DayCashPaise), ""},
		{"closing_cash_derived", fmt.Sprint(close.ClosingCashPaise), close.CashBasis},
		{"cash_counted", countedText(close.HasCashCount, close.CountedCashPaise), cashCountBasis(close)},
		{"cash_variance", varianceText(close.HasCashCount, close.CashVariancePaise), close.CashStatus},
		{"opening_float", fmt.Sprint(close.OpeningFloatPaise), ""},
		{"float_moved_on_the_day", fmt.Sprint(close.DayFloatPaise), ""},
		{"closing_float_derived", fmt.Sprint(close.ClosingFloatPaise), close.FloatBasis},
		{"float_counted", countedText(close.HasFloatCount, close.CountedFloatPaise), floatCountBasis(close)},
		{"float_variance", varianceText(close.HasFloatCount, close.FloatVariancePaise), close.FloatStatus},
		{"unconfirmed_transactions", fmt.Sprint(close.PendingCount), "float riding on them, paise: " + fmt.Sprint(close.PendingFloatPaise)},
		{"reversed_transactions", fmt.Sprint(close.ReversedCount), "cash a reversal did not put back, paise: " + fmt.Sprint(close.ReversalCashGapPaise)},
		{"commission_net_earned", fmt.Sprint(close.Earnings.NetPaise), close.Earnings.Basis},
		{"commission_net_pending", fmt.Sprint(close.Earnings.PendingNetPaise), "not earned"},
		{"commission_gst", fmt.Sprint(close.Earnings.GSTPaise), "GST netting is the operator's own setting - check current rules"},
		{""},
		{"what is in the way"},
	}
	if len(close.Blockers) == 0 {
		rows = append(rows, []string{"nothing"})
	}
	for _, blocker := range close.Blockers {
		rows = append(rows, []string{blocker})
	}
	for _, row := range rows {
		if err := out.Write(row); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

func boolText(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func refText(ref int) string {
	if ref == 0 {
		return ""
	}
	return fmt.Sprint(ref)
}

func countedText(has bool, paise int64) string {
	if !has {
		return "NOT COUNTED"
	}
	return fmt.Sprint(paise)
}

func varianceText(has bool, paise int64) string {
	if !has {
		return "UNKNOWN - nothing was counted"
	}
	return fmt.Sprint(paise)
}

func cashCountBasis(close DayClose) string {
	if !close.HasCashCount {
		return "no physical cash count was recorded for this day"
	}
	return fmt.Sprintf("entry %d", close.CountedCashSeq)
}

func floatCountBasis(close DayClose) string {
	if !close.HasFloatCount {
		return "no float balance was recorded for this day"
	}
	return fmt.Sprintf("entry %d", close.CountedFloatSeq)
}
