package till

import (
	"fmt"
	"sort"
	"time"
)

// The four things a counted balance can be. "Uncounted" is deliberately not a
// kind of "balanced": a day nobody counted is a day nobody knows about, and
// this tool says so in that word rather than showing a comfortable zero.
const (
	Uncounted = "uncounted"
	Tallied   = "tallied"
	Short     = "short"
	Over      = "over"
)

// Runway is the float warning. Every figure in it names where it came from,
// and where this tool has nothing to go on it says so instead of guessing.
type Runway struct {
	FloatPaise    int64 `json:"floatPaise"`
	FloorPaise    int64 `json:"floorPaise"`
	FloorSet      bool  `json:"floorSet"`
	HeadroomPaise int64 `json:"headroomPaise"`

	// HasSample is false when no AePS withdrawal has been recorded yet, in
	// which case there is no average to divide by and this tool will not
	// invent one.
	HasSample           bool  `json:"hasSample"`
	SampleCount         int   `json:"sampleCount"`
	AverageCashOutPaise int64 `json:"averageCashOutPaise"`
	MoreCashOuts        int64 `json:"moreCashOuts"`

	Warn  bool   `json:"warn"`
	Basis string `json:"basis"`
}

// FloatRunway answers the question that empties a counter at two in the
// afternoon: how much more cash can I pay out before the e-value runs out?
//
// The average cash-out is the mean of every AePS withdrawal in the log that was
// not reversed, rounded half up at the paise. It is this tool's own arithmetic
// over the agent's own history, not a figure from anywhere else.
func (l *Ledger) FloatRunway() Runway {
	state := l.Replay()
	out := Runway{
		FloatPaise: state.FloatPaise,
		FloorPaise: l.Settings.FloatFloorPaise,
		FloorSet:   l.Settings.FloatFloorPaise > 0,
	}
	out.HeadroomPaise = out.FloatPaise - out.FloorPaise

	var total int64
	for _, entry := range l.Entries {
		if entry.Kind != AePSWithdrawal || state.Status[entry.Seq] == Reversed {
			continue
		}
		total += entry.AmountPaise
		out.SampleCount++
	}
	if out.SampleCount > 0 {
		out.HasSample = true
		n := int64(out.SampleCount)
		out.AverageCashOutPaise = (total + n/2) / n
		if out.HeadroomPaise > 0 && out.AverageCashOutPaise > 0 {
			out.MoreCashOuts = out.HeadroomPaise / out.AverageCashOutPaise
		}
	}

	out.Warn = out.FloatPaise <= out.FloorPaise ||
		(out.HasSample && out.FloatPaise < out.AverageCashOutPaise)

	switch {
	case !out.HasSample && !out.FloorSet:
		out.Basis = fmt.Sprintf("The float stands at Rs %s. You have not set a float floor and no AePS withdrawal has been recorded yet, so this tool has neither a reserve to warn you against nor an average withdrawal to divide by. It will not guess either one: set a floor under Data and settings.", FormatRupees(out.FloatPaise))
	case !out.HasSample:
		out.Basis = fmt.Sprintf("The float stands at Rs %s against the floor of Rs %s you set, leaving Rs %s. No AePS withdrawal has been recorded yet, so there is no average withdrawal to say how many more that covers.",
			FormatRupees(out.FloatPaise), FormatRupees(out.FloorPaise), FormatRupees(out.HeadroomPaise))
	case !out.FloorSet:
		out.Basis = fmt.Sprintf("The float stands at Rs %s. Your %d recorded AePS withdrawals average Rs %s (total divided by count, rounded half up), so the float covers about %d more of that size. You have not set a float floor, so nothing here warns you before it is empty.",
			FormatRupees(out.FloatPaise), out.SampleCount, FormatRupees(out.AverageCashOutPaise), out.MoreCashOuts)
	default:
		out.Basis = fmt.Sprintf("The float stands at Rs %s against the floor of Rs %s you set, leaving Rs %s. Your %d recorded AePS withdrawals average Rs %s (total divided by count, rounded half up), so the headroom covers about %d more of that size.",
			FormatRupees(out.FloatPaise), FormatRupees(out.FloorPaise), FormatRupees(out.HeadroomPaise),
			out.SampleCount, FormatRupees(out.AverageCashOutPaise), out.MoreCashOuts)
	}
	return out
}

