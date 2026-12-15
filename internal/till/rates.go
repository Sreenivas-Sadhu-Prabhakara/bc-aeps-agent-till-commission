package till

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// NOTHING IN THIS FILE IS SEEDED.
//
// A Business Correspondent's commission is set by the BC and the sponsor bank,
// per service, and it changes — by circular, by rate sheet, by renegotiation,
// and differently for every BC network. This tool therefore ships no rate, no
// slab, no cap and no GST figure of its own. Every figure here is typed in by
// the operator from their own BC's current rate sheet, carries the operator's
// own note of where it came from and from when, and must be explicitly
// confirmed before this tool will treat any earnings figure as anything other
// than a DRAFT.
//
// A rate that has not been confirmed does not stop a transaction being
// recorded — the money moved whether or not the paperwork is in order — but it
// does stop the day close reporting a clean tally, and it stamps every earnings
// figure DRAFT.

// Errors a commission calculation can return. Each is a named miss, never a
// quiet zero: a zero commission that is really "no rate is set" is the bug
// class that makes an agent think a service pays nothing.
var (
	// ErrNoRate means no rate at all has been entered for the service.
	ErrNoRate = errors.New("no commission rate has been set for this service")
	// ErrNoBandForAmount means slabs have been entered but the transaction
	// amount falls outside all of them.
	ErrNoBandForAmount = errors.New("the amount falls outside every slab entered for this service")
)

// Band is one amount slab of a commission rate sheet. Many BC rate sheets pay a
// flat figure per slab of withdrawal amount; some pay a percentage within the
// slab. Both are expressible here, and an operator whose sheet has no slabs
// simply enters none.
//
// ToPaise of 0 means the slab has no upper limit, and such a slab must be the
// last one.
type Band struct {
	FromPaise int64 `json:"fromPaise"`
	ToPaise   int64 `json:"toPaise"`
	FlatPaise int64 `json:"flatPaise"`
	Bps       int64 `json:"bps"`
}

func (b Band) span() string {
	if b.ToPaise == 0 {
		return fmt.Sprintf("Rs %s and above", FormatRupees(b.FromPaise))
	}
	return fmt.Sprintf("Rs %s to Rs %s", FormatRupees(b.FromPaise), FormatRupees(b.ToPaise))
}

func (b Band) pays() string {
	switch {
	case b.FlatPaise != 0 && b.Bps != 0:
		return fmt.Sprintf("Rs %s plus %s of the amount", FormatRupees(b.FlatPaise), FormatBps(b.Bps))
	case b.Bps != 0:
		return fmt.Sprintf("%s of the amount", FormatBps(b.Bps))
	default:
		return fmt.Sprintf("Rs %s flat", FormatRupees(b.FlatPaise))
	}
}

// ServiceRate is the operator's rate for one service.
type ServiceRate struct {
	Service Kind `json:"service"`
	// FlatPaise and Bps apply when no slabs are entered: commission is the
	// flat figure plus the percentage of the amount.
	FlatPaise int64 `json:"flatPaise"`
	Bps       int64 `json:"bps"`
	// MinPaise and MaxPaise clamp the result. 0 means no floor / no cap.
	MinPaise int64 `json:"minPaise"`
	MaxPaise int64 `json:"maxPaise"`
	// Bands, when present, replace FlatPaise and Bps.
	Bands []Band `json:"bands"`
	// Source is the operator's own note of where this came from — their BC's
	// rate sheet and its date. Required before the rate can be confirmed.
	Source string `json:"source"`
	// EffectiveFrom is the operator's own statement of when the rate started,
	// YYYY-MM-DD. It is a note, not a trigger: this tool never applies a rate
	// retrospectively, because every past entry carries its own snapshot.
	EffectiveFrom string `json:"effectiveFrom"`
	// Confirmed is the operator ticking "I have checked this against my BC's
	// current rate sheet". Until then every figure derived from it is DRAFT.
	Confirmed bool `json:"confirmed"`
}

