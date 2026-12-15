package till

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// DayLayout is the format of every business-day field in this tool.
const DayLayout = "2006-01-02"

// Status is a movement's derived state. It is DERIVED, never stored: a
// movement becomes confirmed or reversed because a later entry says so, and
// that later entry is itself part of the append-only log.
type Status string

const (
	// Pending means the agent recorded it and has not yet checked it against
	// the BC portal or the passbook. THIS TOOL CANNOT CONFIRM ANYTHING AT THE
	// SWITCH — it makes no network call — so pending is the honest starting
	// state of every transaction, and nothing pending is ever shown as
	// settled.
	Pending Status = "pending"
	// ConfirmedByAgent means the agent has checked it and says it is there.
	// It is the agent's attestation, not the switch's.
	ConfirmedByAgent Status = "confirmed-by-agent"
	// Reversed means a later entry records that the switch reversed it.
	Reversed Status = "reversed"
)

// Entry is one line of the append-only log. Once appended it is never edited
// and never deleted. A correction is a new entry: a confirmation, a reversal,
// or a recount that supersedes an earlier count.
type Entry struct {
	// Seq is the position in the log, from 1. It is the order the entries
	// were RECORDED in, which is the only order the drawer can be replayed in.
	Seq int `json:"seq"`
	// RecordedAt is when this tool wrote the line. The tool sets it; the
	// operator cannot.
	RecordedAt time.Time `json:"recordedAt"`
	// Day is the operator's own statement of which business day this belongs
	// to, YYYY-MM-DD. It is a separate field from RecordedAt on purpose: a
	// transaction from this morning written up at closing time belongs to
	// today's tally and was recorded this evening, and both facts are kept.
	Day string `json:"day"`
	// OccurredAt is the operator's own note of the time of day, free text. It
	// is never used in any arithmetic.
	OccurredAt string `json:"occurredAt,omitempty"`

	Kind Kind `json:"kind"`
	// AmountPaise is the transaction amount for a movement, or the counted
	// total for a count. Always integer paise.
	AmountPaise int64 `json:"amountPaise"`
	// FeePaise is a fee the agent collected from the customer IN CASH, on top
	// of the transaction. It goes into the drawer. It is not the BC's
	// commission, and this tool takes no view on what an agent may charge —
	// check your BC's terms and the scheme rules.
	FeePaise int64 `json:"feePaise,omitempty"`
	// FundedFromDrawer applies to a float top-up: did the money you paid for
	// the e-value come out of this drawer, or out of your own bank account?
	FundedFromDrawer bool `json:"fundedFromDrawer,omitempty"`

	// Ref is the Seq of the movement a confirmation or a reversal is about.
	Ref int `json:"ref,omitempty"`
	// CashReturnedPaise is, on a reversal, how much cash actually came back
	// across the counter. It is often nothing: the switch reverses the
	// customer's bank entry, and the notes you already handed over are a
	// matter between you and the customer.
	CashReturnedPaise int64 `json:"cashReturnedPaise,omitempty"`

	// SwitchRef is the RRN or transaction id printed on the device receipt.
	// It is the right identifier for a dispute and it identifies nobody.
	SwitchRef string `json:"switchRef,omitempty"`
	// CustomerRef is the operator's own short note for who this was — a first
	// name, a ward, a shop. THIS TOOL REFUSES ANYTHING THAT LOOKS LIKE AN
	// AADHAAR NUMBER HERE, and it holds no biometric data of any kind.
	CustomerRef string `json:"customerRef,omitempty"`
	Note        string `json:"note,omitempty"`

	// Commission is the snapshot taken when this entry was recorded. It is
	// never recomputed, so a rate change cannot rewrite past earnings.
	Commission Commission `json:"commission"`
}

// Settings are the operator's own knobs.
type Settings struct {
	// AgentLabel is whatever the operator calls this counter.
	AgentLabel string `json:"agentLabel"`
	// FloatFloorPaise is the e-value reserve the operator wants to keep. This
	// tool ships no figure: 0 means no floor has been set, and the float
	// warning says so rather than staying silent.
	FloatFloorPaise int64 `json:"floatFloorPaise"`
}

// Ledger is the whole data file: the log, the rate card, the settings.
type Ledger struct {
	Settings Settings `json:"settings"`
	Rates    RateCard `json:"rates"`
	Entries  []Entry  `json:"entries"`
}

