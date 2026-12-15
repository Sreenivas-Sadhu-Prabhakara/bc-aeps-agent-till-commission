package till

import (
	"fmt"
	"sort"
	"strings"
)

// Kind is what an entry in the log records. There are three families.
//
// MOVEMENTS move money. Every one of them moves the cash drawer, the e-value
// float, or both — and for the four customer services the two move in OPPOSITE
// directions. That is the whole model of this tool: a cash-out pays the
// customer from the drawer and credits the agent's float; a deposit takes cash
// into the drawer and debits the float.
//
// ANNOTATIONS say something about an earlier movement: that the agent has now
// verified it at the switch, or that the switch reversed it.
//
// COUNTS record a physical count — the notes in the drawer, or the float figure
// read off the BC portal — against a business day.
type Kind string

const (
	// Customer services.
	AePSWithdrawal Kind = "aeps-withdrawal"
	AePSDeposit    Kind = "aeps-deposit"
	DMTSend        Kind = "dmt-send"
	BBPSBillPay    Kind = "bbps-billpay"

	// The agent's own treasury movements.
	FloatTopUp      Kind = "float-topup"
	FloatSettlement Kind = "float-settlement"
	CashTopUp       Kind = "cash-topup"
	CashBanked      Kind = "cash-banked"

	// Annotations on an earlier movement.
	Confirm Kind = "confirm"
	Reverse Kind = "reverse"

	// Physical counts.
	CashCount  Kind = "cash-count"
	FloatCount Kind = "float-count"
)

// KindInfo is everything the interface needs to describe a kind without
// reimplementing any of it. The effect strings are written out so the operator
// can read, before recording anything, which way each balance will move.
type KindInfo struct {
	Kind        Kind   `json:"kind"`
	Label       string `json:"label"`
	Family      string `json:"family"`
	CashEffect  string `json:"cashEffect"`
	FloatEffect string `json:"floatEffect"`
	What        string `json:"what"`
	// CustomerFacing marks the four services a customer is standing at the
	// counter for; only these earn commission.
	CustomerFacing bool `json:"customerFacing"`
}

var kinds = map[Kind]KindInfo{
	AePSWithdrawal: {
		Kind: AePSWithdrawal, Label: "AePS withdrawal (cash-out)", Family: "service",
		CashEffect: "cash out of the drawer", FloatEffect: "float credited",
		What:           "The customer withdraws from their own bank account with an Aadhaar-authenticated fingerprint on your device. You hand over the cash; the switch credits your e-value.",
		CustomerFacing: true,
	},
	AePSDeposit: {
		Kind: AePSDeposit, Label: "AePS deposit (cash-in)", Family: "service",
		CashEffect: "cash into the drawer", FloatEffect: "float debited",
		What:           "The customer hands you cash to go into their own bank account. Your e-value pays for it.",
		CustomerFacing: true,
	},
	DMTSend: {
		Kind: DMTSend, Label: "DMT send (money transfer)", Family: "service",
		CashEffect: "cash into the drawer", FloatEffect: "float debited",
		What:           "The customer hands you cash to send to a beneficiary account. Your e-value funds the transfer.",
		CustomerFacing: true,
	},
	BBPSBillPay: {
		Kind: BBPSBillPay, Label: "BBPS bill payment", Family: "service",
		CashEffect: "cash into the drawer", FloatEffect: "float debited",
		What:           "The customer hands you cash to pay a bill on BBPS. Your e-value pays the biller.",
		CustomerFacing: true,
	},
	FloatTopUp: {
		Kind: FloatTopUp, Label: "Float top-up (e-value loaded)", Family: "treasury",
		CashEffect: "cash out of the drawer, only if you funded it from the drawer", FloatEffect: "float credited",
		What: "You paid your BC or bank and they loaded e-value. Say whether the money came out of this drawer or from your own bank account, because only the first one moves the drawer.",
	},
	FloatSettlement: {
		Kind: FloatSettlement, Label: "Float settled out to your bank", Family: "treasury",
		CashEffect: "no effect on the drawer", FloatEffect: "float debited",
		What: "You settled e-value back out to your own bank account. The drawer does not move.",
	},
	CashTopUp: {
		Kind: CashTopUp, Label: "Cash brought into the drawer", Family: "treasury",
		CashEffect: "cash into the drawer", FloatEffect: "no effect on the float",
		What: "You put cash into the drawer from your own bank or from home — the morning opening float, or a mid-day refill after a run of cash-outs.",
	},
	CashBanked: {
		Kind: CashBanked, Label: "Cash taken out of the drawer to the bank", Family: "treasury",
		CashEffect: "cash out of the drawer", FloatEffect: "no effect on the float",
		What: "You took surplus cash out of the drawer and banked it, or took it home.",
	},
	Confirm: {
		Kind: Confirm, Label: "Confirm an earlier transaction", Family: "annotation",
		CashEffect: "no effect", FloatEffect: "no effect",
		What: "You have checked an earlier transaction against your BC portal or passbook and it is there. This is your own attestation; this tool never contacts the switch.",
	},
	Reverse: {
		Kind: Reverse, Label: "Record a reversal", Family: "annotation",
		CashEffect: "cash back into the drawer only if the customer actually returned it", FloatEffect: "the original float movement is undone",
		What: "The switch reversed an earlier transaction. The float movement is undone by this new entry — the original entry is never deleted. Say how much cash actually came back, which may be nothing.",
	},
	CashCount: {
		Kind: CashCount, Label: "Physical cash count", Family: "count",
		CashEffect: "no effect — this is what you counted, not a movement", FloatEffect: "no effect",
		What: "Count the notes and coins in the drawer and record the total. A day with no count recorded is UNCOUNTED, and this tool will not call it balanced.",
	},
	FloatCount: {
		Kind: FloatCount, Label: "Float balance read off the BC portal", Family: "count",
		CashEffect: "no effect", FloatEffect: "no effect — this is what you read, not a movement",
		What: "The e-value balance your BC portal or app shows right now. Recorded so the day close can compare it against what this log says it should be.",
	},
}