// EarningsLine is one service's commission over a window.
type EarningsLine struct {
	Service Kind   `json:"service"`
	Label   string `json:"label"`
	Count   int    `json:"count"`
	// Earned* count only transactions the agent has confirmed and that were
	// not reversed.
	EarnedCount int   `json:"earnedCount"`
	GrossPaise  int64 `json:"grossPaise"`
	GSTPaise    int64 `json:"gstPaise"`
	NetPaise    int64 `json:"netPaise"`
	// Pending* are commission figures on transactions not yet confirmed.
	// They are not earnings and are never added into them.
	PendingCount int   `json:"pendingCount"`
	PendingNet   int64 `json:"pendingNetPaise"`
	// Reversed transactions earn nothing.
	ReversedCount int `json:"reversedCount"`
	// NotComputed counts transactions recorded before a rate was set.
	NotComputed int `json:"notComputed"`
	// FeeCollectedPaise is cash the agent took from customers on these
	// transactions. It is not commission.
	FeeCollectedPaise int64 `json:"feeCollectedPaise"`
}

// Earnings is the commission picture over a window of business days.
type Earnings struct {
	From  string         `json:"from"`
	To    string         `json:"to"`
	Lines []EarningsLine `json:"lines"`

	GrossPaise int64 `json:"grossPaise"`
	GSTPaise   int64 `json:"gstPaise"`
	NetPaise   int64 `json:"netPaise"`

	PendingNetPaise   int64 `json:"pendingNetPaise"`
	PendingCount      int   `json:"pendingCount"`
	ReversedCount     int   `json:"reversedCount"`
	NotComputed       int   `json:"notComputed"`
	FeeCollectedPaise int64 `json:"feeCollectedPaise"`

	// IndicativeNetPaise recomputes every service transaction in the window at
	// TODAY's rate card. It is not what was recorded and it is never
	// presented as earnings — it exists so an operator who set their rates
	// late can see what the same day would have paid.
	IndicativeNetPaise int64  `json:"indicativeNetPaise"`
	IndicativeBasis    string `json:"indicativeBasis"`

	Draft    bool     `json:"draft"`
	Blockers []string `json:"blockers"`
	Basis    string   `json:"basis"`
}