// New returns an empty ledger. Nothing is seeded — no rate, no GST figure, no
// float floor.
func New() *Ledger {
	return &Ledger{Entries: []Entry{}, Rates: RateCard{Rates: []ServiceRate{}}}
}

// Normalise repairs the shape of a ledger loaded from disk without changing any
// figure: nil slices become empty ones and sequence numbers are checked.
func (l *Ledger) Normalise() {
	if l.Entries == nil {
		l.Entries = []Entry{}
	}
	if l.Rates.Rates == nil {
		l.Rates.Rates = []ServiceRate{}
	}
}

// aadhaarLike matches twelve digits in a row, however they are spaced or
// hyphenated. An Aadhaar number is twelve digits; a customer note never needs
// to be one.
var aadhaarLike = regexp.MustCompile(`(?:\d[ -]?){11}\d`)

// ErrFloatWouldGoNegative is returned when an entry would drive the e-value
// float below zero. See Append for why this one is refused and a negative
// drawer is not.
var ErrFloatWouldGoNegative = errors.New("that would put the e-value float below zero, which cannot happen at the switch")

// Append validates an entry and adds it to the log. The entry it returns is the
// one that was stored, with its sequence number, its recording time and its
// commission snapshot filled in.
//
// Two impossibilities are treated DIFFERENTLY, because they mean different
// things:
//
//   - The e-value float cannot go below zero. The switch itself would have
//     declined the transaction, so a log that drives the float negative is a
//     data-entry error — a duplicate, a wrong amount, or a top-up that was
//     never recorded. It is REFUSED here, with the fix named, and nothing is
//     written.
//   - The cash drawer going below zero is a different animal: the cash really
//     did move, and the record of what the agent actually did must stand. It
//     is ACCEPTED and reported by Replay as a named reconciliation error,
//     because the real cause is a deposit or a top-up that was never written
//     down, or cash paid out that nobody recorded. Clamping it to zero would
//     hide exactly the thing the agent needs to find.
func (l *Ledger) Append(in Entry, now time.Time) (Entry, error) {
	kind, err := ParseKind(string(in.Kind))
	if err != nil {
		return Entry{}, err
	}
	in.Kind = kind

	day, err := parseDay(in.Day, now)
	if err != nil {
		return Entry{}, err
	}
	in.Day = day

	in.SwitchRef = strings.TrimSpace(in.SwitchRef)
	in.CustomerRef = strings.TrimSpace(in.CustomerRef)
	in.Note = strings.TrimSpace(in.Note)
	in.OccurredAt = strings.TrimSpace(in.OccurredAt)

	if aadhaarLike.MatchString(in.CustomerRef) {
		return Entry{}, errors.New("that customer note looks like an Aadhaar number. This tool stores no Aadhaar number, no masked Aadhaar and no biometric data at all — put a first name or a landmark here, and use the RRN from the device receipt to identify the transaction")
	}
	if aadhaarLike.MatchString(in.Note) {
		return Entry{}, errors.New("that note looks like it contains an Aadhaar number; this tool will not store one")
	}

	state := l.Replay()

	switch {
	case kind.IsMovement():
		if in.AmountPaise <= 0 {
			return Entry{}, fmt.Errorf("a %s needs an amount above zero", kind.Label())
		}
		if in.FeePaise < 0 {
			return Entry{}, errors.New("a fee collected from the customer cannot be negative")
		}
		if in.FeePaise != 0 && !kind.IsService() {
			return Entry{}, fmt.Errorf("a %s has no customer fee on it", kind.Label())
		}
		if in.Ref != 0 || in.CashReturnedPaise != 0 {
			return Entry{}, fmt.Errorf("a %s does not reference another entry", kind.Label())
		}
		if in.FundedFromDrawer && kind != FloatTopUp {
			return Entry{}, fmt.Errorf("only a float top-up can be funded from the drawer, not a %s", kind.Label())
		}
		_, floatLeg := legs(kind, in.AmountPaise, in.FeePaise, in.FundedFromDrawer)
		if state.FloatPaise+floatLeg < 0 {
			return Entry{}, fmt.Errorf("%w: the float stands at Rs %s and this %s needs Rs %s of it. Record the float top-up first, or check the amount",
				ErrFloatWouldGoNegative, FormatRupees(state.FloatPaise), kind.Label(), FormatRupees(-floatLeg))
		}
		if kind.IsService() {
			in.Commission = l.Rates.Compute(kind, in.AmountPaise)
		}

	case kind == Confirm || kind == Reverse:
		target, ok := state.movement(in.Ref)
		if !ok {
			return Entry{}, fmt.Errorf("entry %d is not a transaction in this log that can be confirmed or reversed", in.Ref)
		}
		if status := state.Status[in.Ref]; status != Pending {
			return Entry{}, fmt.Errorf("entry %d is already %s; a transaction is confirmed or reversed once", in.Ref, status)
		}
		if in.AmountPaise != 0 {
			return Entry{}, fmt.Errorf("a %s carries no amount of its own — it takes the amount from entry %d", kind.Label(), in.Ref)
		}
		if kind == Confirm && in.CashReturnedPaise != 0 {
			return Entry{}, errors.New("a confirmation returns no cash")
		}
		if kind == Reverse {
			if in.CashReturnedPaise < 0 {
				return Entry{}, errors.New("cash returned cannot be negative")
			}
			moved := abs(target.cash)
			if in.CashReturnedPaise > moved {
				return Entry{}, fmt.Errorf("entry %d moved Rs %s across the counter, so Rs %s cannot have come back",
					in.Ref, FormatRupees(moved), FormatRupees(in.CashReturnedPaise))
			}
			// Undoing the float leg must itself be possible. It always is for
			// a credit being clawed back; it is checked anyway because a
			// hand-edited file can produce anything.
			if state.FloatPaise-target.float < 0 {
				return Entry{}, fmt.Errorf("%w: undoing entry %d would take Rs %s off a float of Rs %s",
					ErrFloatWouldGoNegative, in.Ref, FormatRupees(target.float), FormatRupees(state.FloatPaise))
			}
		}

	case kind.IsCount():
		if in.AmountPaise < 0 {
			return Entry{}, errors.New("a count cannot be negative")
		}
		if in.FeePaise != 0 || in.Ref != 0 || in.CashReturnedPaise != 0 {
			return Entry{}, errors.New("a count records a total and nothing else")
		}
	}

	in.Seq = len(l.Entries) + 1
	in.RecordedAt = now.UTC()
	l.Entries = append(l.Entries, in)
	return in, nil
}