// Validate checks a rate the operator entered. It does not check that the rate
// is right — no tool can — only that it is arithmetically usable and that a
// confirmed rate carries a source.
func (r ServiceRate) Validate() error {
	if !r.Service.IsService() {
		return fmt.Errorf("a commission rate belongs to one of the four customer services, not to %q", string(r.Service))
	}
	if r.FlatPaise < 0 || r.Bps < 0 || r.MinPaise < 0 || r.MaxPaise < 0 {
		return errors.New("a commission rate cannot be negative")
	}
	if r.MaxPaise != 0 && r.MinPaise > r.MaxPaise {
		return fmt.Errorf("the floor of Rs %s is above the cap of Rs %s", FormatRupees(r.MinPaise), FormatRupees(r.MaxPaise))
	}
	if r.Confirmed && strings.TrimSpace(r.Source) == "" {
		return errors.New("a confirmed rate needs a note saying which rate sheet it came from; this tool will not treat an unsourced figure as checked")
	}
	for i, band := range r.Bands {
		if band.FromPaise < 0 || band.FlatPaise < 0 || band.Bps < 0 {
			return fmt.Errorf("slab %d has a negative figure in it", i+1)
		}
		if band.ToPaise != 0 && band.ToPaise < band.FromPaise {
			return fmt.Errorf("slab %d ends at Rs %s, below where it starts", i+1, FormatRupees(band.ToPaise))
		}
		if band.ToPaise == 0 && i != len(r.Bands)-1 {
			return fmt.Errorf("slab %d has no upper limit, so it must be the last one", i+1)
		}
	}
	// Overlapping slabs would make the commission depend on the order they
	// were typed in, which is not a thing an operator can be expected to see.
	sorted := append([]Band(nil), r.Bands...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].FromPaise < sorted[j].FromPaise })
	for i := 1; i < len(sorted); i++ {
		previous := sorted[i-1]
		if previous.ToPaise == 0 || previous.ToPaise >= sorted[i].FromPaise {
			return fmt.Errorf("the slab %s overlaps the slab %s", previous.span(), sorted[i].span())
		}
	}
	return nil
}

// GST is how the operator wants commission netted for GST. Nothing is seeded:
// the rate, and whether the commission the BC credits is inclusive of GST or
// exclusive of it, are both the operator's to set from the rules that apply to
// them.
type GST struct {
	// Bps is the GST rate in basis points — 1800 would be 18 per cent. This
	// tool asserts no figure.
	Bps int64 `json:"bps"`
	// Mode is "inclusive" (the commission the BC credits already contains the
	// GST, and the agent's net is the remainder) or "exclusive" (GST is paid
	// on top of the commission figure).
	Mode string `json:"mode"`
	// Source is the operator's own note. Required before Confirmed.
	Source string `json:"source"`
	// Confirmed is the operator ticking "I have checked the current rules".
	Confirmed bool `json:"confirmed"`
}

// Configured reports whether the operator has set GST handling at all.
func (g GST) Configured() bool {
	return g.Mode == "inclusive" || g.Mode == "exclusive"
}

// Validate checks GST settings.
func (g GST) Validate() error {
	if g.Mode != "" && g.Mode != "inclusive" && g.Mode != "exclusive" {
		return fmt.Errorf("GST handling is %q, %q or not set — this tool does not guess", "inclusive", "exclusive")
	}
	if g.Bps < 0 {
		return errors.New("a GST rate cannot be negative")
	}
	if g.Confirmed && !g.Configured() {
		return errors.New("GST cannot be marked as checked before it is set")
	}
	if g.Confirmed && strings.TrimSpace(g.Source) == "" {
		return errors.New("a confirmed GST setting needs a note saying what it was checked against")
	}
	return nil
}

// RateCard is every rate the operator has entered, plus their GST handling.
type RateCard struct {
	Rates []ServiceRate `json:"rates"`
	GST   GST           `json:"gst"`
}

// Find returns the rate for a service.
func (c RateCard) Find(service Kind) (ServiceRate, bool) {
	for _, rate := range c.Rates {
		if rate.Service == service {
			return rate, true
		}
	}
	return ServiceRate{}, false
}

// Put adds or replaces a rate. A rate change never touches a past entry: every
// entry carries the commission snapshot taken when it was recorded.
func (c *RateCard) Put(rate ServiceRate) error {
	if err := rate.Validate(); err != nil {
		return err
	}
	for i := range c.Rates {
		if c.Rates[i].Service == rate.Service {
			c.Rates[i] = rate
			return nil
		}
	}
	c.Rates = append(c.Rates, rate)
	return nil
}

