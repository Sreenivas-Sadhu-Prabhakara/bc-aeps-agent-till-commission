/* BC / AePS Agent Till — the local interface.
 *
 * Every rule lives in the Go package behind /api: the leg each kind moves, the
 * commission snapshot, the reconciliation errors, the day-close gate. This file
 * reads the answers and draws them. The one thing it does work out for itself
 * is turning what you typed into integer paise, and it does that with integer
 * arithmetic on the two halves of the number — never a floating-point multiply.
 *
 * Everything is built with createElement and textContent rather than innerHTML:
 * a customer note or an RRN is whatever the operator typed, and it goes into
 * the page as text and never as markup. */
(function () {
  "use strict";

  /* ---------- small helpers ---------- */

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
    if (message) window.scrollTo({ top: 0, behavior: "smooth" });
  }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      var type = response.headers.get("Content-Type") || "";
      if (type.indexOf("application/json") < 0) {
        if (!response.ok) throw new Error("the tool returned " + response.status);
        return response.text();
      }
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  /* ---------- money, in integer paise ---------- */

  /* toPaise reads "1500", "1500.50", "1,500.5" into an integer count of paise.
     Two decimal places at most: a third would be a dropped digit, and a dropped
     digit here is somebody's money. The same function reads a percentage into
     basis points, because 1.5 per cent is 150 hundredths of a per cent. */
  function toPaise(text, what) {
    var raw = String(text === undefined || text === null ? "" : text).trim().replace(/[,₹\s]/g, "");
    if (raw === "") return 0;
    var match = /^(\d*)(?:\.(\d{1,2}))?$/.exec(raw);
    if (!match || (match[1] === "" && match[2] === undefined)) {
      throw new Error("“" + text + "” is not a figure this tool will take for " + (what || "that") + " — use rupees and paise, at most two decimal places");
    }
    var whole = match[1] === "" ? 0 : parseInt(match[1], 10);
    var frac = match[2] === undefined ? 0 : parseInt((match[2] + "00").slice(0, 2), 10);
    return whole * 100 + frac;
  }

  function rupees(paise) {
    var value = Number(paise) || 0;
    var sign = value < 0 ? "-" : "";
    var absolute = Math.abs(value);
    return sign + "₹" + Math.floor(absolute / 100).toLocaleString("en-IN") + "." + String(absolute % 100).padStart(2, "0");
  }

  function percent(bps) {
    var value = Number(bps) || 0;
    return (value / 100).toFixed(2) + "%";
  }

  function signed(paise) {
    var value = Number(paise) || 0;
    if (value === 0) return "no change";
    return (value > 0 ? "+" : "") + rupees(value);
  }

  /* ---------- state the page keeps ---------- */

  var state = null;
  var bands = [];

  function kindInfo(kind) {
    if (!state) return null;
    for (var i = 0; i < state.kinds.length; i++) {
      if (state.kinds[i].kind === kind) return state.kinds[i];
    }
    return null;
  }

  function rateFor(service) {
    if (!state || !state.rates || !state.rates.rates) return null;
    for (var i = 0; i < state.rates.rates.length; i++) {
      if (state.rates.rates[i].service === service) return state.rates.rates[i];
    }
    return null;
  }

  /* ---------- tabs ---------- */

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));

  function show(name) {
    tabs.forEach(function (button) {
      var on = button.getAttribute("data-tab") === name;
      button.setAttribute("aria-pressed", on ? "true" : "false");
      var panel = byId("panel-" + button.getAttribute("data-tab"));
      if (panel) panel.hidden = !on;
    });
    flash("");
    if (name === "close") runClose();
    if (name === "earnings") runEarnings();
  }

  tabs.forEach(function (button) {
    button.addEventListener("click", function () { show(button.getAttribute("data-tab")); });
  });

  /* ---------- the till ---------- */

  function balanceCard(className, label, paise, derivation) {
    var card = el("div", "bal " + className + (Number(paise) < 0 ? " neg" : ""));
    card.appendChild(el("div", "l", label));
    card.appendChild(el("div", "n", rupees(paise)));
    if (derivation) card.appendChild(el("div", "d", derivation));
    return card;
  }

  function drawTill() {
    var balances = state.balances;
    var box = byId("balances");
    clear(box);

    box.appendChild(balanceCard("cash", "Cash in the drawer", balances.cashPaise, balances.cashBasis));
    box.appendChild(balanceCard("float", "E-value float — everything you recorded", balances.floatPaise, balances.floatBasis));
    box.appendChild(balanceCard("float sub-bal", "Of that, float you have actually checked",
      balances.floatVerifiedPaise,
      balances.pendingCount
        ? balances.pendingCount + " transaction(s) carrying " + rupees(balances.unverifiedFloatPaise) + " are still unconfirmed. This tool cannot ask the switch."
        : "Nothing is unconfirmed."));
    if (balances.reversalCashGapPaise) {
      box.appendChild(balanceCard("cash sub-bal neg", "Cash a reversal never put back",
        -balances.reversalCashGapPaise,
        balances.reversedCount + " reversed transaction(s). This is a real loss, already in the drawer figure above."));
    }

    var body = byId("basis-table").querySelector("tbody");
    clear(body);
    (balances.basis || []).forEach(function (line) {
      var row = el("tr");
      row.appendChild(el("td", null, line.label));
      row.appendChild(el("td", "num", line.count));
      row.appendChild(el("td", "num", signed(line.cashPaise)));
      row.appendChild(el("td", "num", signed(line.floatPaise)));
      body.appendChild(row);
    });
    if (!(balances.basis || []).length) {
      var empty = el("tr");
      var cell = el("td", null, "Nothing recorded yet, so both balances are nought — which is a fact about this log, not about your drawer.");
      cell.colSpan = 4;
      empty.appendChild(cell);
      body.appendChild(empty);
    }

    drawRunway();
    drawRecon();
  }

  function drawRunway() {
    var runway = state.runway;
    var box = byId("runway");
    clear(box);
    var card = el("div", "runway " + (runway.warn ? "warn" : "ok"));
    card.appendChild(el("div", "head", runway.warn
      ? "The e-value float needs topping up"
      : (runway.hasSample
          ? "The float covers about " + runway.moreCashOuts + " more cash-out(s) of your average size"
          : "The float stands at " + rupees(runway.floatPaise))));
    card.appendChild(el("div", "basis", runway.basis));
    box.appendChild(card);
  }

  function drawRecon() {
    var box = byId("recon");
    clear(box);
    var problems = (state.balances && state.balances.recon) || [];
    if (!problems.length) return;
    box.appendChild(el("h3", "sub", "Things in this log that do not add up"));
    problems.forEach(function (problem) {
      var card = el("div", "recon");
      card.appendChild(el("div", "code", problem.code));
      card.appendChild(el("div", "msg", problem.message));
      card.appendChild(el("div", "mean", problem.meaning));
      box.appendChild(card);
    });
  }

  /* ---------- the record form ---------- */

  function fillKindSelect() {
    var select = byId("e-kind");
    clear(select);
    var families = [
      ["service", "At the counter"],
      ["treasury", "Your own cash and e-value"],
      ["count", "Counting"],
      ["annotation", "About an earlier transaction"]
    ];
    families.forEach(function (pair) {
      var group = document.createElement("optgroup");
      group.label = pair[1];
      state.kinds.forEach(function (info) {
        if (info.family !== pair[0]) return;
        var option = document.createElement("option");
        /* Always an explicit value: a select that posts its own label text is
           how a register ends up holding a heading. */
        option.value = info.kind;
        option.textContent = info.label;
        group.appendChild(option);
      });
      select.appendChild(group);
    });
  }

  function fillRefSelect() {
    var select = byId("e-ref");
    var previous = select.value;
    clear(select);
    var placeholder = document.createElement("option");
    placeholder.value = "";
    placeholder.textContent = "— choose a transaction —";
    select.appendChild(placeholder);
    (state.rows || []).forEach(function (row) {
      if (row.status !== "pending") return;
      var option = document.createElement("option");
      option.value = String(row.seq);
      option.textContent = "#" + row.seq + " · " + row.day + " · " +
        (kindInfo(row.kind) ? kindInfo(row.kind).label : row.kind) + " · " + rupees(row.amountPaise) +
        (row.switchRef ? " · " + row.switchRef : "");
      select.appendChild(option);
    });
    if (previous) select.value = previous;
  }

  function currentKind() { return byId("e-kind").value; }

  function syncForm() {
    var kind = currentKind();
    var info = kindInfo(kind);
    byId("kind-what").textContent = info ? info.what : "";

    var isAnnotation = kind === "confirm" || kind === "reverse";
    byId("amount-row").hidden = isAnnotation;
    byId("ref-field").hidden = !isAnnotation;
    byId("returned-field").hidden = kind !== "reverse";
    byId("funded-field").hidden = kind !== "float-topup";
    byId("fee-field").hidden = !(info && info.customerFacing);
    byId("refs-row").hidden = isAnnotation || (info && info.family === "count");
    byId("privacy-note").hidden = !(info && info.customerFacing);
    byId("amount-label").textContent = (info && info.family === "count")
      ? "The total you counted, in rupees"
      : "Amount in rupees";

    drawEffect();
  }

  function drawEffect() {
    var kind = currentKind();
    var info = kindInfo(kind);
    var box = byId("effect");
    clear(box);
    if (!info) return;

    var amount = 0, fee = 0;
    try { amount = toPaise(byId("e-amount").value, "the amount"); } catch (err) { amount = 0; }
    try { fee = toPaise(byId("e-fee").value, "the fee"); } catch (err) { fee = 0; }

    box.appendChild(el("div", null, "What this will do: " + info.cashEffect + ", " + info.floatEffect + "."));

    if (info.family === "count") {
      box.appendChild(el("div", "basis", "A count moves nothing. It records what you found, so the day close can compare it with what this log says."));
      return;
    }
    if (kind === "confirm") {
      box.appendChild(el("div", "basis", "Confirming moves nothing. It records that you checked the transaction on your BC portal — your attestation, not the switch's."));
      return;
    }
    if (kind === "reverse") {
      box.appendChild(el("div", "basis", "A reversal is a NEW entry. The original stays exactly as recorded; this entry undoes its e-value movement and puts back whatever cash actually came back."));
      return;
    }
    if (!amount) return;

    var cash = 0, floatLeg = 0;
    if (kind === "aeps-withdrawal") { cash = -amount + fee; floatLeg = amount; }
    else if (kind === "aeps-deposit" || kind === "dmt-send" || kind === "bbps-billpay") { cash = amount + fee; floatLeg = -amount; }
    else if (kind === "float-topup") { cash = byId("e-funded").checked ? -amount : 0; floatLeg = amount; }
    else if (kind === "float-settlement") { floatLeg = -amount; }
    else if (kind === "cash-topup") { cash = amount; }
    else if (kind === "cash-banked") { cash = -amount; }

    var pair = el("div", "pair");
    pair.appendChild(el("span", cash > 0 ? "up" : (cash < 0 ? "down" : null), "drawer " + signed(cash) + " → " + rupees(state.balances.cashPaise + cash)));
    pair.appendChild(el("span", floatLeg > 0 ? "up" : (floatLeg < 0 ? "down" : null), "float " + signed(floatLeg) + " → " + rupees(state.balances.floatPaise + floatLeg)));
    box.appendChild(pair);

    if (info.customerFacing) {
      var rate = rateFor(kind);
      if (!rate) {
        box.appendChild(el("div", "basis", "No commission rate is set for this service, so this transaction will be recorded with no commission computed — and this tool will not back-fill it later. Set the rate first under Rates & settings."));
      } else if (!rate.confirmed) {
        box.appendChild(el("div", "basis", "The rate for this service has not been confirmed against your BC's rate sheet, so the commission snapshot will be stamped DRAFT."));
      }
    }
  }

  ["e-amount", "e-fee"].forEach(function (id) {
    byId(id).addEventListener("input", drawEffect);
  });
  byId("e-funded").addEventListener("change", drawEffect);
  byId("e-kind").addEventListener("change", syncForm);

  byId("entry-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var kind = currentKind();
    var info = kindInfo(kind);
    var payload = {
      kind: kind,
      day: byId("e-day").value || state.today,
      occurredAt: byId("e-occurred").value.trim()
    };
    try {
      if (kind === "confirm" || kind === "reverse") {
        var ref = parseInt(byId("e-ref").value, 10);
        if (!ref) throw new Error("choose which transaction this is about");
        payload.ref = ref;
        if (kind === "reverse") payload.cashReturnedPaise = toPaise(byId("e-returned").value, "the cash that came back");
      } else {
        payload.amountPaise = toPaise(byId("e-amount").value, "the amount");
        if (info && info.customerFacing) payload.feePaise = toPaise(byId("e-fee").value, "the fee");
        if (kind === "float-topup") payload.fundedFromDrawer = byId("e-funded").checked;
      }
      if (!byId("refs-row").hidden) {
        payload.switchRef = byId("e-switchref").value.trim();
        payload.customerRef = byId("e-customerref").value.trim();
      }
      payload.note = byId("e-note").value.trim();
    } catch (err) { fail(err); return; }

    api("POST", "api/entry", payload).then(function (result) {
      var message = "Recorded as entry #" + result.entry.seq + ". Drawer " + rupees(result.balances.cashPaise) +
        ", float " + rupees(result.balances.floatPaise) + ".";
      if (result.entry.commission && result.entry.commission.problem) {
        message += " No commission was computed: " + result.entry.commission.problem;
      }
      byId("e-amount").value = "";
      byId("e-fee").value = "";
      byId("e-returned").value = "";
      byId("e-switchref").value = "";
      byId("e-customerref").value = "";
      byId("e-note").value = "";
      byId("e-occurred").value = "";
      return load().then(function () {
        flash(message, result.entry.commission && result.entry.commission.problem ? null : "ok");
      });
    }).catch(fail);
  });

  /* ---------- the log ---------- */

  function statusChip(row) {
    if (!row.status) return el("span", "chip", "—");
    if (row.status === "confirmed-by-agent") return el("span", "chip green", "confirmed by you");
    if (row.status === "reversed") return el("span", "chip red", "reversed");
    return el("span", "chip amber", "pending");
  }

  function drawLedger() {
    var body = byId("ledger-table").querySelector("tbody");
    clear(body);
    var rows = state.rows || [];
    byId("ledger-empty").hidden = rows.length > 0;
    byId("ledger-table").parentNode.hidden = rows.length === 0;

    rows.forEach(function (row) {
      var info = kindInfo(row.kind);
      var tr = el("tr", row.status === "reversed" ? "reversed" : null);
      tr.appendChild(el("td", "num", row.seq));

      var day = el("td");
      day.appendChild(el("span", null, row.day));
      day.appendChild(el("span", "sub2", "written up " + new Date(row.recordedAt).toLocaleString() + (row.occurredAt ? " · " + row.occurredAt : "")));
      tr.appendChild(day);

      var what = el("td", "what");
      what.appendChild(el("span", null, info ? info.label : row.kind));
      if (row.ref) what.appendChild(el("span", "sub2", "about entry #" + row.ref));
      if (row.note) what.appendChild(el("span", "sub2", row.note));
      tr.appendChild(what);

      var amount = el("td", "num");
      amount.appendChild(el("span", null, row.kind === "confirm" || row.kind === "reverse" ? "—" : rupees(row.amountPaise)));
      if (row.feePaise) amount.appendChild(el("span", "sub2", "fee " + rupees(row.feePaise)));
      if (row.cashReturnedPaise) amount.appendChild(el("span", "sub2", "cash back " + rupees(row.cashReturnedPaise)));
      tr.appendChild(amount);

      tr.appendChild(el("td", "num", signed(row.cashLegPaise)));
      tr.appendChild(el("td", "num", signed(row.floatLegPaise)));

      var status = el("td");
      status.appendChild(statusChip(row));
      tr.appendChild(status);

      var commission = el("td", "num");
      if (row.commission && row.commission.problem) {
        commission.appendChild(el("span", "chip red", "not computed"));
      } else if (row.commission && (row.commission.grossPaise || row.commission.netPaise)) {
        commission.appendChild(el("span", null, rupees(row.commission.netPaise)));
        commission.appendChild(el("span", "sub2", row.commission.draft ? "DRAFT" : "net of GST"));
      } else {
        commission.appendChild(el("span", null, "—"));
      }
      commission.title = (row.commission && row.commission.basis) || "";
      tr.appendChild(commission);

      var reference = el("td", "mono");
      reference.appendChild(el("span", null, row.switchRef || "—"));
      if (row.customerRef) reference.appendChild(el("span", "sub2", row.customerRef));
      tr.appendChild(reference);

      var acts = el("td", "acts");
      if (row.status === "pending") {
        var confirm = el("button", null, "Confirm");
        confirm.type = "button";
        confirm.addEventListener("click", function () { annotate("confirm", row); });
        acts.appendChild(confirm);
        var reverse = el("button", "danger", "Reversed");
        reverse.type = "button";
        reverse.addEventListener("click", function () { annotate("reverse", row); });
        acts.appendChild(reverse);
      }
      tr.appendChild(acts);

      body.appendChild(tr);
    });
  }

  /* annotate jumps to the form with the transaction chosen, rather than
     confirming behind the operator's back: a confirmation is an attestation
     and it deserves a deliberate click. */
  function annotate(kind, row) {
    show("record");
    byId("e-kind").value = kind;
    syncForm();
    byId("e-ref").value = String(row.seq);
    byId("e-day").value = state.today;
    flash(kind === "confirm"
      ? "Confirming entry #" + row.seq + " records that YOU checked it on your BC portal. This tool cannot check it."
      : "Recording a reversal of entry #" + row.seq + ". Say how much cash actually came back — often nothing.");
  }

  /* ---------- commission ---------- */

  function runEarnings() {
    var from = byId("earn-from").value;
    var to = byId("earn-to").value;
    var query = [];
    if (from) query.push("from=" + encodeURIComponent(from));
    if (to) query.push("to=" + encodeURIComponent(to));
    api("GET", "api/earnings" + (query.length ? "?" + query.join("&") : ""))
      .then(drawEarnings).catch(fail);
  }

  byId("earn-run").addEventListener("click", runEarnings);

  function drawEarnings(earnings) {
    var box = byId("earnings-body");
    clear(box);

    var strip = el("div", "balances");
    strip.appendChild(balanceCard("cash", "Commission earned, net", earnings.netPaise, earnings.basis));
    strip.appendChild(balanceCard("float sub-bal", "GST on it", earnings.gstPaise,
      "Your own GST setting — check current rules. This tool asserts no rate."));
    strip.appendChild(balanceCard("float sub-bal", "Riding on unconfirmed transactions", earnings.pendingNetPaise,
      earnings.pendingCount + " transaction(s). Not earnings."));
    if (earnings.feeCollectedPaise) {
      strip.appendChild(balanceCard("cash sub-bal", "Fees you took in cash", earnings.feeCollectedPaise,
        "Collected from customers at the counter. Not the BC's commission — check what your BC and the scheme rules allow you to charge."));
    }
    box.appendChild(strip);

    if (earnings.draft) {
      var warn = el("div", "bigwarn");
      warn.appendChild(el("strong", null, "DRAFT. "));
      warn.appendChild(el("span", null, "Something behind these figures has not been confirmed, so they are not earnings you can rely on:"));
      var list = el("ul", "blockers");
      (earnings.blockers || []).forEach(function (blocker) { list.appendChild(el("li", null, blocker)); });
      warn.appendChild(list);
      box.appendChild(warn);
    }

    var table = el("table", "breakdown");
    var head = el("thead");
    var headRow = el("tr");
    ["Service", "Transactions", "Earned", "Gross", "GST", "Net", "Pending", "Reversed", "No rate set"].forEach(function (label, index) {
      headRow.appendChild(el("th", index ? "num" : null, label));
    });
    head.appendChild(headRow);
    table.appendChild(head);
    var body = el("tbody");
    (earnings.lines || []).forEach(function (line) {
      var row = el("tr");
      row.appendChild(el("td", null, line.label));
      row.appendChild(el("td", "num", line.count));
      row.appendChild(el("td", "num", line.earnedCount));
      row.appendChild(el("td", "num", rupees(line.grossPaise)));
      row.appendChild(el("td", "num", rupees(line.gstPaise)));
      row.appendChild(el("td", "num", rupees(line.netPaise)));
      row.appendChild(el("td", "num", line.pendingCount));
      row.appendChild(el("td", "num", line.reversedCount));
      row.appendChild(el("td", "num", line.notComputed));
      body.appendChild(row);
    });
    table.appendChild(body);
    var wrap = el("div", "tablewrap");
    wrap.appendChild(table);
    box.appendChild(wrap);

    box.appendChild(el("p", "note", earnings.indicativeBasis));
  }

  /* ---------- the day close ---------- */

  function runClose() {
    var day = byId("close-day").value || state.today;
    byId("close-export").setAttribute("href", "api/day-close.csv?day=" + encodeURIComponent(day));
    api("GET", "api/day-close?day=" + encodeURIComponent(day)).then(drawClose).catch(fail);
  }

  byId("close-run").addEventListener("click", runClose);

  function countedRow(label, has, counted, derived, variance, status, basis) {
    var card = el("div", "bal " + (has ? (variance === 0 ? "cash" : "cash neg") : "cash neg"));
    card.appendChild(el("div", "l", label));
    card.appendChild(el("div", "n", has ? rupees(variance) : "not counted"));
    card.appendChild(el("div", "d", has
      ? ("counted " + rupees(counted) + " against " + rupees(derived) + " in this log — " + status)
      : basis));
    return card;
  }

  function drawClose(close) {
    var box = byId("close-body");
    clear(box);

    var verdict = el("div", "verdict " + (close.cleanTally ? "clean" : "draft"));
    verdict.appendChild(el("div", "stamp", close.cleanTally ? "clean tally" : "draft — not a tally"));
    verdict.appendChild(el("h3", null, close.verdict));
    if ((close.blockers || []).length) {
      var list = el("ul", "blockers");
      close.blockers.forEach(function (blocker) { list.appendChild(el("li", null, blocker)); });
      verdict.appendChild(list);
    }
    box.appendChild(verdict);

    var strip = el("div", "balances");
    strip.appendChild(balanceCard("cash", "Drawer, by this log", close.closingCashPaise, close.cashBasis));
    strip.appendChild(balanceCard("float", "E-value float, by this log", close.closingFloatPaise, close.floatBasis));
    box.appendChild(strip);

    var counts = el("div", "balances");
    counts.appendChild(countedRow("Cash: counted minus log", close.hasCashCount, close.countedCashPaise,
      close.closingCashPaise, close.cashVariancePaise, close.cashStatus,
      "No physical cash count was recorded for this day. That makes the day UNCOUNTED — not balanced."));
    counts.appendChild(countedRow("Float: portal minus log", close.hasFloatCount, close.countedFloatPaise,
      close.closingFloatPaise, close.floatVariancePaise, close.floatStatus,
      "No float balance was recorded for this day. The wallet side is unverified, not agreed."));
    box.appendChild(counts);

    var facts = el("div", "balances");
    facts.appendChild(balanceCard("float sub-bal", "Unconfirmed on this day", close.pendingFloatPaise,
      close.pendingCount + " transaction(s) this tool cannot check for you."));
    facts.appendChild(balanceCard("cash sub-bal", "Commission earned on this day", close.earnings.netPaise,
      close.earnings.basis));
    if (close.reversalCashGapPaise) {
      facts.appendChild(balanceCard("cash sub-bal neg", "Cash a reversal never put back", -close.reversalCashGapPaise,
        close.reversedCount + " reversed transaction(s) on this day."));
    }
    box.appendChild(facts);
  }

  /* ---------- rates and settings ---------- */

  function drawRates() {
    var box = byId("rates-list");
    clear(box);
    state.services.forEach(function (service) {
      var rate = rateFor(service.kind);
      var card = el("div", "ratecard " + (!rate ? "unset" : (rate.confirmed ? "confirmed" : "unconfirmed")));
      var top = el("div", "top");
      top.appendChild(el("span", "name", service.label));
      top.appendChild(!rate
        ? el("span", "chip red", "no rate set")
        : el("span", rate.confirmed ? "chip green" : "chip amber", rate.confirmed ? "confirmed" : "not confirmed"));
      card.appendChild(top);

      if (!rate) {
        card.appendChild(el("div", "src", "Nothing is seeded. A transaction recorded for this service now will carry no commission figure, and this tool will not back-fill one."));
      } else {
        var detail = [];
        if (rate.bands && rate.bands.length) {
          rate.bands.forEach(function (band) {
            detail.push((band.toPaise ? rupees(band.fromPaise) + "–" + rupees(band.toPaise) : rupees(band.fromPaise) + " and above") +
              " → " + (band.flatPaise ? rupees(band.flatPaise) : "") + (band.flatPaise && band.bps ? " + " : "") + (band.bps ? percent(band.bps) : ""));
          });
        } else {
          detail.push((rate.flatPaise ? rupees(rate.flatPaise) + " flat" : "") +
            (rate.flatPaise && rate.bps ? " + " : "") + (rate.bps ? percent(rate.bps) + " of the amount" : ""));
        }
        if (rate.minPaise) detail.push("floor " + rupees(rate.minPaise));
        if (rate.maxPaise) detail.push("cap " + rupees(rate.maxPaise));
        card.appendChild(el("div", "detail", detail.join(" · ")));
        card.appendChild(el("div", "src", (rate.source || "no source noted") + (rate.effectiveFrom ? " · effective from " + rate.effectiveFrom : "")));
      }
      box.appendChild(card);
    });

    var gst = state.rates.gst || {};
    var card = el("div", "ratecard " + (!gst.mode ? "unset" : (gst.confirmed ? "confirmed" : "unconfirmed")));
    var top = el("div", "top");
    top.appendChild(el("span", "name", "GST netting"));
    top.appendChild(!gst.mode
      ? el("span", "chip red", "not set")
      : el("span", gst.confirmed ? "chip green" : "chip amber", gst.confirmed ? "confirmed" : "not confirmed"));
    card.appendChild(top);
    card.appendChild(el("div", "detail", gst.mode
      ? percent(gst.bps) + " · " + (gst.mode === "inclusive" ? "already inside the commission credited" : "charged on top of the commission")
      : "No GST rate and no treatment are set. Check the rules that currently apply to you — this tool asserts neither."));
    if (gst.source) card.appendChild(el("div", "src", gst.source));
    box.appendChild(card);
  }

  function fillServiceSelect() {
    var select = byId("r-service");
    clear(select);
    state.services.forEach(function (service) {
      var option = document.createElement("option");
      option.value = service.kind;
      option.textContent = service.label;
      select.appendChild(option);
    });
  }

  function drawBands() {
    var box = byId("bands");
    clear(box);
    bands.forEach(function (band, index) {
      var row = el("div", "bandrow");
      [["From, rupees", "fromRupees"], ["To, rupees (blank = no limit)", "toRupees"],
       ["Flat, rupees", "flatRupees"], ["Percentage", "pctText"]].forEach(function (pair) {
        var field = el("div", "field");
        var label = el("label", null, pair[0]);
        field.appendChild(label);
        var wrap = el("div", "inp");
        var input = document.createElement("input");
        input.type = "text";
        input.inputMode = "decimal";
        input.value = band[pair[1]] || "";
        input.addEventListener("input", function () { band[pair[1]] = input.value; });
        wrap.appendChild(input);
        field.appendChild(wrap);
        row.appendChild(field);
      });
      var remove = el("button", null, "Remove");
      remove.type = "button";
      remove.addEventListener("click", function () { bands.splice(index, 1); drawBands(); });
      row.appendChild(remove);
      box.appendChild(row);
    });
  }

  byId("band-add").addEventListener("click", function () {
    bands.push({ fromRupees: "", toRupees: "", flatRupees: "", pctText: "" });
    drawBands();
  });

  byId("r-service").addEventListener("change", function () {
    var rate = rateFor(byId("r-service").value);
    byId("r-flat").value = rate && rate.flatPaise ? (rate.flatPaise / 100).toFixed(2) : "";
    byId("r-pct").value = rate && rate.bps ? (rate.bps / 100).toFixed(2) : "";
    byId("r-min").value = rate && rate.minPaise ? (rate.minPaise / 100).toFixed(2) : "";
    byId("r-max").value = rate && rate.maxPaise ? (rate.maxPaise / 100).toFixed(2) : "";
    byId("r-source").value = (rate && rate.source) || "";
    byId("r-from").value = (rate && rate.effectiveFrom) || "";
    byId("r-confirmed").checked = !!(rate && rate.confirmed);
    bands = [];
    if (rate && rate.bands) {
      rate.bands.forEach(function (band) {
        bands.push({
          fromRupees: (band.fromPaise / 100).toFixed(2),
          toRupees: band.toPaise ? (band.toPaise / 100).toFixed(2) : "",
          flatRupees: band.flatPaise ? (band.flatPaise / 100).toFixed(2) : "",
          pctText: band.bps ? (band.bps / 100).toFixed(2) : ""
        });
      });
    }
    drawBands();
  });

  byId("rate-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var payload;
    try {
      payload = {
        service: byId("r-service").value,
        flatPaise: toPaise(byId("r-flat").value, "the flat commission"),
        bps: toPaise(byId("r-pct").value, "the percentage"),
        minPaise: toPaise(byId("r-min").value, "the floor"),
        maxPaise: toPaise(byId("r-max").value, "the cap"),
        source: byId("r-source").value.trim(),
        effectiveFrom: byId("r-from").value,
        confirmed: byId("r-confirmed").checked,
        bands: bands.map(function (band) {
          return {
            fromPaise: toPaise(band.fromRupees, "a slab's lower edge"),
            toPaise: toPaise(band.toRupees, "a slab's upper edge"),
            flatPaise: toPaise(band.flatRupees, "a slab's flat figure"),
            bps: toPaise(band.pctText, "a slab's percentage")
          };
        })
      };
    } catch (err) { fail(err); return; }

    api("PUT", "api/rate", payload).then(function () {
      return load().then(function () { flash("Rate saved for " + payload.service + ".", "ok"); });
    }).catch(fail);
  });

  byId("gst-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var payload;
    try {
      payload = {
        gst: {
          bps: toPaise(byId("g-rate").value, "the GST rate"),
          mode: byId("g-mode").value,
          source: byId("g-source").value.trim(),
          confirmed: byId("g-confirmed").checked
        }
      };
    } catch (err) { fail(err); return; }
    api("PUT", "api/settings", payload).then(function () {
      return load().then(function () { flash("GST setting saved.", "ok"); });
    }).catch(fail);
  });

  byId("settings-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var payload;
    try {
      payload = {
        settings: {
          agentLabel: byId("s-label").value.trim(),
          floatFloorPaise: toPaise(byId("s-floor").value, "the float floor")
        }
      };
    } catch (err) { fail(err); return; }
    api("PUT", "api/settings", payload).then(function () {
      return load().then(function () { flash("Saved.", "ok"); });
    }).catch(fail);
  });

  /* ---------- load ---------- */

  function load() {
    return api("GET", "api/state").then(function (payload) {
      var firstLoad = state === null;
      state = payload;
      byId("data-file").textContent = payload.dataFile;
      byId("data-file").title = "Your till is stored in " + payload.dataFile;

      if (firstLoad) {
        fillKindSelect();
        fillServiceSelect();
        byId("e-day").value = payload.today;
        byId("close-day").value = payload.today;
        byId("earn-from").value = payload.today;
        byId("earn-to").value = payload.today;
        byId("g-mode").value = (payload.rates.gst && payload.rates.gst.mode) || "";
        byId("g-rate").value = payload.rates.gst && payload.rates.gst.bps ? (payload.rates.gst.bps / 100).toFixed(2) : "";
        byId("g-source").value = (payload.rates.gst && payload.rates.gst.source) || "";
        byId("g-confirmed").checked = !!(payload.rates.gst && payload.rates.gst.confirmed);
        byId("s-label").value = payload.settings.agentLabel || "";
        byId("s-floor").value = payload.settings.floatFloorPaise ? (payload.settings.floatFloorPaise / 100).toFixed(2) : "";
      }

      drawTill();
      drawLedger();
      drawRates();
      fillRefSelect();
      syncForm();
    });
  }

  load().catch(fail);
})();
