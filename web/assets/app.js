/* Packing Credit & Interest Subvention Tracker — the local interface.
 *
 * Every rule lives in the Go package behind /api. This file reads the answers
 * and draws them; it works nothing out itself. Everything is built with
 * createElement and textContent, never innerHTML. */
(function () {
  "use strict";

  function byId(id) { return document.getElementById(id); }
  function el(tag, className, text) {
    var n = document.createElement(tag);
    if (className) n.className = className;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }
  function opt(value, label) { var o = el("option", null, label); o.value = value; return o; }

  function flash(msg, level) {
    var box = byId("flash");
    box.textContent = msg || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !msg;
  }

  function api(method, path, body) {
    var o = { method: method, headers: {} };
    if (body !== undefined) { o.headers["Content-Type"] = "application/json"; o.body = JSON.stringify(body); }
    return fetch(path, o).then(function (r) {
      return r.json().then(function (p) {
        if (!r.ok) { var e = new Error((p && p.error) || ("the tool returned " + r.status)); e.status = r.status; e.payload = p; throw e; }
        return p;
      });
    });
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  /* Formatting only: minor units to "INR 1,23,456.78". */
  function group(n) {
    var s = String(n);
    if (s.length <= 3) return s;
    var head = s.slice(0, -3), tail = s.slice(-3), parts = [];
    while (head.length > 2) { parts.unshift(head.slice(-2)); head = head.slice(0, -2); }
    if (head) parts.unshift(head);
    return parts.join(",") + "," + tail;
  }
  function money(minor, cur) {
    var neg = minor < 0; if (neg) minor = -minor;
    var p = String(minor % 100); if (p.length < 2) p = "0" + p;
    return (neg ? "-" : "") + (cur || "INR") + " " + group(Math.floor(minor / 100)) + "." + p;
  }
  function plain(minor) { var p = String(minor % 100); if (p.length < 2) p = "0" + p; return Math.floor(minor / 100) + "." + p; }
  function pct(bp) { return (bp % 100 === 0 ? String(bp / 100) : (bp / 100).toFixed(2).replace(/0$/, "")) ; }
  function fy(y) { return y + "-" + String((y + 1) % 100).padStart(2, "0"); }

  var state = null, position = null, claim = null;
  var asofTouched = false, form = "order", correcting = null, pending = null, voiding = 0;

  function asOf() { return byId("asof").value || state.today; }

  function td(tr, label, text, cls) { var c = el("td", cls, text); c.setAttribute("data-label", label); tr.appendChild(c); return c; }

  /* ---------- load ---------- */

  function load() {
    return api("GET", "api/state").then(function (s) {
      state = s;
      if (!asofTouched) byId("asof").value = s.today;
      byId("data-file").textContent = s.dataFile;
      byId("data-file-full").textContent = s.dataFile;
      return Promise.all([api("GET", "api/position?asOf=" + encodeURIComponent(asOf())), api("GET", "api/claim?asOf=" + encodeURIComponent(asOf()))]);
    }).then(function (r) {
      position = r[0]; claim = r[1];
      renderPosition(); renderClaim(); renderLog(); renderSettings(); renderFormChoices();
      byId("draft-line").textContent = claim.draft ? "Subvention figures are DRAFT: the reasons are listed under Subvention claim." : "";
    }).catch(fail);
  }

  /* ---------- position ---------- */

  var statusText = { liquidated: "Repaid", "liquidated-late": "Repaid late", overdue: "Overdue", "due-soon": "Due soon", running: "Running" };
  var statusCls = { liquidated: "green", "liquidated-late": "amber", overdue: "red", "due-soon": "amber", running: "grey" };

  function renderPosition() {
    var w = byId("warnings"); clear(w);
    if (!position.warnings.length) {
      w.appendChild(el("p", "allclear", position.drawings.length ? "Nothing overdue, over drawing power or left unmatched on " + position.asOf + " — from what is recorded here, and nothing else." : "Nothing is recorded yet, so there is nothing to check."));
    }
    position.warnings.forEach(function (x) { w.appendChild(el("p", "warnline " + x.level, x.text)); });

    var tb = byId("drawings-table").querySelector("tbody"); clear(tb);
    position.drawings.forEach(function (d) {
      var tr = el("tr");
      td(tr, "#", d.root);
      var s = td(tr, "Status", ""); s.appendChild(el("span", "chip " + statusCls[d.status], statusText[d.status] + (d.status === "overdue" ? " " + (-d.daysToDue) + " d" : d.status === "due-soon" || d.status === "running" ? " · " + d.daysToDue + " d left" : "")));
      td(tr, "Order", d.orderRef);
      td(tr, "Account", d.accountLabel + " (" + d.stage + ")");
      td(tr, "Disbursed", d.drawing.date);
      td(tr, "Amount", money(d.drawing.amountMinor, d.drawing.currency), "num");
      var due = td(tr, "Due", d.due);
      d.notes.forEach(function (n) { due.appendChild(el("span", "sub2", n)); });
      td(tr, "Outstanding", money(d.outstandingMinor, d.drawing.currency), "num");
      td(tr, "Repaid by", d.applications.map(function (a) { return "#" + a.liquidation + " " + money(a.amountMinor, d.drawing.currency) + " on " + a.date; }).join("; ") || "—");
      tb.appendChild(tr);
    });
    byId("drawings-empty").hidden = position.drawings.length > 0;

    tb = byId("orders-table").querySelector("tbody"); clear(tb);
    position.orders.forEach(function (o) {
      var tr = el("tr", o.over ? "gone" : "");
      td(tr, "Order", o.order.ref + " · " + money(o.order.valueMinor, o.order.currency));
      td(tr, "HS", o.order.hs);
      td(tr, "Drawing power", o.basis);
      td(tr, "Drawn (INR)", money(o.drawnInrMinor), "num");
      td(tr, "Headroom (INR)", money(o.headroomInrMinor), "num" + (o.over ? " neg" : ""));
      tb.appendChild(tr);
    });

    tb = byId("liq-table").querySelector("tbody"); clear(tb);
    position.liquidations.forEach(function (l) {
      var tr = el("tr", l.appliedMinor === 0 ? "gone" : "");
      td(tr, "#", l.root);
      td(tr, "Date", l.liquidation.date);
      td(tr, "Order", l.orderRef + " (" + l.liquidation.stage + "-shipment)");
      td(tr, "Kind", state.liquidationKinds[l.liquidation.kind]);
      var ref = td(tr, "Reference", l.liquidation.ref || "—");
      l.notes.forEach(function (n) { ref.appendChild(el("span", "sub2", n)); });
      td(tr, "Amount", money(l.liquidation.amountMinor, l.liquidation.currency), "num");
      td(tr, "Applied", money(l.appliedMinor, l.liquidation.currency), "num");
      td(tr, "Not applied", money(l.surplusMinor, l.liquidation.currency), "num" + (l.surplusMinor ? " neg" : ""));
      tb.appendChild(tr);
    });
  }

  /* ---------- claim ---------- */

  function renderClaim() {
    var st = byId("claim-stamp"); clear(st);
    var box = el("div", claim.draft ? "stamp draft" : "stamp");
    box.appendChild(el("p", "v", claim.draft ? "DRAFT — not for a claim" : "Working sheet as of " + claim.asOf));
    if (claim.draft) {
      var ul = el("ul");
      claim.draftReasons.forEach(function (r) { ul.appendChild(el("li", null, r)); });
      box.appendChild(ul);
    }
    box.appendChild(el("p", "sub", "This is this tool's own layout, not the RBI or DGFT claim format. Your bank passes the subvention on upfront and claims it from RBI. Use this to check what it passed on."));
    st.appendChild(box);

    var ys = byId("claim-years"); clear(ys);
    if (!claim.years.length) ys.appendChild(el("p", "empty", "No subvention is counted on " + claim.asOf + ". Each drawing below says why."));
    claim.years.forEach(function (y) {
      var c = el("div", "result-primary");
      c.appendChild(el("div", "k", "FY " + y.label + " · within the cap"));
      c.appendChild(el("div", "v", money(y.claimableMinor)));
      c.appendChild(el("div", "sub", "Accrued " + money(y.accruedMinor) + " against a cap of " + money(y.capMinor) + " per exporter (IEC)."));
      if (y.overCapMinor > 0) c.appendChild(el("div", "sub neg", "Cap reached on " + y.capReachedOn + ": " + money(y.overCapMinor) + " is over it and must not be claimed (or must be surrendered within the same year)."));
      ys.appendChild(c);
    });

    var tb = byId("claim-accounts").querySelector("tbody"); clear(tb);
    claim.accounts.forEach(function (a) {
      var tr = el("tr");
      td(tr, "Month", a.month); td(tr, "Account", a.accountLabel + " · " + a.bank); td(tr, "Stage", a.stage); td(tr, "UIN", a.uin || "—");
      td(tr, "Accrued", money(a.accruedMinor), "num");
      td(tr, "Within cap", money(a.claimableMinor), "num");
      tb.appendChild(tr);
    });

    var ds = byId("claim-drawings"); clear(ds);
    claim.drawings.forEach(function (d) {
      var card = el("div", "dclaim" + (d.counted ? "" : " out"));
      card.appendChild(el("h4", null, "#" + d.root + " · " + d.orderRef + " · " + money(d.amountMinor, d.currency) + " drawn " + d.date + " · due " + d.due));
      if (!d.counted) {
        card.appendChild(el("p", "why", "Not counted:"));
        var ul = el("ul"); d.notCounted.forEach(function (r) { ul.appendChild(el("li", null, r)); }); card.appendChild(ul);
      } else {
        card.appendChild(el("p", null, d.daysCounted + " days counted · accrued " + money(d.accruedMinor) + " · within cap " + money(d.claimableMinor)));
        if (d.excluded.length) {
          var u2 = el("ul"); d.excluded.forEach(function (x) { u2.appendChild(el("li", null, x.days + " days not counted: " + x.reason)); }); card.appendChild(u2);
        }
        claim.lines.filter(function (l) { return l.drawing === d.root; }).forEach(function (l) {
          card.appendChild(el("p", "line", l.month + ": " + l.days + " days at " + l.rates + " = " + (l.underOnePaisa ? "under one paisa (rounds to INR 0.00)" : money(l.accruedMinor)) + (l.claimableMinor !== l.accruedMinor ? ", within cap " + money(l.claimableMinor) : "")));
        });
      }
      d.notes.forEach(function (n) { card.appendChild(el("p", "why", n)); });
      ds.appendChild(card);
    });
    if (!claim.drawings.length) ds.appendChild(el("p", "empty", "No drawings recorded on or before " + claim.asOf + "."));

    var b = byId("claim-basis"); clear(b);
    claim.basis.forEach(function (x) { b.appendChild(el("li", null, x)); });
    byId("claim-csv").setAttribute("href", "api/claim.csv?asOf=" + encodeURIComponent(asOf()));
  }

  /* ---------- record ---------- */

  function renderFormChoices() {
    var orders = [];
    var live = liveEntries();
    Object.keys(live).forEach(function (k) { if (live[k].kind === "order") orders.push(live[k]); });
    ["d-order", "l-order"].forEach(function (id) {
      var s = byId(id), keep = s.value; clear(s);
      s.appendChild(opt("", orders.length ? "Choose an order" : "Record an order first"));
      orders.forEach(function (e) { s.appendChild(opt(String(e.supersedes || e.seq), e.order.ref + " (" + e.order.currency + ")")); });
      s.value = keep;
    });
    var a = byId("d-account"), keepA = a.value; clear(a);
    a.appendChild(opt("", state.book.settings.accounts.length ? "Choose an account" : "Add an account under Settings first"));
    state.book.settings.accounts.forEach(function (x) { a.appendChild(opt(x.id, x.label + " · " + x.bank + " (" + x.stage + "-shipment)")); });
    a.value = keepA;
    var k = byId("l-kind");
    if (!k.options.length) { k.appendChild(opt("", "Choose where it came from")); ["proceeds", "bill", "other"].forEach(function (key) { k.appendChild(opt(key, state.liquidationKinds[key])); }); }
    drawingCurrencies(); liquidationTargets();
  }

  function liveEntries() {
    var live = {}, voided = {};
    state.book.entries.forEach(function (e) {
      if (e.kind === "void") { voided[e.supersedes] = true; delete live[e.supersedes]; return; }
      var root = e.supersedes || e.seq;
      if (!voided[root]) live[root] = e;
    });
    return live;
  }

  function orderOf(root) { var e = liveEntries()[root]; return e && e.order; }

  function drawingCurrencies() {
    var s = byId("d-currency"), keep = s.value, o = orderOf(byId("d-order").value);
    clear(s); s.appendChild(opt("INR", "INR (rupee packing credit)"));
    if (o && o.currency !== "INR") s.appendChild(opt(o.currency, o.currency + " (PCFC)"));
    s.value = keep && Array.prototype.some.call(s.options, function (x) { return x.value === keep; }) ? keep : "INR";
    byId("d-inr-field").hidden = s.value === "INR";
  }

  function liquidationTargets() {
    var s = byId("l-target"), keep = s.value, root = byId("l-order").value; clear(s);
    s.appendChild(opt("", "No preference: oldest first"));
    var live = liveEntries();
    Object.keys(live).forEach(function (k) {
      var e = live[k];
      if (e.kind === "drawing" && String(e.drawing.order) === root) s.appendChild(opt(k, "#" + k + " · " + money(e.drawing.amountMinor, e.drawing.currency) + " drawn " + e.drawing.date));
    });
    s.value = keep;
  }

  function showForm(name) {
    form = name;
    document.querySelectorAll("[data-form]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-form") === name)); });
    ["order", "drawing", "liquidation"].forEach(function (n) { byId("form-" + n).hidden = n !== name; });
    byId("consequences").hidden = true;
  }

  function stopCorrecting() { correcting = null; byId("correcting").hidden = true; byId("c-reason").value = ""; }

  function payload(kind) {
    var p = { kind: kind, supersedes: correcting && correcting.kind === kind ? correcting.root : 0, reason: correcting ? byId("c-reason").value : "" };
    if (kind === "order") p.order = { ref: byId("o-ref").value, buyer: byId("o-buyer").value, lcRef: byId("o-lc").value, date: byId("o-date").value, currency: byId("o-currency").value, value: byId("o-value").value, dpValueINR: byId("o-dp").value, margin: byId("o-margin").value, hs: byId("o-hs").value };
    if (kind === "drawing") p.drawing = { order: Number(byId("d-order").value) || 0, account: byId("d-account").value, date: byId("d-date").value, currency: byId("d-currency").value, amount: byId("d-amount").value, inrEquivalent: byId("d-currency").value === "INR" ? "" : byId("d-inr").value, periodDays: byId("d-period").value, enhanced: byId("d-enhanced").checked, bankRef: byId("d-ref").value };
    if (kind === "liquidation") p.liquidation = { order: Number(byId("l-order").value) || 0, date: byId("l-date").value, stage: byId("l-stage").value, currency: byId("l-currency").value, amount: byId("l-amount").value, kind: byId("l-kind").value, ref: byId("l-ref").value, target: Number(byId("l-target").value) || 0 };
    return p;
  }

  function submit(p) {
    pending = p;
    return api("POST", "api/entry", p).then(function (r) {
      byId("consequences").hidden = true;
      if (byId("form-" + p.kind)) byId("form-" + p.kind).reset();
      stopCorrecting(); drawingCurrencies();
      var notes = (r.warnings || []).map(function (w) { return w.text; }).join(" ");
      flash("Saved as entry #" + r.entry.seq + "." + (notes ? " Note: " + notes : ""), notes ? "bad" : "ok");
      return load();
    }).catch(function (err) {
      if (err.status === 409 && err.payload && err.payload.consequences) return showConsequences(err.payload);
      fail(err);
    });
  }

  function showConsequences(p) {
    var box = byId("consequences"); clear(box); box.hidden = false;
    box.appendChild(el("p", "v", p.error));
    var ul = el("ul"); p.consequences.forEach(function (w) { ul.appendChild(el("li", w.level, w.text)); }); box.appendChild(ul);
    var row = el("div", "btnrow");
    var yes = el("button", "btn primary", "Save it anyway"); yes.type = "button";
    yes.addEventListener("click", function () { var q = pending; q.confirm = true; submit(q); });
    var no = el("button", "btn ghost", "Go back and change it"); no.type = "button";
    no.addEventListener("click", function () { box.hidden = true; });
    row.appendChild(yes); row.appendChild(no); box.appendChild(row);
    flash("Not saved yet: check the warnings below.", "bad");
  }

  function major(minor) { return minor ? plain(minor) : ""; }

  function startCorrecting(root) {
    var e = liveEntries()[root];
    correcting = { kind: e.kind, root: Number(root) };
    byId("correcting-what").textContent = "Correcting entry #" + root + " (" + e.kind + "). Change what is wrong and save.";
    byId("correcting").hidden = false;
    showTab("record"); showForm(e.kind);
    if (e.order) { var o = e.order; byId("o-ref").value = o.ref; byId("o-buyer").value = o.buyer; byId("o-lc").value = o.lcRef; byId("o-date").value = o.date; byId("o-currency").value = o.currency; byId("o-value").value = major(o.valueMinor); byId("o-dp").value = o.currency === "INR" ? "" : major(o.dpValueInrMinor); byId("o-margin").value = pct(o.marginBp); byId("o-hs").value = o.hs; }
    if (e.drawing) { var d = e.drawing; byId("d-order").value = String(d.order); drawingCurrencies(); byId("d-account").value = d.account; byId("d-date").value = d.date; byId("d-currency").value = d.currency; drawingCurrencies(); byId("d-amount").value = major(d.amountMinor); byId("d-inr").value = d.currency === "INR" ? "" : major(d.inrEquivalentMinor); byId("d-period").value = d.periodDays; byId("d-enhanced").checked = d.enhanced; byId("d-ref").value = d.bankRef; }
    if (e.liquidation) { var l = e.liquidation; byId("l-order").value = String(l.order); liquidationTargets(); byId("l-date").value = l.date; byId("l-stage").value = l.stage; byId("l-currency").value = l.currency; byId("l-amount").value = major(l.amountMinor); byId("l-kind").value = l.kind; byId("l-ref").value = l.ref; byId("l-target").value = l.target ? String(l.target) : ""; }
    byId("c-reason").focus();
  }

  /* ---------- log ---------- */

  function describe(e) {
    if (e.order) return e.order.ref + " · " + money(e.order.valueMinor, e.order.currency) + " · HS " + e.order.hs + " · margin " + pct(e.order.marginBp) + "% · dated " + e.order.date;
    if (e.drawing) return "Order #" + e.drawing.order + " · " + money(e.drawing.amountMinor, e.drawing.currency) + " on " + e.drawing.date + " for " + e.drawing.periodDays + " days" + (e.drawing.enhanced ? " (enhanced)" : "");
    if (e.liquidation) return "Order #" + e.liquidation.order + " · " + money(e.liquidation.amountMinor, e.liquidation.currency) + " on " + e.liquidation.date + " · " + e.liquidation.kind + " · " + (e.liquidation.ref || "no reference");
    return "Withdraws entry #" + e.supersedes;
  }

  function renderLog() {
    var tb = byId("log-table").querySelector("tbody"); clear(tb);
    var live = liveEntries(), latest = {}, voidedBy = {};
    state.book.entries.forEach(function (e) { if (e.kind === "void") voidedBy[e.supersedes] = e.seq; else latest[e.supersedes || e.seq] = e.seq; });
    state.book.entries.forEach(function (e) {
      var root = e.supersedes || e.seq, tr = el("tr");
      var gone = e.kind !== "void" && (latest[root] !== e.seq || voidedBy[root]);
      if (gone) tr.className = "struck";
      td(tr, "#", e.seq); td(tr, "Saved", e.recordedAt.replace("T", " ").replace("Z", " UTC")); td(tr, "Kind", e.kind);
      var w = td(tr, "What", describe(e));
      if (e.reason) w.appendChild(el("span", "sub2", "Reason: " + e.reason));
      var s = e.kind === "void" ? "void of #" + e.supersedes : voidedBy[root] ? "voided by #" + voidedBy[root] : latest[root] !== e.seq ? "superseded by #" + latest[root] : e.supersedes ? "correction of #" + e.supersedes + " · current" : "current";
      td(tr, "State", s);
      var acts = td(tr, "Actions", "", "acts");
      if (!gone && e.kind !== "void" && live[root]) {
        var c = el("button", null, "Correct"); c.type = "button"; c.addEventListener("click", function () { startCorrecting(root); }); acts.appendChild(c);
        var v = el("button", "danger", "Void"); v.type = "button"; v.addEventListener("click", function () { voiding = root; byId("void-what").textContent = "Void entry #" + root + "? It stays in the log, marked withdrawn."; byId("void-form").hidden = false; byId("v-reason").focus(); }); acts.appendChild(v);
      }
      tb.appendChild(tr);
    });
    byId("log-empty").hidden = state.book.entries.length > 0;
  }

  /* ---------- settings ---------- */

  function renderSettings() {
    var s = state.book.settings, r = s.rules;
    byId("s-name").value = s.exporterName; byId("s-msme").checked = s.msmeAttested;
    var al = byId("accounts-list"); clear(al);
    s.accounts.forEach(function (a) {
      var row = el("div", "item");
      row.appendChild(el("span", null, a.id + " · " + a.label + " · " + a.bank + " · " + (a.stage === "pre" ? "packing credit" : "post-shipment")));
      var b = el("button", null, "Edit"); b.type = "button";
      b.addEventListener("click", function () { byId("a-id").value = a.id; byId("a-label").value = a.label; byId("a-bank").value = a.bank; byId("a-stage").value = a.stage; byId("a-label").focus(); });
      row.appendChild(b); al.appendChild(row);
    });
    if (!s.accounts.length) al.appendChild(el("p", "empty", "No accounts yet."));
    var ua = byId("u-account"), keep = ua.value; clear(ua);
    ua.appendChild(opt("", "Choose an account"));
    s.accounts.forEach(function (a) { ua.appendChild(opt(a.id, a.label + " (" + a.stage + ")")); }); ua.value = keep;
    var uf = byId("u-fy"), keepF = uf.value; clear(uf);
    var nowFY = Number(state.today.slice(0, 4)) - (Number(state.today.slice(5, 7)) < 4 ? 1 : 0);
    for (var y = 2025; y <= nowFY; y++) uf.appendChild(opt(String(y), "FY " + fy(y)));
    uf.value = keepF || String(nowFY);
    var ul = byId("uins-list"); clear(ul);
    s.uins.forEach(function (u) {
      var a = s.accounts.filter(function (x) { return x.id === u.account; })[0];
      ul.appendChild(el("div", "item", "FY " + fy(u.fy) + " · " + (a ? a.label : u.account) + " · " + u.uin + " · generated " + u.generatedOn));
    });
    if (!s.uins.length) ul.appendChild(el("p", "empty", "No UINs recorded: no subvention is counted until one is."));

    var rt = byId("rates"); clear(rt);
    r.rates.forEach(function (row, i) { rt.appendChild(rateRow(row, i)); });
    byId("r-cap").value = group(Math.floor(r.capMinor / 100)) + (r.capMinor % 100 ? "." + String(r.capMinor % 100).padStart(2, "0") : "");
    byId("r-capok").checked = r.capConfirmed; byId("r-capsrc").textContent = r.capSource;
    byId("r-uinwin").value = r.uinWindowDays; byId("r-uinfirst").value = r.uinFirstYearDeadline; byId("r-uinok").checked = r.uinConfirmed; byId("r-uinsrc").textContent = r.uinSource;
    byId("r-enh").value = r.enhancedDays; byId("r-enhlast").value = r.enhancedLastDisbursal; byId("r-enhok").checked = r.enhancedConfirmed; byId("r-enhsrc").textContent = r.enhancedSource;
    byId("r-ordmax").value = r.ordinaryMaxDays || ""; byId("r-warn").value = r.warnDays; byId("r-pastdue").checked = r.countPastDue;
    var h = s.hsList;
    byId("hs-status").textContent = h.codes.length ? "Loaded: " + h.codes.length + " codes — " + h.source + ", " + h.version + "." : "No list loaded. Until one is, no drawing's subvention is counted.";
    byId("hs-status").className = h.codes.length ? "hint" : "hint warnline bad";
    var hi = byId("history"); clear(hi);
    state.book.settingsHistory.slice().reverse().forEach(function (c) { hi.appendChild(el("li", null, c.recordedAt.replace("T", " ").replace("Z", " UTC") + " — " + c.changes.join("; "))); });
    if (!state.book.settingsHistory.length) hi.appendChild(el("li", null, "No changes yet."));
  }

  function rateRow(row, i) {
    var box = el("div", "raterow");
    function f(label, type, value, cls) {
      var w = el("div", "field " + (cls || "")), id = "rr-" + cls + "-" + i;
      var l = el("label", null, label); l.setAttribute("for", id); w.appendChild(l);
      var d = el("div", "inp"), inp = el("input"); inp.type = type; inp.id = id; inp.value = value; inp.setAttribute("data-k", cls); d.appendChild(inp); w.appendChild(d);
      return w;
    }
    var g = el("div", "row3");
    g.appendChild(f("Rate from", "date", row.from, "from"));
    g.appendChild(f("Until (empty = open)", "date", row.to, "to"));
    g.appendChild(f("Subvention rate, % a year", "text", row.bp ? pct(row.bp) : "", "rate"));
    box.appendChild(g);
    var c = el("label", "chk"), cb = el("input"); cb.type = "checkbox"; cb.checked = row.confirmed; cb.setAttribute("data-k", "confirmed"); cb.id = "rr-ok-" + i; c.setAttribute("for", cb.id);
    c.appendChild(cb); c.appendChild(document.createTextNode(" Checked against the current notification"));
    box.appendChild(c);
    var src = el("p", "src", row.source || "typed in by you"); src.setAttribute("data-src", row.source || ""); box.appendChild(src);
    return box;
  }

  function saveSettings() {
    var rates = [];
    byId("rates").querySelectorAll(".raterow").forEach(function (box) {
      function v(k) { return box.querySelector('[data-k="' + k + '"]'); }
      rates.push({ from: v("from").value, to: v("to").value, rate: v("rate").value, confirmed: v("confirmed").checked, source: box.querySelector(".src").getAttribute("data-src") });
    });
    var body = { exporterName: byId("s-name").value, msmeAttested: byId("s-msme").checked, rates: rates,
      cap: byId("r-cap").value, capConfirmed: byId("r-capok").checked,
      uinWindowDays: byId("r-uinwin").value, uinFirstYearDeadline: byId("r-uinfirst").value, uinConfirmed: byId("r-uinok").checked,
      enhancedDays: byId("r-enh").value, enhancedLastDisbursal: byId("r-enhlast").value, enhancedConfirmed: byId("r-enhok").checked,
      ordinaryMaxDays: byId("r-ordmax").value, countPastDue: byId("r-pastdue").checked, warnDays: byId("r-warn").value };
    api("PUT", "api/settings", body).then(function (st) {
      var r = st.book.settings.rules; // the server clears the tick on a changed figure: say so only when it did
      var lost = (body.capConfirmed && !r.capConfirmed) || (body.uinConfirmed && !r.uinConfirmed) || (body.enhancedConfirmed && !r.enhancedConfirmed) ||
        rates.some(function (x, i) { return x.confirmed && !(r.rates[i] && r.rates[i].confirmed); });
      flash(lost ? "Settings saved. A figure you changed has lost its tick: check it and tick it again." : "Settings saved.", "ok"); return load();
    }).catch(fail);
  }

  /* ---------- wiring ---------- */

  function showTab(name) {
    document.querySelectorAll("[data-tab]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-tab") === name)); });
    document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + name; });
  }

  document.querySelectorAll("[data-tab]").forEach(function (b) {
    b.addEventListener("click", function () { showTab(b.getAttribute("data-tab")); flash(""); load(); });
  });
  document.querySelectorAll("[data-form]").forEach(function (b) {
    b.addEventListener("click", function () { if (correcting && correcting.kind !== b.getAttribute("data-form")) stopCorrecting(); showForm(b.getAttribute("data-form")); });
  });
  byId("asof").addEventListener("change", function () { asofTouched = !!byId("asof").value; load(); });
  ["order", "drawing", "liquidation"].forEach(function (k) {
    byId("form-" + k).addEventListener("submit", function (ev) { ev.preventDefault(); submit(payload(k)); });
  });
  byId("c-cancel").addEventListener("click", function () { stopCorrecting(); });
  // An amount typed for one order does not carry over to another.
  byId("d-order").addEventListener("change", function () { byId("d-amount").value = ""; byId("d-inr").value = ""; drawingCurrencies(); });
  byId("d-currency").addEventListener("change", function () { byId("d-inr").value = ""; drawingCurrencies(); });
  byId("l-order").addEventListener("change", function () { byId("l-target").value = ""; liquidationTargets(); });
  byId("void-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    submit({ kind: "void", supersedes: voiding, reason: byId("v-reason").value }).then(function () { byId("void-form").hidden = true; byId("v-reason").value = ""; });
  });
  byId("v-cancel").addEventListener("click", function () { byId("void-form").hidden = true; });
  byId("account-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("PUT", "api/account", { id: byId("a-id").value, label: byId("a-label").value, bank: byId("a-bank").value, stage: byId("a-stage").value })
      .then(function () { byId("account-form").reset(); byId("a-id").value = ""; flash("Account saved.", "ok"); return load(); }).catch(fail);
  });
  byId("uin-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("PUT", "api/uin", { account: byId("u-account").value, fy: Number(byId("u-fy").value), uin: byId("u-uin").value, generatedOn: byId("u-date").value })
      .then(function () { byId("u-uin").value = ""; byId("u-date").value = ""; flash("UIN saved.", "ok"); return load(); }).catch(fail);
  });
  byId("rate-add").addEventListener("click", function () { byId("rates").appendChild(rateRow({ from: "", to: "", bp: 0, confirmed: false, source: "" }, byId("rates").children.length)); });
  byId("settings-save").addEventListener("click", saveSettings);
  function hs(body, msg) { api("POST", "api/hslist", body).then(function () { flash(msg, "ok"); return load(); }).catch(fail); }
  byId("hs-dgft").addEventListener("click", function () { hs({ action: "dgft" }, "Loaded the 2 January 2026 DGFT list. Check it for later amendments."); });
  byId("hs-clear").addEventListener("click", function () { hs({ action: "clear" }, "List cleared. No subvention is counted until a list is loaded."); });
  byId("hs-save").addEventListener("click", function () { hs({ action: "codes", codes: byId("hs-codes").value }, "List replaced with your codes."); });
  byId("claim-print").addEventListener("click", function () { window.print(); });

  load();
})();