// Unconfirmed names every service whose rate has not been confirmed, plus GST
// if it has not been. The day close blocks on this list, and the interface
// shows it, so an unverified figure is structurally in the way rather than
// merely footnoted.
//
// only, when not nil, limits the answer to those services. A day close asks
// about the services that day actually used: an agent who never sends money
// should not be told to confirm a DMT rate before their drawer can tally.
func (c RateCard) Unconfirmed(only map[Kind]bool) []string {
	out := []string{}
	for _, info := range Services() {
		if only != nil && !only[info.Kind] {
			continue
		}
		rate, ok := c.Find(info.Kind)
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("no commission rate is set for %s", info.Label))
		case !rate.Confirmed:
			out = append(out, fmt.Sprintf("the commission rate for %s has not been confirmed against your BC's rate sheet", info.Label))
		}
	}
	if only != nil && len(only) == 0 {
		// Nothing was sold, so there is no commission to net.
		return out
	}
	if !c.GST.Configured() {
		out = append(out, "GST netting has not been set — check the rules that currently apply to you")
	} else if !c.GST.Confirmed {
		out = append(out, "the GST setting has not been confirmed")
	}
	return out
}

// Commission is what one transaction earned, as computed at the moment it was
// recorded. It is stored on the entry and never recomputed: a rate change next
// month cannot rewrite what an entry earned last month.
type Commission struct {
	Service    Kind  `json:"service"`
	GrossPaise int64 `json:"grossPaise"`
	GSTPaise   int64 `json:"gstPaise"`
	NetPaise   int64 `json:"netPaise"`
	// Basis is the derivation in words: which rate, which slab, which clamp,
	// which GST mode. Shown beside every figure.
	Basis string `json:"basis"`
	// Draft is true when any part of the figure rests on something the
	// operator has not confirmed. A draft figure is never presented as
	// earnings.
	Draft bool `json:"draft"`
	// Problem is set instead of a figure when no rate could be applied. The
	// figures are then zero AND Problem says why, so a zero is never read as
	// "this service pays nothing".
	Problem string `json:"problem,omitempty"`
	// RateConfirmed and GSTConfirmed record the state of the inputs at the
	// moment of the snapshot.
	RateConfirmed bool `json:"rateConfirmed"`
	GSTConfirmed  bool `json:"gstConfirmed"`
}

// Earned reports whether this snapshot produced a usable figure.
func (c Commission) Earned() bool { return c.Problem == "" }

// Compute works out the commission on one transaction under this rate card. It
// never returns a bare zero: either a figure with its derivation, or a zero
// with a Problem saying which rate is missing.
func (c RateCard) Compute(service Kind, amountPaise int64) Commission {
	out := Commission{Service: service, GSTConfirmed: c.GST.Confirmed}

	rate, ok := c.Find(service)
	if !ok {
		out.Problem = fmt.Sprintf("%v for %s", ErrNoRate, service.Label())
		out.Basis = "No rate was set when this transaction was recorded, so no commission was computed for it. This tool does not back-fill: enter the rate from your BC's rate sheet and it applies to what you record from then on."
		out.Draft = true
		return out
	}
	out.RateConfirmed = rate.Confirmed

	gross, basis, err := rate.gross(amountPaise)
	if err != nil {
		out.Problem = err.Error()
		out.Basis = basis
		out.Draft = true
		return out
	}
	out.GrossPaise = gross

	switch {
	case !c.GST.Configured():
		out.NetPaise = gross
		out.Basis = basis + " GST netting is not set, so this figure is the gross commission with no GST taken out of it — check the rules that currently apply to you."
		out.Draft = true
	case c.GST.Mode == "inclusive":
		out.GSTPaise = gstInclusive(gross, c.GST.Bps)
		out.NetPaise = gross - out.GSTPaise
		out.Basis = fmt.Sprintf("%s The BC credits this inclusive of GST at %s, so Rs %s of it is GST (gross x %d / %d, rounded half up) and Rs %s is yours.",
			basis, FormatBps(c.GST.Bps), FormatRupees(out.GSTPaise), c.GST.Bps, 10000+c.GST.Bps, FormatRupees(out.NetPaise))
	default: // exclusive
		out.GSTPaise = percentOf(gross, c.GST.Bps)
		out.NetPaise = gross
		out.Basis = fmt.Sprintf("%s GST at %s is charged on top, Rs %s, which is collected and remitted separately and is not part of your Rs %s.",
			basis, FormatBps(c.GST.Bps), FormatRupees(out.GSTPaise), FormatRupees(out.NetPaise))
	}

	out.Draft = out.Draft || !rate.Confirmed || !c.GST.Confirmed
	if out.Draft && out.Problem == "" {
		out.Basis += " DRAFT: part of this rests on a figure you have not confirmed."
	}
	return out
}

