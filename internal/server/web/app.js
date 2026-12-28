(() => {
  const $ = (sel) => document.querySelector(sel);
  const DAY = 86400e3;
  const HARNESS = { "command-code": "Command Code", "claude-code": "Claude Code", codex: "Codex" };
  const STATE = {
    running: "Running", working: "Working", waiting: "Needs you", idle: "Your turn",
    finished: "Finished", failed: "Failed", unknown: "Unknown",
  };
  const BASIS = {
    observed: "Its log is being written right now.",
    explicit: "The harness logged this status.",
    inferred: "Status inferred from the last log entry.",
  };
  const RADIUS = { "command-code": 17, "claude-code": 31, codex: 45 };
  const calm = matchMedia("(prefers-reduced-motion: reduce)");

  const filter = { harness: "all", days: 1, search: "", stat: null };
  let snap = null;
  let models = null;
  let open = null; // key of the session in the inspector
  let detail = null;

  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
  const key = (s) => s.harness + ":" + s.id;
  const age = (iso) => Date.now() - new Date(iso);
  const span = (ms) => {
    const m = Math.max(0, Math.floor(ms / 60e3));
    if (m < 1) return "under 1m";
    if (m < 60) return m + "m";
    if (m < 1440) return Math.floor(m / 60) + "h " + (m % 60) + "m";
    return Math.floor(m / 1440) + "d";
  };
  const ago = (iso) => (age(iso) < 60e3 ? "just now" : span(age(iso)) + " ago");
  const when = (iso) => new Date(iso).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
  const num = (n) => new Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 1 }).format(n || 0);

  const isActive = (s) => s.state === "running" || s.state === "working";
  const needsYou = (s) => s.state === "waiting" || (s.state === "failed" && age(s.lastEvent) < DAY);
  const isToday = (iso) => new Date(iso).toDateString() === new Date().toDateString();

  function matches(s) {
    if (filter.harness !== "all" && s.harness !== filter.harness) return false;
    if (filter.stat === "active" && !isActive(s)) return false;
    if (filter.stat === "attention" && !needsYou(s)) return false;
    if (filter.stat === "finished" && !(s.state === "finished" && isToday(s.lastEvent))) return false;
    const hay = [s.title, s.project, s.model, HARNESS[s.harness], s.id].join(" ").toLowerCase();
    return hay.includes(filter.search);
  }

  // Reuses elements by key, so updates never drop focus, hover or scroll.
  function sync(parent, items, tag, className, html) {
    const old = new Map([...parent.children].map((el) => [el.dataset.key, el]));
    items.forEach((s, i) => {
      const k = key(s);
      const el = old.get(k) || Object.assign(document.createElement(tag), { className });
      old.delete(k);
      el.dataset.key = k;
      el.dataset.state = s.state;
      const next = html(s);
      if (el._html !== next) el.innerHTML = el._html = next;
      if (parent.children[i] !== el) parent.insertBefore(el, parent.children[i] || null);
    });
    old.forEach((el) => el.remove());
  }

  const status = (s) =>
    `<span class="status" data-state="${esc(s.state)}">${STATE[s.state] || "Unknown"}</span>`;

  const card = (s) => `
    <span class="card-side">${status(s)}<span class="dim">${esc(span(new Date(s.lastEvent) - new Date(s.started)))} long, ${esc(ago(s.lastEvent))}</span></span>
    <span class="card-main">
      <span class="goal">${esc(s.title)}</span>
      <span class="meta"><span>${esc(HARNESS[s.harness])}</span>${[s.model, s.project, s.gitBranch !== "HEAD" && s.gitBranch]
        .filter(Boolean).map((v) => `<span>${esc(v)}</span>`).join("")}</span>
    </span>
    <span class="card-doing">${esc(s.activity)}${s.subagents ? `<span class="dim">${s.subagents} subagent${s.subagents > 1 ? "s" : ""} running</span>` : ""}</span>`;

  const row = (s) => `
    <td>${status(s)}</td>
    <td class="goal"><button>${esc(s.title)}</button></td>
    <td class="col-harness">${esc(HARNESS[s.harness])}</td>
    <td class="col-project">${esc(s.project || "Unknown")}</td>
    <td class="nowrap">${esc(ago(s.lastEvent))}</td>`;

  function render() {
    if (!snap) return;
    const { counts, sessions } = snap;
    $("#n-active").textContent = counts.active;
    $("#n-attention").textContent = counts.attention;
    $("#n-finished").textContent = counts.finishedToday;
    $("#n-quota").textContent = counts.quotaAtRisk;

    const shown = sessions.filter(matches);
    const now = shown.filter((s) => isActive(s) || needsYou(s));
    const recent = shown.filter((s) => !isActive(s) && !needsYou(s) && age(s.lastEvent) < filter.days * DAY);
    const filtered = filter.stat || filter.search || filter.harness !== "all";

    sync($("#now-list"), now, "button", "card", card);
    sync($("#recent-body"), recent, "tr", "", row);
    $("#recent-table").hidden = !recent.length;
    $("#now-empty").hidden = now.length > 0;
    $("#now-empty").textContent = snap.loading ? "Reading session logs…"
      : filtered ? "Nothing running matches these filters."
      : "Nothing is running. Start an agent in any harness and it shows up here.";
    $("#recent-empty").hidden = recent.length > 0;
    $("#recent-empty").textContent = snap.loading ? "Reading session logs…"
      : filtered ? "No recent session matches these filters."
      : "No sessions in this period. Try a longer one.";

    renderSky(shown);
    const subs = snap.subscriptions.map(subscription).join("");
    if ($("#subs")._html !== subs) $("#subs").innerHTML = $("#subs")._html = subs;
    if (open) refreshInspector();
  }

  // One turn of the disc is 24 hours. "Now" is at the front, older is clockwise.
  function renderSky(sessions) {
    const day = sessions.filter((s) => age(s.lastEvent) < DAY && RADIUS[s.harness]);
    sync($("#dots"), day, "button", "dot", (s) => `<i></i><span>${esc(s.title)}</span>`);
    const last = {};
    const byAge = day.map((s, i) => [s, $("#dots").children[i]]).sort(([a], [b]) => age(a.lastEvent) - age(b.lastEvent));
    byAge.forEach(([s, el]) => {
      let a = Math.PI / 2 + (Math.max(0, age(s.lastEvent)) / DAY) * 2 * Math.PI;
      // Nudge neighbours apart so each stays clickable.
      if (s.harness in last) a = Math.max(a, last[s.harness] + 6 / RADIUS[s.harness]);
      last[s.harness] = a;
      el.tabIndex = -1;
      el.style.left = 50 + RADIUS[s.harness] * Math.cos(a) + "%";
      el.style.top = 50 + RADIUS[s.harness] * Math.sin(a) + "%";
    });
  }

  function subscription(sub) {
    const windows = (sub.windows || []).map((w) => {
      if (w.usedPercent == null) {
        return `<p class="dim">${esc(w.name)}: reset since the last reading</p>`;
      }
      const left = Math.max(0, Math.round(100 - w.usedPercent));
      return `<div class="quota" data-level="${left <= 0 ? "none" : left <= 20 ? "low" : "ok"}">
        <span>${esc(w.name)}</span><span>${left}% left</span>
        <div class="bar"><i style="transform:scaleX(${left / 100})"></i></div>
        <span class="dim">Resets ${esc(when(w.resetsAt))}</span>
      </div>`;
    }).join("");
    const doing = sub.state === "missing" ? "" : sub.active ? `${sub.active} active` : "No agent running";
    return `<section class="sub" data-state="${esc(sub.state)}">
      <h3>${esc(sub.name)}${sub.plan ? ` <span class="dim">${esc(sub.plan)} plan</span>` : ""}</h3>
      ${sub.detail ? `<p class="sub-detail">${esc(sub.detail)}</p>` : ""}
      ${doing ? `<p>${doing}</p>` : ""}
      ${windows}
      ${sub.models ? `<p class="dim">Recently used ${esc(sub.models.join(", "))}</p>` : ""}
      ${sub.readAt ? `<p class="dim">Last known ${esc(ago(sub.readAt))}</p>` : ""}
    </section>`;
  }

  // Inspector. The URL is the source of truth, so Back closes it.
  const urlSession = () => new URL(location.href).searchParams.get("session");
  function setURL(k, method) {
    const url = new URL(location.href);
    if (k) url.searchParams.set("session", k);
    else url.searchParams.delete("session");
    history[method]({}, "", url);
  }
  function showInspector(k) {
    if (!snap.sessions.some((s) => key(s) === k)) return;
    open = k;
    detail = null;
    refreshInspector();
    if (!$("#inspector").open) $("#inspector").showModal();
  }
  function followURL() {
    const k = urlSession();
    if (k && snap) showInspector(k);
    else if ($("#inspector").open) $("#inspector").close();
  }

  async function refreshInspector() {
    const s = snap.sessions.find((x) => key(x) === open);
    if (!s) return;
    fillInspector(s);
    if (detail && detail.lastEvent === s.lastEvent) return;
    const k = open;
    try {
      const res = await fetch("/api/session?" + new URLSearchParams({ harness: s.harness, id: s.id }));
      if (!res.ok || open !== k) return;
      detail = await res.json();
      fillInspector(s);
    } catch { /* offline: the header already says so, and the next update retries */ }
  }

  function fillInspector(s) {
    const d = detail || {};
    $("#insp-state").innerHTML = status(s);
    $("#insp-title").textContent = s.title;
    $("#insp-note").textContent = `${s.activity}. ${BASIS[s.stateBasis] || ""}` +
      (s.goalDerived ? " The goal is your first message, shortened." : "");
    const facts = [
      ["Harness", HARNESS[s.harness]],
      ["Model", s.model],
      ["Project", d.cwd || s.project],
      ["Branch", s.gitBranch],
      ["Started", when(s.started)],
      ["Last activity", `${when(s.lastEvent)} (${ago(s.lastEvent)})`],
      ["Your messages", s.turns],
      ["Subagents running", s.subagents],
      ["Tokens", s.inputTokens && `${num(s.inputTokens)} in (${num(s.cacheTokens)} cached), ${num(s.outputTokens)} out`],
      ["Cost at list price", s.costUsd && "$" + s.costUsd.toFixed(2)],
      ["Session ID", s.id],
    ];
    $("#insp-facts").innerHTML = facts.filter(([, v]) => v)
      .map(([k, v]) => `<div><dt>${k}</dt><dd>${esc(v)}</dd></div>`).join("");
    // Newest first; repeats of the same step collapse into one line.
    const steps = [];
    for (const ev of (d.events || []).slice().reverse()) {
      const last = steps[steps.length - 1];
      if (last && last.label === ev.label) last.n++;
      else steps.push({ ...ev, n: 1 });
    }
    $("#insp-events").innerHTML = steps.map((ev) =>
      `<li data-kind="${esc(ev.kind)}"><time>${esc(when(ev.time))}</time>${esc(ev.label)}${ev.n > 1 ? ` <span class="dim">${ev.n} times</span>` : ""}</li>`
    ).join("") || "<li>Loading…</li>";
  }

  function renderModels() {
    if (!models) return;
    const words = $("#models-search").value.toLowerCase().split(/\s+/).filter(Boolean);
    const rows = models.filter((m) => {
      const hay = [m.id, m.name, m.group, m.free && "free", m.openWeight && "open",
        m.starred && "starred", m.accessible ? "available" : "locked"].join(" ").toLowerCase();
      return words.every((w) => hay.includes(w));
    });
    $("#models-count").textContent = models.length
      ? `${rows.length} of ${models.length} models`
      : "No model catalog found. Open Command Code once so it can download one.";
    $("#models-body").innerHTML = rows.map((m) => {
      const price = m.free ? "Free" : m.inputCost == null || m.outputCost == null ? "Not listed" : `$${m.inputCost} / $${m.outputCost}`;
      return `<tr${m.accessible ? "" : ' class="locked"'}>
        <td>${m.starred ? '<span title="Starred">★</span> ' : ""}${esc(m.name)}${m.openWeight ? ' <span class="tag">open</span>' : ""}<div class="dim">${esc(m.id)}</div></td>
        <td class="nowrap">${m.context ? num(m.context) : "Unknown"}</td>
        <td class="nowrap">${price}</td>
        <td class="nowrap">${m.accessible ? "Available" : `Needs ${esc(m.minPlan)}`}</td>
      </tr>`;
    }).join("");
  }

  // Daily summary
  const LAST_DAY = 13; // logs older than 14 days are not loaded
  let daysBack = 0;
  const cost = (u, missing) => (u.costUsd ? `$${u.costUsd.toFixed(2)}${missing ? " or more" : ""}` : missing ? "cost not logged" : "$0.00");
  const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;
  const usage = (u) => `${num(u.input)} tokens in (${num(u.cached)} cached), ${num(u.output)} out`;

  async function loadDay(back) {
    daysBack = Math.min(LAST_DAY, Math.max(0, back));
    const asked = daysBack;
    const d = new Date();
    d.setDate(d.getDate() - daysBack);
    const date = [d.getFullYear(), d.getMonth() + 1, d.getDate()].map((n) => String(n).padStart(2, "0")).join("-");
    $("#day-h").textContent = daysBack === 0 ? "Today" : daysBack === 1 ? "Yesterday"
      : d.toLocaleDateString([], { weekday: "long", month: "long", day: "numeric" });
    $("#day-prev").disabled = daysBack === LAST_DAY;
    $("#day-next").disabled = daysBack === 0;
    try {
      const day = await (await fetch("/api/day?date=" + date)).json();
      if (asked === daysBack) renderDay(day);
    } catch {
      $("#day-total").textContent = "Could not load this day. Check that the dashboard is still running.";
      $("#day-note").textContent = "";
      $("#day-projects").innerHTML = "";
    }
  }

  function renderDay(day) {
    $("#day-total").textContent = day.sessions
      ? `${plural(day.sessions, "session")}, ${day.finished} finished. ${usage(day.usage)}. ${cost(day.usage, day.costMissing)}.`
      : "No agent worked on this day.";
    $("#day-note").textContent = !day.sessions ? "" : "Costs are estimates at list price, not what your subscription charged."
      + (day.costMissing ? ` ${plural(day.costMissing, "session")} logged no cost, so the total is incomplete.` : "");
    $("#day-projects").innerHTML = day.projects.map((p) => `<section>
      <h3>${esc(p.name)}</h3>
      <p class="dim">${esc(usage(p.usage))}, ${esc(cost(p.usage, p.costMissing))}</p>
      <ul>${p.sessions.map((s) => `<li><button data-day-key="${esc(key(s))}">
        ${status(s)}<span>${esc(s.title)}<span class="dim">${esc(HARNESS[s.harness])}, ${plural(s.usage.turns, "message")} from you, ${num(s.usage.output)} tokens out</span></span>
      </button></li>`).join("")}</ul>
    </section>`).join("");
  }

  $("#day-btn").addEventListener("click", () => {
    $("#day").showModal();
    loadDay(0);
  });
  $("#day-prev").addEventListener("click", () => loadDay(daysBack + 1));
  $("#day-next").addEventListener("click", () => loadDay(daysBack - 1));
  $("#day-projects").addEventListener("click", (e) => {
    const k = e.target.closest("[data-day-key]")?.dataset.dayKey;
    if (!k) return;
    setURL(k, "pushState");
    showInspector(k); // opens above the summary, so closing it returns here
  });

  // Controls
  function chips(sel, apply) {
    $(sel).addEventListener("click", (e) => {
      const btn = e.target.closest(".chip");
      if (!btn) return;
      for (const b of $(sel).children) b.setAttribute("aria-pressed", b === btn);
      apply(btn.dataset.value);
      render();
    });
  }
  chips("#harness-chips", (v) => { filter.harness = v; });
  chips("#range-chips", (v) => { filter.days = Number(v); });
  $("#search").addEventListener("input", (e) => {
    filter.search = e.target.value.trim().toLowerCase();
    render();
  });
  $(".summary").addEventListener("click", (e) => {
    const stat = e.target.closest(".stat")?.dataset.stat;
    if (!stat) return;
    if (stat === "quota") {
      $("#subs-h").scrollIntoView({ block: "center" });
      $("#subs-h").focus();
      return;
    }
    filter.stat = filter.stat === stat ? null : stat;
    document.querySelectorAll(".stat[aria-pressed]").forEach((b) =>
      b.setAttribute("aria-pressed", b.dataset.stat === filter.stat));
    render();
  });
  document.addEventListener("click", (e) => {
    const k = e.target.closest("[data-key]")?.dataset.key;
    if (k) {
      setURL(k, "pushState");
      showInspector(k);
    }
  });
  document.querySelectorAll("dialog").forEach((d) => d.addEventListener("click", (e) => {
    if (e.target === d || e.target.closest("[data-close]")) d.close();
  }));
  $("#inspector").addEventListener("close", () => {
    open = null;
    if (urlSession()) setURL(null, "replaceState");
  });
  window.addEventListener("popstate", followURL);
  $("#models-search").addEventListener("input", renderModels);
  $("#models-btn").addEventListener("click", async () => {
    $("#models-plan").textContent = snap ? snap.plan.toUpperCase() : "";
    $("#models").showModal();
    try {
      models = await (await fetch("/api/models")).json();
      renderModels();
    } catch {
      $("#models-count").textContent = "Could not load models. Check that the dashboard is still running.";
    }
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "/" && !document.querySelector("dialog[open]") && !e.target.matches("input")) {
      e.preventDefault();
      $("#search").focus();
    }
  });

  // Depth follows the pointer: the disc leans, and so does the card under it.
  document.addEventListener("pointermove", (e) => {
    if (calm.matches || e.pointerType !== "mouse") return;
    const el = e.target.closest?.(".card, .sky");
    if (!el) return;
    const r = el.getBoundingClientRect();
    el.style.setProperty("--px", ((e.clientX - r.left) / r.width - 0.5).toFixed(3));
    el.style.setProperty("--py", ((e.clientY - r.top) / r.height - 0.5).toFixed(3));
  });
  document.addEventListener("pointerout", (e) => {
    const el = e.target.closest?.(".card, .sky");
    if (el && !el.contains(e.relatedTarget)) {
      el.style.removeProperty("--px");
      el.style.removeProperty("--py");
    }
  });

  const live = new EventSource("/api/events");
  const fresh = (text, stale) => {
    $("#freshness").textContent = text;
    $("#freshness").classList.toggle("stale", stale);
  };
  live.addEventListener("snapshot", (e) => {
    const first = !snap || snap.loading;
    snap = JSON.parse(e.data);
    fresh(snap.loading ? "Reading logs…" : "Live", false);
    render();
    if (first) followURL();
  });
  live.onerror = () => fresh("Disconnected, retrying", true);
  setInterval(() => { if (!document.hidden) render(); }, 20e3); // keeps "5m ago" honest
})();