// AllKinds returns every kind in a stable order, services first.
func AllKinds() []KindInfo {
	order := []Kind{
		AePSWithdrawal, AePSDeposit, DMTSend, BBPSBillPay,
		FloatTopUp, FloatSettlement, CashTopUp, CashBanked,
		Confirm, Reverse, CashCount, FloatCount,
	}
	out := make([]KindInfo, 0, len(order))
	for _, k := range order {
		out = append(out, kinds[k])
	}
	return out
}

// Services returns the four customer-facing services, which are the only kinds
// a commission rate can be set against.
func Services() []KindInfo {
	out := []KindInfo{}
	for _, info := range AllKinds() {
		if info.CustomerFacing {
			out = append(out, info)
		}
	}
	return out
}

// ParseKind validates a kind that arrived from the interface. An unknown kind
// is refused rather than defaulted: a form that posts its own label text
// instead of a value must fail loudly, not land in the register as something
// else.
func ParseKind(text string) (Kind, error) {
	raw := Kind(strings.TrimSpace(strings.ToLower(text)))
	if raw == "" {
		return "", fmt.Errorf("no kind of entry was given")
	}
	if _, ok := kinds[raw]; !ok {
		names := make([]string, 0, len(kinds))
		for k := range kinds {
			names = append(names, string(k))
		}
		sort.Strings(names)
		return "", fmt.Errorf("%q is not a kind of entry this tool records; it is one of: %s", text, strings.Join(names, ", "))
	}
	return raw, nil
}

// Info describes a kind. The kind must already be valid.
func (k Kind) Info() KindInfo { return kinds[k] }

// Label is the human name of the kind.
func (k Kind) Label() string {
	if info, ok := kinds[k]; ok {
		return info.Label
	}
	return string(k)
}

// IsMovement reports whether the kind moves money by itself. A reversal moves
// money too, but derived from the entry it reverses rather than from its own
// amount, so it is handled apart.
func (k Kind) IsMovement() bool {
	switch k {
	case AePSWithdrawal, AePSDeposit, DMTSend, BBPSBillPay,
		FloatTopUp, FloatSettlement, CashTopUp, CashBanked:
		return true
	}
	return false
}

// IsService reports whether a customer was at the counter for this.
func (k Kind) IsService() bool { return kinds[k].CustomerFacing }

// IsCount reports whether the kind records a physical count.
func (k Kind) IsCount() bool { return k == CashCount || k == FloatCount }

// legs returns the drawer and float movements a kind makes, in paise.
//
// fee is a fee the agent collected from the customer in cash on top of the
// transaction amount. It goes into the drawer and nowhere near the float, and
// it is NOT the BC's commission — see rates.go.
//
// fundedFromDrawer applies to a float top-up only: e-value paid for out of the
// drawer takes cash out of the drawer, e-value paid for from the agent's own
// bank account does not.
func legs(k Kind, amountPaise, feePaise int64, fundedFromDrawer bool) (cash int64, float int64) {
	switch k {
	case AePSWithdrawal:
		return -amountPaise + feePaise, amountPaise
	case AePSDeposit, DMTSend, BBPSBillPay:
		return amountPaise + feePaise, -amountPaise
	case FloatTopUp:
		if fundedFromDrawer {
			return -amountPaise, amountPaise
		}
		return 0, amountPaise
	case FloatSettlement:
		return 0, -amountPaise
	case CashTopUp:
		return amountPaise, 0
	case CashBanked:
		return -amountPaise, 0
	}
	return 0, 0
}