// gross applies the rate to an amount and returns the figure with the sentence
// that derives it.
func (r ServiceRate) gross(amountPaise int64) (int64, string, error) {
	if len(r.Bands) > 0 {
		band, ok := r.band(amountPaise)
		if !ok {
			return 0, fmt.Sprintf("Rs %s is outside every slab you entered for %s (%s). This tool will not guess a commission for an amount your rate sheet does not cover.",
					FormatRupees(amountPaise), r.Service.Label(), r.slabSpan()),
				fmt.Errorf("%v: Rs %s for %s", ErrNoBandForAmount, FormatRupees(amountPaise), r.Service.Label())
		}
		gross := band.FlatPaise + percentOf(amountPaise, band.Bps)
		basis := fmt.Sprintf("Rs %s falls in your %s slab, which pays %s: Rs %s.",
			FormatRupees(amountPaise), band.span(), band.pays(), FormatRupees(gross))
		clamped, note := r.clamp(gross)
		return clamped, basis + note, nil
	}

	gross := r.FlatPaise + percentOf(amountPaise, r.Bps)
	var basis string
	switch {
	case r.FlatPaise != 0 && r.Bps != 0:
		basis = fmt.Sprintf("Your rate for %s is Rs %s plus %s of the amount: Rs %s on Rs %s.",
			r.Service.Label(), FormatRupees(r.FlatPaise), FormatBps(r.Bps), FormatRupees(gross), FormatRupees(amountPaise))
	case r.Bps != 0:
		basis = fmt.Sprintf("Your rate for %s is %s of the amount: Rs %s on Rs %s.",
			r.Service.Label(), FormatBps(r.Bps), FormatRupees(gross), FormatRupees(amountPaise))
	default:
		basis = fmt.Sprintf("Your rate for %s is Rs %s flat per transaction.",
			r.Service.Label(), FormatRupees(r.FlatPaise))
	}
	clamped, note := r.clamp(gross)
	return clamped, basis + note, nil
}

// clamp applies the floor and the cap, and says so when it changed the figure.
func (r ServiceRate) clamp(gross int64) (int64, string) {
	if r.MinPaise != 0 && gross < r.MinPaise {
		return r.MinPaise, fmt.Sprintf(" Your floor of Rs %s applies, lifting it to Rs %s.", FormatRupees(r.MinPaise), FormatRupees(r.MinPaise))
	}
	if r.MaxPaise != 0 && gross > r.MaxPaise {
		return r.MaxPaise, fmt.Sprintf(" Your cap of Rs %s applies, holding it to Rs %s.", FormatRupees(r.MaxPaise), FormatRupees(r.MaxPaise))
	}
	return gross, ""
}

// band finds the slab an amount falls in. From is inclusive, To is inclusive,
// and a To of 0 means no upper limit.
func (r ServiceRate) band(amountPaise int64) (Band, bool) {
	for _, candidate := range r.Bands {
		if amountPaise < candidate.FromPaise {
			continue
		}
		if candidate.ToPaise == 0 || amountPaise <= candidate.ToPaise {
			return candidate, true
		}
	}
	return Band{}, false
}

// slabSpan describes the slabs that were entered, for the miss message.
func (r ServiceRate) slabSpan() string {
	parts := make([]string, 0, len(r.Bands))
	for _, band := range r.Bands {
		parts = append(parts, band.span())
	}
	return strings.Join(parts, "; ")
}