// EarningsBetween adds up the commission snapshots for business days from..to
// inclusive. Both are YYYY-MM-DD; an empty bound means unbounded.
//
// It adds up SNAPSHOTS. It does not recompute anything at the current rate, so
// a rate change today cannot move a figure from last month.
func (l *Ledger) EarningsBetween(from, to string) Earnings {
	state := l.Replay()
	out := Earnings{From: from, To: to, Lines: []EarningsLine{}, Blockers: []string{}}

	byService := map[Kind]*EarningsLine{}
	for _, info := range Services() {
		byService[info.Kind] = &EarningsLine{Service: info.Kind, Label: info.Label}
	}

	used := map[Kind]bool{}
	var indicativeCount int
	for _, entry := range l.Entries {
		if !entry.Kind.IsService() || !inWindow(entry.Day, from, to) {
			continue
		}
		used[entry.Kind] = true
		line := byService[entry.Kind]
		line.Count++
		line.FeeCollectedPaise += entry.FeePaise
		out.FeeCollectedPaise += entry.FeePaise

		if recomputed := l.Rates.Compute(entry.Kind, entry.AmountPaise); recomputed.Earned() {
			out.IndicativeNetPaise += recomputed.NetPaise
			indicativeCount++
		}

		if !entry.Commission.Earned() {
			line.NotComputed++
			out.NotComputed++
			continue
		}
		switch state.Status[entry.Seq] {
		case Reversed:
			line.ReversedCount++
			out.ReversedCount++
		case ConfirmedByAgent:
			line.EarnedCount++
			line.GrossPaise += entry.Commission.GrossPaise
			line.GSTPaise += entry.Commission.GSTPaise
			line.NetPaise += entry.Commission.NetPaise
			out.GrossPaise += entry.Commission.GrossPaise
			out.GSTPaise += entry.Commission.GSTPaise
			out.NetPaise += entry.Commission.NetPaise
			if entry.Commission.Draft {
				out.Draft = true
			}
		default:
			line.PendingCount++
			line.PendingNet += entry.Commission.NetPaise
			out.PendingCount++
			out.PendingNetPaise += entry.Commission.NetPaise
		}
	}

	for _, info := range Services() {
		out.Lines = append(out.Lines, *byService[info.Kind])
	}

	if out.NotComputed > 0 {
		out.Draft = true
		out.Blockers = append(out.Blockers, fmt.Sprintf("%d transaction(s) in this window were recorded before a commission rate was set for their service, so no commission was computed for them. This tool does not back-fill a snapshot.", out.NotComputed))
	}
	if gaps := l.Rates.Unconfirmed(used); len(gaps) > 0 {
		out.Blockers = append(out.Blockers, gaps...)
		out.Draft = true
	}

	out.Basis = fmt.Sprintf("Rs %s is the commission snapshot taken at the moment each of %d confirmed transaction(s) was recorded, added up. Rs %s sits against %d transaction(s) you have not yet confirmed and is NOT counted as earned. %d reversed transaction(s) earn nothing. Changing a rate today does not move any of these figures.",
		FormatRupees(out.NetPaise), countEarned(out.Lines), FormatRupees(out.PendingNetPaise), out.PendingCount, out.ReversedCount)
	out.IndicativeBasis = fmt.Sprintf("Rs %s is what the same %d transaction(s) would pay at the rate card as it stands today. It is a comparison, not earnings, and nothing in this tool records it.",
		FormatRupees(out.IndicativeNetPaise), indicativeCount)
	return out
}

func countEarned(lines []EarningsLine) int {
	total := 0
	for _, line := range lines {
		total += line.EarnedCount
	}
	return total
}

// inWindow compares YYYY-MM-DD strings, which sort the same way the dates do.
func inWindow(day, from, to string) bool {
	if from != "" && day < from {
		return false
	}
	if to != "" && day > to {
		return false
	}
	return true
}

// DayClose is the end-of-day tally: what the log says should be in the drawer
// and in the wallet, what was actually counted, and the gap.
type DayClose struct {
	Day string `json:"day"`

	OpeningCashPaise int64 `json:"openingCashPaise"`
	DayCashPaise     int64 `json:"dayCashPaise"`
	ClosingCashPaise int64 `json:"closingCashPaise"`

	OpeningFloatPaise int64 `json:"openingFloatPaise"`
	DayFloatPaise     int64 `json:"dayFloatPaise"`
	ClosingFloatPaise int64 `json:"closingFloatPaise"`

	HasCashCount      bool   `json:"hasCashCount"`
	CountedCashPaise  int64  `json:"countedCashPaise"`
	CountedCashSeq    int    `json:"countedCashSeq"`
	CashVariancePaise int64  `json:"cashVariancePaise"`
	CashStatus        string `json:"cashStatus"`

	HasFloatCount      bool   `json:"hasFloatCount"`
	CountedFloatPaise  int64  `json:"countedFloatPaise"`
	CountedFloatSeq    int    `json:"countedFloatSeq"`
	FloatVariancePaise int64  `json:"floatVariancePaise"`
	FloatStatus        string `json:"floatStatus"`

	Movements    int `json:"movements"`
	PendingCount int `json:"pendingCount"`
	// PendingFloatPaise is the float riding on this day's unconfirmed
	// transactions.
	PendingFloatPaise    int64 `json:"pendingFloatPaise"`
	ReversedCount        int   `json:"reversedCount"`
	ReversalCashGapPaise int64 `json:"reversalCashGapPaise"`

	Recon    []ReconError `json:"recon"`
	Earnings Earnings     `json:"earnings"`

	// CleanTally is true only when BOTH balances were counted, BOTH match,
	// nothing is unconfirmed, the log holds no reconciliation error, and every
	// rate behind the day's commission has been confirmed. It is false
	// whenever any one of those is missing — most importantly when no cash
	// count was recorded at all.
	CleanTally bool `json:"cleanTally"`
	// Draft is the inverse, and it is what stamps the printed close.
	Draft bool `json:"draft"`
	// Blockers names every reason the day is not a clean tally, in words.
	Blockers []string `json:"blockers"`

	CashBasis  string `json:"cashBasis"`
	FloatBasis string `json:"floatBasis"`
	Verdict    string `json:"verdict"`
}

