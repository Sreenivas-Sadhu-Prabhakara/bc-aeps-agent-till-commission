# BC / AePS Agent Till & Commission

A till for the shop that doubles as a **Banking Correspondent point**. It tracks the two balances
that move in opposite directions all day — the **e-value float** at the switch and the **cash in the
drawer** — as figures *replayed from an append-only log*, warns before the float runs out, snapshots
the commission on every transaction at the rate in force when it was recorded, and closes the day
with a cash-versus-wallet tally that **refuses to call an uncounted day balanced**.

One Go binary, nothing outside the standard library. It serves a small web interface on `127.0.0.1`
and stores everything in one local JSON file.

Explainer: <https://sreenivas-sadhu-prabhakara.github.io/bc-aeps-agent-till-commission/>

> **This tool cannot confirm that a transaction succeeded.**
> It makes **no outbound network call of any kind** — not to your BC, not to your sponsor bank, not
> to NPCI, not to any switch. Everything in it is **your own record**. A transaction stays *pending*
> until you have checked it on your BC portal and said so, and nothing pending is ever shown as
> settled.
>
> **It holds no Aadhaar number, no masked Aadhaar and no biometric data**, and it refuses anything
> that looks like a twelve-digit number in its two free-text notes.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/) — free, open-source
tools for micro and small businesses in India and the Philippines.

## What it does

**Two balances, coupled, moving opposite ways.** Every customer transaction moves both:

| What happened | Cash drawer | E-value float |
|---|---|---|
| AePS withdrawal — customer takes cash off their own account | cash **out** | float **credited** |
| AePS deposit — customer puts cash into their own account | cash **in** | float **debited** |
| DMT send — customer sends cash to a beneficiary | cash **in** | float **debited** |
| BBPS bill payment — customer pays a bill in cash | cash **in** | float **debited** |
| Float top-up — you buy e-value | cash out *only if you paid from the drawer* | float **credited** |
| Float settled out to your bank | no change | float **debited** |
| Cash brought into / taken out of the drawer | cash **in** / **out** | no change |

- **Nothing is stored as a total.** Both balances are the sum of every entry, replayed in recording
  order, every time you look. The interface shows that sum broken down kind by kind.
- **Neither balance can go below zero, and the two impossibilities mean different things.**
  A float below zero is impossible at the switch, so an entry that would cause one is **refused**
  with the fix named. Cash below zero really happened, so the entry is **accepted** and reported as
  a named reconciliation error against the exact entry — never clamped to a comfortable zero.
- **Pending, confirmed-by-you, reversed** are modelled explicitly and derived from the log. A
  reversal restores the float through a **new entry**; the original is never touched. Cash only
  comes back if it actually came back, and the hole it leaves is named and sized.
- **Commission is snapshotted** at the moment a transaction is recorded, with the derivation in
  words. A rate change next month does not move last month's figures, and the tool never back-fills.
- **The float warning** divides your headroom by the average size of the withdrawals *you have
  recorded*. With no withdrawals it says so instead of inventing an average; with no floor set it
  says that too instead of staying quiet.
- **The day close** demands a physical cash count. Without one the day is **uncounted** — not
  balanced, not clean, not a tally — and the close says so and exports stamped `DRAFT - NOT A TALLY`.

## Who it's for

Village and small-town kiranas, general stores, recharge shops and photocopy counters in India that
double as a Banking Correspondent point: AePS cash-out and cash-in, domestic money transfer, and
BBPS bill payment. One counter per copy of the tool, because the drawer is per counter.

## The named rules it implements

| Named | What it is | What this tool does with it |
|---|---|---|
| **RBI Business Correspondent framework** | Lets a bank deliver banking services through an agent away from a branch. The BC acts for the bank; the bank stays responsible. | Why the e-value float and the drawer are two different things, and why the commission is the bank's or BC network's to set — never this tool's. |
| **NPCI AePS** (Aadhaar Enabled Payment System) | Cash withdrawal, cash deposit, balance enquiry and mini statement at a BC point, on the customer's Aadhaar number with a biometric authentication on the agent's device. | Why a cash-out *credits* the float: the money comes off the customer's own account through the switch. |
| **BBPS** (Bharat Bill Payment System) | The integrated bill-payment platform a BC agent pays bills on. | A bill payment is cash into the drawer and e-value out of the float. |

**No circular, master direction or notification number is quoted anywhere in this tool.** The three
frameworks above are named because they exist and are well documented. A wrong citation is worse
than none.

### What this tool refuses to state

- **No commission rate, slab, floor or cap is shipped. Not one.** Commission at a BC point is set by
  your BC and your sponsor bank, per service, and it changes. You type in what your rate sheet says,
  note where it came from and from when, and tick it as checked. Until you do, every earnings figure
  is stamped **DRAFT** and the day close will not report a clean tally — the unverified state is
  structurally in the way, not a footnote.
- **No GST figure and no GST treatment is shipped.** Whether your commission is credited inclusive
  of GST or has it added on top, and at what rate, is yours to set. The setting is labelled
  *check current rules* in the interface, not only in this README.
- **No transaction limits, no per-day caps, no TDS.**
- **No view on what you may charge a customer.** There is a field for a cash fee you took, because
  the drawer will not tally without it. It is recorded, kept strictly apart from the BC's
  commission, and nothing in this tool says whether you were entitled to take it.