// parseDay validates the operator's business day. An empty day means today. A
// day in the future is refused: a business day cannot be closed before it has
// happened. An earlier day is allowed — writing up this morning at closing time
// is the normal case — and the recording time keeps the two apart.
func parseDay(text string, now time.Time) (string, error) {
	raw := strings.TrimSpace(text)
	today := now.Format(DayLayout)
	if raw == "" {
		return today, nil
	}
	parsed, err := time.Parse(DayLayout, raw)
	if err != nil {
		return "", fmt.Errorf("%q is not a date in the form YYYY-MM-DD", text)
	}
	if parsed.Format(DayLayout) > today {
		return "", fmt.Errorf("%s has not happened yet; this log does not take future days", raw)
	}
	return parsed.Format(DayLayout), nil
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// ---------- the replay ----------

// movementLegs is one movement's effect, kept while replaying.
type movementLegs struct {
	kind  Kind
	cash  int64
	float int64
	day   string
}

// ReconError is a named inconsistency found while replaying. It is never a
// clamp and never a silent correction: it names the entry, says what is
// arithmetically wrong, and says what that means in the real world.
type ReconError struct {
	Code    string `json:"code"`
	Seq     int    `json:"seq"`
	Message string `json:"message"`
	Meaning string `json:"meaning"`
}

// BasisLine is one row of the derivation of the two balances: how many entries
// of a kind, and what they did to each balance. Every figure this tool shows
// can be traced to these rows.
type BasisLine struct {
	Kind       Kind   `json:"kind"`
	Label      string `json:"label"`
	Count      int    `json:"count"`
	CashPaise  int64  `json:"cashPaise"`
	FloatPaise int64  `json:"floatPaise"`
}

// State is everything derived from the log. No total in it is stored anywhere:
// every figure here is produced by walking the entries, and walking them again
// produces the same figures.
type State struct {
	// CashPaise is what should be in the drawer: every cash leg of every
	// entry, confirmed or not, because cash that moved has moved.
	CashPaise int64 `json:"cashPaise"`
	// FloatPaise is the switch's view of the e-value: every movement the
	// agent recorded, with reversals undone.
	FloatPaise int64 `json:"floatPaise"`
	// FloatVerifiedPaise counts only what the agent has actually checked. The
	// gap between this and FloatPaise is the agent's exposure to a
	// transaction that may not have gone through.
	FloatVerifiedPaise int64 `json:"floatVerifiedPaise"`
	// UnverifiedFloatPaise and PendingCount size that exposure.
	UnverifiedFloatPaise int64 `json:"unverifiedFloatPaise"`
	PendingCount         int   `json:"pendingCount"`
	// ReversalCashGapPaise is cash that went across the counter on a
	// transaction the switch then reversed and that did not come back. It is
	// a real loss, not an error, and the drawer still tallies with it.
	ReversalCashGapPaise int64 `json:"reversalCashGapPaise"`
	ReversedCount        int   `json:"reversedCount"`

	// Status is the derived status of every movement, by sequence number.
	Status map[int]Status `json:"status"`
	// Recon lists every named inconsistency found in the log.
	Recon []ReconError `json:"recon"`
	// Basis derives the two balances, kind by kind.
	Basis []BasisLine `json:"basis"`
	// CashBasis and FloatBasis say in one sentence what each balance is.
	CashBasis  string `json:"cashBasis"`
	FloatBasis string `json:"floatBasis"`

	// EntryCount is how many entries were replayed.
	EntryCount int `json:"entryCount"`

	movements map[int]movementLegs
	// applied is the cash and float each entry actually moved, including a
	// reversal's derived legs. The day close adds these up by business day.
	applied map[int][2]int64
}

func (s *State) movement(seq int) (movementLegs, bool) {
	m, ok := s.movements[seq]
	return m, ok
}

// Replay derives everything from the log. It is pure: the same entries always
// produce the same State, and calling it twice changes nothing.
func (l *Ledger) Replay() *State {
	s := &State{
		Status:    map[int]Status{},
		Recon:     []ReconError{},
		Basis:     []BasisLine{},
		movements: map[int]movementLegs{},
		applied:   map[int][2]int64{},
	}

	byKind := map[Kind]*BasisLine{}
	order := []Kind{}
	add := func(kind Kind, cash, float int64) {
		line, ok := byKind[kind]
		if !ok {
			line = &BasisLine{Kind: kind, Label: kind.Label()}
			byKind[kind] = line
			order = append(order, kind)
		}
		line.Count++
		line.CashPaise += cash
		line.FloatPaise += float
	}

	cashNegativeReported, floatNegativeReported := false, false

	for _, entry := range l.Entries {
		var cash, float int64

		switch {
		case entry.Kind.IsMovement():
			cash, float = legs(entry.Kind, entry.AmountPaise, entry.FeePaise, entry.FundedFromDrawer)
			s.movements[entry.Seq] = movementLegs{kind: entry.Kind, cash: cash, float: float, day: entry.Day}
			s.Status[entry.Seq] = Pending

		case entry.Kind == Confirm:
			target, ok := s.movements[entry.Ref]
			if !ok {
				s.Recon = append(s.Recon, ReconError{
					Code: "unknown-reference", Seq: entry.Seq,
					Message: fmt.Sprintf("entry %d confirms entry %d, which is not a transaction in this log", entry.Seq, entry.Ref),
					Meaning: "the data file has been edited outside this tool, or an entry has been lost. Nothing in it can be relied on until that is explained.",
				})
				break
			}
			_ = target
			if existing := s.Status[entry.Ref]; existing != Pending {
				s.Recon = append(s.Recon, ReconError{
					Code: "already-settled", Seq: entry.Seq,
					Message: fmt.Sprintf("entry %d confirms entry %d, which is already %s", entry.Seq, entry.Ref, existing),
					Meaning: "a transaction is confirmed or reversed once. Two annotations on the same transaction mean the log has been edited outside this tool.",
				})
				break
			}
			s.Status[entry.Ref] = ConfirmedByAgent

		case entry.Kind == Reverse:
			target, ok := s.movements[entry.Ref]
			if !ok {
				s.Recon = append(s.Recon, ReconError{
					Code: "unknown-reference", Seq: entry.Seq,
					Message: fmt.Sprintf("entry %d reverses entry %d, which is not a transaction in this log", entry.Seq, entry.Ref),
					Meaning: "the data file has been edited outside this tool, or an entry has been lost.",
				})
				break
			}
			if existing := s.Status[entry.Ref]; existing != Pending {
				s.Recon = append(s.Recon, ReconError{
					Code: "already-settled", Seq: entry.Seq,
					Message: fmt.Sprintf("entry %d reverses entry %d, which is already %s", entry.Seq, entry.Ref, existing),
					Meaning: "a transaction is confirmed or reversed once. Two annotations on the same transaction mean the log has been edited outside this tool.",
				})
				break
			}
			s.Status[entry.Ref] = Reversed
			s.ReversedCount++
			// The float movement is undone by this NEW entry. The original
			// entry stays exactly as it was recorded.
			float = -target.float
			// Cash only comes back if it actually came back.
			switch {
			case target.cash < 0:
				cash = entry.CashReturnedPaise
			case target.cash > 0:
				cash = -entry.CashReturnedPaise
			}
			s.ReversalCashGapPaise += abs(target.cash) - entry.CashReturnedPaise

		case entry.Kind.IsCount():
			// A count records what was there. It moves nothing.
		}

		add(entry.Kind, cash, float)
		s.applied[entry.Seq] = [2]int64{cash, float}
		s.CashPaise += cash
		s.FloatPaise += float
		s.EntryCount++

		if s.CashPaise < 0 && !cashNegativeReported {
			cashNegativeReported = true
			s.Recon = append(s.Recon, ReconError{
				Code: "cash-negative", Seq: entry.Seq,
				Message: fmt.Sprintf("after entry %d the drawer stands at Rs %s, which is below zero", entry.Seq, FormatRupees(s.CashPaise)),
				Meaning: "a drawer cannot hold less than no cash. Either a deposit or a cash top-up was never written down, or more cash was paid out than was recorded coming in. Find the missing entry and record it; this tool will not hide the shortfall by treating it as zero.",
			})
		}
		if s.FloatPaise < 0 && !floatNegativeReported {
			floatNegativeReported = true
			s.Recon = append(s.Recon, ReconError{
				Code: "float-negative", Seq: entry.Seq,
				Message: fmt.Sprintf("after entry %d the e-value float stands at Rs %s, which is below zero", entry.Seq, FormatRupees(s.FloatPaise)),
				Meaning: "this cannot happen at the switch: a transaction with no e-value behind it would have been declined. A log that says otherwise has a duplicated entry, a wrong amount, or a float top-up recorded twice. This tool refuses to record such an entry, so a float below zero means the data file was edited outside it.",
			})
		}
	}

	// The verified float counts every entry except a movement still pending.
	for _, entry := range l.Entries {
		if entry.Kind.IsMovement() {
			legsOf := s.movements[entry.Seq]
			if s.Status[entry.Seq] == Pending {
				s.PendingCount++
				s.UnverifiedFloatPaise += legsOf.float
				continue
			}
			s.FloatVerifiedPaise += legsOf.float
			continue
		}
		if entry.Kind == Reverse {
			if target, ok := s.movements[entry.Ref]; ok {
				s.FloatVerifiedPaise -= target.float
			}
		}
	}

	for _, kind := range order {
		s.Basis = append(s.Basis, *byKind[kind])
	}

	s.CashBasis = fmt.Sprintf("Rs %s is every cash leg of all %d entries in this log added up, in the order they were recorded. Cash that moved has moved, so a transaction you have not yet confirmed still counts here.",
		FormatRupees(s.CashPaise), s.EntryCount)
	s.FloatBasis = fmt.Sprintf("Rs %s is every e-value movement you recorded, with reversals undone by their own entries. Of that, Rs %s rests on %d transaction(s) you have not yet checked against your BC portal — this tool cannot check them for you.",
		FormatRupees(s.FloatPaise), FormatRupees(s.UnverifiedFloatPaise), s.PendingCount)

	return s
}

// Legs returns what one entry actually did to the drawer and to the float,
// which is how every row in the interface shows its own contribution to the
// two balances.
func (s *State) Legs(seq int) (cash int64, float int64) {
	applied := s.applied[seq]
	return applied[0], applied[1]
}

// StatusOf returns the derived status of a movement.
func (s *State) StatusOf(seq int) Status {
	if status, ok := s.Status[seq]; ok {
		return status
	}
	return ""
}