// CloseDay builds the tally for one business day.
//
// The derived closing balance for a day is every entry bearing that day or an
// earlier one, added up — the drawer is a running physical total and the
// operator's own statement of the business day is what puts an entry in a day.
func (l *Ledger) CloseDay(day string, now time.Time) (DayClose, error) {
	parsed, err := parseDay(day, now)
	if err != nil {
		return DayClose{}, err
	}
	state := l.Replay()
	out := DayClose{Day: parsed, Recon: []ReconError{}, Blockers: []string{}}

	for _, entry := range l.Entries {
		legsOf := state.applied[entry.Seq]
		switch {
		case entry.Day < parsed:
			out.OpeningCashPaise += legsOf[0]
			out.OpeningFloatPaise += legsOf[1]
		case entry.Day == parsed:
			out.DayCashPaise += legsOf[0]
			out.DayFloatPaise += legsOf[1]
			if entry.Kind.IsMovement() {
				out.Movements++
				switch state.Status[entry.Seq] {
				case Pending:
					out.PendingCount++
					out.PendingFloatPaise += legsOf[1]
				case Reversed:
					out.ReversedCount++
				}
			}
			if entry.Kind == Reverse {
				if target, ok := state.movements[entry.Ref]; ok {
					out.ReversalCashGapPaise += abs(target.cash) - entry.CashReturnedPaise
				}
			}
			switch entry.Kind {
			case CashCount:
				// A later count supersedes an earlier one. The earlier entry
				// stays in the log and stays visible.
				out.HasCashCount = true
				out.CountedCashPaise = entry.AmountPaise
				out.CountedCashSeq = entry.Seq
			case FloatCount:
				out.HasFloatCount = true
				out.CountedFloatPaise = entry.AmountPaise
				out.CountedFloatSeq = entry.Seq
			}
			for _, problem := range state.Recon {
				if problem.Seq == entry.Seq {
					out.Recon = append(out.Recon, problem)
				}
			}
		}
	}

	out.ClosingCashPaise = out.OpeningCashPaise + out.DayCashPaise
	out.ClosingFloatPaise = out.OpeningFloatPaise + out.DayFloatPaise

	out.CashStatus = Uncounted
	if out.HasCashCount {
		out.CashVariancePaise = out.CountedCashPaise - out.ClosingCashPaise
		out.CashStatus = varianceStatus(out.CashVariancePaise)
	}
	out.FloatStatus = Uncounted
	if out.HasFloatCount {
		out.FloatVariancePaise = out.CountedFloatPaise - out.ClosingFloatPaise
		out.FloatStatus = varianceStatus(out.FloatVariancePaise)
	}

	out.Earnings = l.EarningsBetween(parsed, parsed)

	// The blockers. Every one of these stops the day being reported as a
	// clean tally; none of them is softened into a note.
	if !out.HasCashCount {
		out.Blockers = append(out.Blockers, fmt.Sprintf("no physical cash count has been recorded for %s. A day nobody counted is UNCOUNTED, not balanced: this tool will not report a clean tally on it. Count the notes in the drawer and record the total.", parsed))
	} else if out.CashVariancePaise != 0 {
		out.Blockers = append(out.Blockers, fmt.Sprintf("the drawer is %s by Rs %s: you counted Rs %s and this log says Rs %s.",
			out.CashStatus, FormatRupees(abs(out.CashVariancePaise)), FormatRupees(out.CountedCashPaise), FormatRupees(out.ClosingCashPaise)))
	}
	if !out.HasFloatCount {
		out.Blockers = append(out.Blockers, fmt.Sprintf("no e-value float balance has been recorded for %s. Read the figure off your BC portal and record it; until then the wallet side of this day is unverified, not agreed.", parsed))
	} else if out.FloatVariancePaise != 0 {
		out.Blockers = append(out.Blockers, fmt.Sprintf("the e-value float is %s by Rs %s: the portal showed Rs %s and this log says Rs %s.",
			out.FloatStatus, FormatRupees(abs(out.FloatVariancePaise)), FormatRupees(out.CountedFloatPaise), FormatRupees(out.ClosingFloatPaise)))
	}
	if out.PendingCount > 0 {
		out.Blockers = append(out.Blockers, fmt.Sprintf("%d transaction(s) on this day are still unconfirmed, carrying Rs %s of float. This tool cannot ask the switch: check them on your BC portal and confirm each one.",
			out.PendingCount, FormatRupees(out.PendingFloatPaise)))
	}
	for _, problem := range out.Recon {
		out.Blockers = append(out.Blockers, problem.Message)
	}
	// The earnings for the day already name every unchecked figure behind the
	// day's commission, limited to the services the day actually used.
	out.Blockers = append(out.Blockers, out.Earnings.Blockers...)

	out.CleanTally = len(out.Blockers) == 0
	out.Draft = !out.CleanTally

	out.CashBasis = fmt.Sprintf("Rs %s opening (every entry dated before %s) plus Rs %s moved on the day gives Rs %s. %d movement(s) are dated %s.",
		FormatRupees(out.OpeningCashPaise), parsed, FormatRupees(out.DayCashPaise), FormatRupees(out.ClosingCashPaise), out.Movements, parsed)
	out.FloatBasis = fmt.Sprintf("Rs %s opening float plus Rs %s moved on the day gives Rs %s, reversals undone by their own entries.",
		FormatRupees(out.OpeningFloatPaise), FormatRupees(out.DayFloatPaise), FormatRupees(out.ClosingFloatPaise))

	switch {
	case out.CleanTally:
		out.Verdict = fmt.Sprintf("%s tallies: the drawer was counted at Rs %s and the portal at Rs %s, and both agree with this log.",
			parsed, FormatRupees(out.CountedCashPaise), FormatRupees(out.CountedFloatPaise))
	case !out.HasCashCount:
		out.Verdict = fmt.Sprintf("%s is UNCOUNTED. Nothing here is a tally.", parsed)
	default:
		out.Verdict = fmt.Sprintf("%s does not tally. %d thing(s) are in the way.", parsed, len(out.Blockers))
	}
	return out, nil
}

func varianceStatus(variance int64) string {
	switch {
	case variance == 0:
		return Tallied
	case variance < 0:
		return Short
	default:
		return Over
	}
}

// Days lists every business day the log touches, most recent first, so the
// interface can offer them without inventing a calendar.
func (l *Ledger) Days() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, entry := range l.Entries {
		if !seen[entry.Day] {
			seen[entry.Day] = true
			out = append(out, entry.Day)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}