- **A slab miss is never a zero.** An amount outside every slab you entered produces a named miss
  that says which slabs you entered, because a zero meaning "no rate covers this" is how an agent
  comes to believe a service pays nothing.

## Money and the register

- **Integer paise everywhere.** No floating-point number goes near money. The unit is explicit in
  the data model and in the interface.
- **Rounding rule, stated and tested:** a percentage of an amount is rounded **half up at the
  paise**. Amounts are never negative here, so half up and half away from zero coincide. Addition,
  subtraction and the floor/cap clamps are exact.
- **Append-only.** No edit path and no delete path — not in the interface, not in the API. A
  correction is a new entry: a confirmation, a reversal, or a recount that supersedes an earlier
  count and leaves it visible.
- **Recording time is the tool's; the business day is yours.** Separate, clearly-labelled fields. A
  business day in the future is refused.
- **Not tamper-evident, and never described as such.** There is no hash chain. Anybody who can read
  the data file can edit it. What is guaranteed is that nothing the tool does ever edits or deletes
  an entry, and that an inconsistency introduced from outside is reported by name on replay.

## Install & run

Go 1.25 or later, standard library only.

```sh
# build it once, then run the binary anywhere
go build -o bc-aeps-agent-till-commission .
./bc-aeps-agent-till-commission

# or run it straight from the source directory
go run .

# choose a different port or data file
./bc-aeps-agent-till-commission -addr 127.0.0.1:8137 -data ~/till.json

# the checks
gofmt -l .
go vet ./...
go test ./...
```

Then open <http://127.0.0.1:8080/>. It binds to loopback, so it is not reachable from your network
unless you deliberately change `-addr`.

Start under **Rates & settings**: enter your commission rates from your BC's rate sheet, set your
GST treatment, set the float floor you want warning at. Then record the morning's cash and e-value.

## What the data file holds, and what it would expose

One JSON file at the path given by `-data`, written with **owner-only permissions** (`0600`) and
written atomically — temporary file in the same directory, then renamed into place — so an
interrupted write cannot corrupt what you already had. Back it up by copying that one file.

**Anybody who can read that file** — anybody with your login, or with the disk — **can see:**

- every transaction amount, and the cash and e-value leg each one moved;
- the business day and the recording time of each;
- the **RRN / transaction id** you typed from each device receipt;
- whatever you typed in the free-text customer note (a first name, a landmark) and the general note;
- your commission rates, their sources, and your GST setting;
- your physical cash counts and the float balances you read off your BC portal.

**It holds none of this, and has no field that could:** an Aadhaar number, a masked Aadhaar, any
biometric data, a bank account number, a card number, a customer phone number or address. The tool
**refuses** any input that looks like a twelve-digit number in the customer note or the general
note. Nothing is written to any log file. No identifier appears in the name of anything you
download — the exports are always `bc-till-ledger.csv` and `bc-till-day-close.csv`.

Nothing else leaves your machine. The interface is embedded in the binary, the tool binds to
loopback, and it makes **no outbound network call of any kind** — no account, no telemetry, no
analytics, no update check, no third-party script or font, and no connection to any bank, BC portal
or switch.

## Exports

Two CSVs: the whole log, and one day's close. **Both use this tool's own working layout.** Neither
is a prescribed register, a statutory return, or a format any bank, BC or scheme has published, and
the first line of every export says so, so a sheet that has travelled away from this tool still
carries the warning. A day close that is not a clean tally is stamped `DRAFT - NOT A TALLY` with
every blocker written out underneath.

## Scope and accuracy — what it does NOT do

- It does **not** talk to the switch, your BC portal, your sponsor bank or NPCI. It cannot confirm a
  transaction and never pretends to. *Confirmed* here always means **confirmed by you**.
- It does **not** perform the AePS transaction. Your BC's device and application do that; this is
  the book beside them.
- It does **not** tell you what your commission should be, what you may charge a customer, how much
  a customer may withdraw, or whether anything you did was permitted.
- It does **not** compute any commission for a transaction recorded before you set a rate, and it
  will **not** back-fill one later. Set your rates first.
- It does **not** support a rate that changes mid-day: a rate applies from when you save it, and
  past snapshots stand.
- It does **not** sync between devices. One machine, one data file, one counter.
- It knows **only** what you typed in. A transaction you did not record cannot appear and a wrong
  amount stays wrong — which is precisely why the day close insists on a physical count.
- It is a book, not a bank. It makes nobody compliant with anything.

## Companions

| Tool | What it owns |
|---|---|
| [Din-Close](https://sreenivas-sadhu-prabhakara.github.io/din-close-daily-cash-tally/) | The end-of-day cash tally for a kirana or sari-sari drawer |
| [PayMatch](https://sreenivas-sadhu-prabhakara.github.io/paymatch-upi-qr-ph-reconciliation/) | Reconciling a UPI / QR Ph / GCash statement against recorded sales |
| [UPI / QR Ph Collection Board](https://sreenivas-sadhu-prabhakara.github.io/upi-qrph-collection-board/) | Doorstep collection register for field staff |

This tool owns the **BC agent's e-value float and cash till** — the one wallet the others do not
know about.

## Licence

MIT. See [LICENSE](LICENSE).
