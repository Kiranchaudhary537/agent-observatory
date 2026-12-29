import { createTerrain } from "./terrain.js";
import { groups, draw } from "./network.js";
import { createTalk } from "./talk.js";
import { rows as timeRows, crowd, bar, area } from "./timeline.js";

const $ = (sel) => document.querySelector(sel);
const HOUR = 3600e3;
const DAY = 24 * HOUR;
const LAST_DAY = 13; // logs older than 14 days are not loaded
const HARNESS = { "claude-code": "Claude Code", "command-code": "Command Code", codex: "Codex" };
const STATE = {
  waiting: "Needs you", failed: "Failed", running: "Running", working: "Working",
  idle: "Your turn", finished: "Finished", unknown: "Unknown",
};
const BASIS = {
  observed: "Its log is being written right now.",
  explicit: "The harness logged this status.",
  inferred: "Status inferred from the last log entry.",
};
const calm = matchMedia("(prefers-reduced-motion: reduce)");

let snap = null;
let hours = []; // tokens and cost by session, hour and model
let network = null; // subagents, and links between sessions
let tracks = null; // when each session and subagent worked
let results = {}; // commits, pull requests and files by session
let using = {}; // commands, CPU and memory of open sessions
let models = null;
let hidden = new Set(); // projects, kept in this browser
try { hidden = new Set(JSON.parse(localStorage.getItem("hidden") || "[]")); } catch { /* blocked storage: nothing is hidden */ }
let open = null; // key of the session in the inspector
let detail = null;

// The URL holds the view and every filter, so a reload or a bookmark keeps them.
const DEFAULTS = { view: "overview", days: "7", tool: "all", q: "", status: "", on: "", at: "", project: "", sort: "last", dir: "desc", metric: "output" };
const fromURL = () => Object.fromEntries(Object.entries(DEFAULTS).map(([k, v]) => [k, new URL(location.href).searchParams.get(k) ?? v]));
const state = fromURL();
function set(changes, method = "replaceState") {
  Object.assign(state, changes);
  const url = new URL(location.href);
  for (const k in DEFAULTS) {
    if (state[k] === DEFAULTS[k]) url.searchParams.delete(k);
    else url.searchParams.set(k, state[k]);
  }
  history[method]({}, "", url);
  render();
}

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
const plural = (n, word, many = word + "s") => `${n} ${n === 1 ? word : many}`;
const money = (n) => "$" + (n >= 1000 ? Math.round(n).toLocaleString("en") : n.toFixed(2));
const sum = (list, field) => list.reduce((total, x) => total + x[field], 0);
const hourStart = (h) => new Date(h + ":00");
const midnight = (back) => { const d = new Date(); d.setHours(0, 0, 0, 0); d.setDate(d.getDate() - back); return d; };
const pad = (n) => String(n).padStart(2, "0");
const dateOf = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

const isActive = (s) => s.state === "running" || s.state === "working";
const needsYou = (s) => s.state === "waiting" || (s.state === "failed" && age(s.lastEvent) < DAY);
const STATS = { attention: needsYou, active: isActive, finished: (s) => s.state === "finished" };
const atRisk = (sub) => sub.state === "blocked" || (sub.windows || []).some((w) => w.usedPercent >= 80);
const ofTool = (id) => state.tool === "all" || id === state.tool;
// Command Code logs a cost for every reply; the others often log none.
const costMissing = (s) => s.harness !== "command-code" && !s.costUsd && s.outputTokens > 0;

// 24 hours is the last 24 clock hours; longer ranges are whole days, today included.
function since(days) {
  if (days > 1) return midnight(days - 1);
  const d = new Date();
  d.setMinutes(0, 0, 0);
  return new Date(d - 23 * HOUR);
}

const projectOf = (s) => s.project || "Unknown project";
// A session can belong to a folder and to the project in the Claude app that started it.
const claudeKey = (s) => (s.claudeProject?.id ? "claude:" + s.claudeProject.id : "");
const inProject = (s) => !state.project || projectOf(s) === state.project || claudeKey(s) === state.project;
const inApp = (project) => extra.projects?.claude.find((p) => "claude:" + p.id === project); // as the Claude app remembers it
const nameOf = (project) => (!project.startsWith("claude:") ? project : inApp(project)?.name || snap.sessions.find((s) => claudeKey(s) === project && s.claudeProject.name)?.claudeProject.name || "Claude project");
const allowed = (s) => ofTool(s.harness) && !hidden.has(projectOf(s)) && inProject(s);
function matches(s, anyProject) {
  if (!ofTool(s.harness) || hidden.has(projectOf(s)) || (!anyProject && !allowed(s))) return false;
  const hay = [s.title, s.project, claudeKey(s) && nameOf(claudeKey(s)), s.gitBranch !== "HEAD" && s.gitBranch, s.model, HARNESS[s.harness], STATE[s.state], s.stuck && "May be stuck", s.id, ...(s.used || [])]
    .filter(Boolean).join("\n").toLowerCase();
  return state.q.toLowerCase().split(/\s+/).every((word) => hay.includes(word));
}

// Everything on the page is drawn from this one selection, so the numbers agree.
function select(anyProject = false) {
  const from = since(Number(state.days));
  const matching = snap.sessions.filter((s) => matches(s, anyProject));
  const inRange = matching.filter((s) => isActive(s) || needsYou(s) || s.openNow || new Date(s.lastEvent) >= from);
  const pick = STATS[state.status];
  const sessions = pick ? inRange.filter(pick) : inRange;
  const keys = new Set((pick ? matching.filter(pick) : matching).map(key));
  const all = hours.filter((h) => keys.has(h.session));
  return { from, inRange, sessions, all, used: all.filter((h) => hourStart(h.hour) >= from) };
}

const status = (s) => `<span class="status" data-state="${s.stuck ? "stuck" : esc(s.state)}">${s.stuck ? "May be stuck" : STATE[s.state] || "Unknown"}</span>`;
const doing = (s) => (!s.stuck ? s.activity
  : s.stuck.kind === "quiet" ? `No output for ${span(age(s.lastEvent))}. ${s.activity}`
  : `The same error came back ${s.stuck.count} times`);
const tool = (s) => `<span class="tool"><i class="key" data-harness="${esc(s.harness)}"></i>${esc(HARNESS[s.harness])}</span>`;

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
function put(sel, html) {
  const el = $(sel);
  if (el._html !== html) el.innerHTML = el._html = html;
}

// Marks run in only when you change the question, never when live data arrives.
let asked = "", arrived = 0;
function arrive() {
  const now = JSON.stringify(state) + !hours.length;
  if (now === asked) return;
  asked = now;
  $("main").classList.remove("arrive");
  void $("main").offsetWidth; // restarts the animation
  $("main").classList.add("arrive");
  clearTimeout(arrived);
  arrived = setTimeout(() => $("main").classList.remove("arrive"), 1000); // so live updates do not replay it
}

function render() {
  if (!snap) return;
  const sel = select();
  const plans = snap.subscriptions.filter((sub) => ofTool(sub.id));
  const cleared = state.tool === "all" && !state.q && !state.status && !state.project;
  const filtered = !cleared || hidden.size > 0;

  for (const stat in STATS) {
    $("#n-" + stat).textContent = sel.inRange.filter(STATS[stat]).length;
    $(`[data-stat=${stat}]`).setAttribute("aria-pressed", state.status === stat);
  }
  const waiting = snap.sessions.filter((s) => needsYou(s) && !hidden.has(projectOf(s))).length;
  renderProjectsMenu();
  document.title = (waiting ? `(${waiting}) ` : "") + "Agent Observatory";
  const missing = sel.sessions.filter(costMissing).length;
  $("#n-tokens").textContent = num(sum(sel.used, "output"));
  $("#n-cost").textContent = money(sum(sel.used, "costUsd"));
  $("#n-cost-label").textContent = missing ? `estimated, ${missing} not logged` : "estimated at list price";
  $("#n-quota").textContent = plans.filter(atRisk).length;

  for (const [id, field] of [["#view-tabs", "view"], ["#range-chips", "days"], ["#harness-chips", "tool"], ["#metric", "metric"]]) {
    for (const b of $(id).children) b.setAttribute("aria-pressed", b.dataset.value === state[field]);
  }
  if (document.activeElement !== $("#search")) $("#search").value = state.q;
  $("#clear").hidden = cleared;

  for (const v of ["overview", "projects", "board", "timeline", "connections", "table", "messages", "hidden", "risks"]) $("#view-" + v).hidden = state.view !== v;
  const none = !["overview", "projects", "hidden"].includes(state.view) && !sel.sessions.length;
  $("#none").hidden = !none;
  $("#none").textContent = snap.loading ? "Reading session logs…" : filtered
    ? "No session matches these filters in this period. Try a longer period, clear the filters, or show hidden projects."
    : "No sessions in this period. Try a longer one.";
  if (state.view === "overview") renderOverview(sel, plans, filtered);
  if (state.view === "projects") renderProjects(sel);
  if (state.view === "board") renderBoard(sel);
  if (state.view === "timeline") renderTimeline(sel);
  if (state.view === "connections") renderConnections(sel);
  if (state.view === "table") renderTable(sel);
  if (state.view === "messages") renderMessages(sel);
  if (state.view === "hidden") renderHidden();
  if (state.view === "risks") renderRisks(sel);
  follow();
  arrive();
  if (open) refreshInspector();
}

// Following. One session or subagent stays marked on every screen until you stop.
let seek = Boolean(state.at); // bring it into view once, when it is drawn
function follow() {
  const s = state.at && find(state.at);
  $("#follow").hidden = !s;
  $("#follow").textContent = s ? `Following “${s.title.length > 32 ? s.title.slice(0, 31) + "…" : s.title}”  ×` : "";
  $("#follow").setAttribute("aria-label", s ? `Stop following ${s.title}` : "Stop following");
  const marks = s ? [...document.querySelectorAll(`main [data-key="${CSS.escape(state.at)}"]`)].map((el) => el.closest(".lane-row") || el) : [];
  document.querySelectorAll(".here").forEach((el) => { if (!marks.includes(el)) el.classList.remove("here"); });
  marks.forEach((el) => el.classList.add("here"));
  const seen = marks.find((el) => el.offsetParent);
  if (!seek || !seen) return;
  seek = false;
  seen.scrollIntoView({ block: "center", inline: "center", behavior: calm.matches ? "auto" : "smooth" });
}
$("#follow").addEventListener("click", () => {
  set({ at: "" });
  $("#search").focus();
});
const PLACES = [["projects", "Its project"], ["board", "Board"], ["timeline", "Timeline"], ["connections", "Connections"], ["table", "Table"]];
// Only sessions are on the board and in the table; only connected ones are drawn as connections.
const placesOf = (s) => PLACES.filter(([v]) => (v === "timeline" || v === "projects" ? true
  : v === "connections" ? s.of || network?.subagents.some((a) => a.session === key(s)) || network?.links.some((l) => l.from === key(s) || l.to === key(s))
  : !s.of));
$("#show-in").addEventListener("click", (e) => {
  const view = e.target.closest("[data-place]")?.dataset.place;
  const s = view && find(open);
  if (!s) return;
  if (s.of) ({ timeline: opened, projects: helpers }[view] || expanded).add(s.of);
  if (view === "projects") more.agents = Infinity;
  const top = s.of ? find(s.of) : s;
  // Drop whatever would keep it off the screen.
  const fits = matches(top) && (!state.status || STATS[state.status](top));
  const days = new Date(s.lastEvent) >= since(Number(state.days)) ? state.days : "14";
  seek = true;
  $("#inspector").close();
  if (!fits) $("#search").value = "";
  set({ view, at: key(s), on: "", days, ...(fits ? {} : { q: "", status: "", tool: "all", project: "" }), ...(view === "projects" ? { project: projectOf(top) } : {}) });
});

// Projects menu. Hiding a project removes it from every view and total.
function renderProjectsMenu() {
  const names = [...new Set([...snap.sessions.map(projectOf), ...hidden])].sort((a, b) => a.localeCompare(b));
  $("#projects-label").textContent = state.project ? `Only ${nameOf(state.project)}` : hidden.size ? `${plural(hidden.size, "project")} hidden` : "All projects";
  const focused = document.activeElement?.closest?.("#projects-list input")?.value;
  put("#projects-list", names.map((n) => `<label><input type="checkbox" value="${esc(n)}"${hidden.has(n) ? "" : " checked"}>${esc(n)}</label>`).join("")
    + (hidden.size ? `<button class="btn" id="show-all">Show all projects</button>` : ""));
  if (focused) $(`#projects-list input[value="${CSS.escape(focused)}"]`)?.focus();
}
function hide(name, on) {
  if (on) hidden.add(name);
  else hidden.delete(name);
  try { localStorage.setItem("hidden", JSON.stringify([...hidden])); } catch { /* lasts until reload */ }
  render();
}
$("#projects-list").addEventListener("change", (e) => hide(e.target.value, !e.target.checked));
$("#projects-list").addEventListener("click", (e) => {
  if (e.target.id !== "show-all") return;
  hidden.clear();
  hide("", false);
  $("#projects-label").focus();
});
document.addEventListener("click", (e) => { if (!e.composedPath().includes($("#projects-menu"))) $("#projects-menu").open = false; });
$("#projects-menu").addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  $("#projects-menu").open = false;
  $("#projects-label").focus();
});

// What an open session is running and using
const bytes = (n) => (n >= 2 ** 30 ? (n / 2 ** 30).toFixed(1) + " GB" : n < 2 ** 20 ? "under 1 MB" : Math.round(n / 2 ** 20) + " MB");
const load = (u) => `${Math.round(u.cpu)}% CPU, ${bytes(u.memory)}`;
const toolName = (t) => (t.startsWith("mcp__") ? t.split("__").slice(1).join(" ").replaceAll("_", " ") : t);
const callText = (c) => c.what || c.command || toolName(c.tool);
function running(s) {
  const calls = isActive(s) && using[key(s)]?.calls;
  if (!calls?.length || s.stuck) return doing(s);
  const c = calls.at(-1);
  return `${c.command ? "Running: " : c.what ? toolName(c.tool) + ": " : "Using "}${callText(c)}, ${span(age(c.at))}${calls.length > 1 ? `, and ${calls.length - 1} more` : ""}`;
}
const loadOf = (s) => (using[key(s)]?.open ? `<span>${load(using[key(s)])}</span>` : "");
const lines = (r) => (r.added || r.removed ? ` <span class="dim">+${r.added.toLocaleString("en")} −${r.removed.toLocaleString("en")}</span>` : "");
const outcome = (s) => {
  const r = results[key(s)];
  return !r ? "" : [r.commits.length && plural(r.commits.length, "commit"), r.prs.length && plural(r.prs.length, "PR"),
    !r.commits.length && r.edited.length && `${plural(r.edited.length, "file")} edited`].filter(Boolean).join(", ");
};
async function loadLive() {
  if (document.hidden || !snap || snap.loading) return;
  try { using = await (await fetch("/api/live")).json(); } catch { using = {}; }
  if (state.view === "overview" || state.view === "board" || open) render();
}
setInterval(loadLive, 3e3);
document.addEventListener("visibilitychange", loadLive);

// Overview
function renderOverview(sel, plans, filtered) {
  const now = sel.sessions.filter((s) => isActive(s) || needsYou(s) || s.openNow);
  sync($("#now-list"), now, "button", "row", (s) => `
    ${status(s)}<span class="when">${esc(ago(s.lastEvent))}</span>
    <span class="goal">${esc(s.title)}</span>
    <span class="doing">${esc(running(s))}${s.subagents ? `, ${plural(s.subagents, "subagent")} running` : ""}</span>
    <span class="meta">${tool(s)}<span>${esc(projectOf(s))}</span>${loadOf(s)}</span>`);
  const shown = sel.sessions.filter((s) => using[key(s)]?.open);
  const total = (f) => shown.reduce((n, s) => n + using[key(s)][f], 0);
  $("#now-use").textContent = shown.length ? `${plural(shown.length, "open Claude session")} ${shown.length === 1 ? "uses" : "use"} ${load({ cpu: total("cpu"), memory: total("memory") })}, with everything ${shown.length === 1 ? "it" : "they"} started. 100% is one CPU core.` : "";
  $("#now-empty").hidden = now.length > 0;
  $("#now-empty").textContent = snap.loading ? "Reading session logs…"
    : filtered ? "Nothing running, waiting or open matches these filters."
    : "All clear. Nothing is running or waiting for you.";
  renderTerrain(sel, now.filter(isActive).length);
  renderTrend(sel);
  bars("#projects", group(sel.used, (h) => projectOf(sessionOf(h) || {})), "project");
  bars("#used", group(sel.used.filter((h) => h.model && !h.model.startsWith("agent:")), (h) => h.model));
  put("#subs", plans.map(subscription).join(""));
}

const sessionOf = (h) => snap.sessions.find((s) => key(s) === h.session);

const cellText = (h) => `${pad(h)}:00 to ${pad((h + 1) % 24)}:00`;
const dayText = (d, o = { weekday: "short", day: "numeric", month: "short" }) => d.toLocaleDateString([], o);
const shortDay = (d) => `${dayText(d, { weekday: "short" })} ${d.getDate()}`;
let cells = [];
const terrain = createTerrain($("#terrain"), {
  calm,
  format: num,
  onHover: (at) => describeHour(at),
  onPick: (at) => showDay(LAST_DAY - at.day),
});
function renderTerrain(sel, active) {
  const grid = Array.from({ length: 14 }, () => Array(24).fill(0));
  const byDate = Object.fromEntries(grid.map((_, i) => [dateOf(midnight(LAST_DAY - i)), i]));
  cells = [];
  for (const h of sel.all) {
    const [date, hour] = h.hour.split("T");
    const day = byDate[date];
    if (day === undefined) continue;
    grid[day][+hour] += h.output;
    const c = ((cells[day] ||= [])[+hour] ||= { cost: 0, sessions: new Set() });
    c.cost += h.costUsd;
    c.sessions.add(h.session);
  }
  cells.grid = grid;
  const max = Math.max(...grid.flat());
  $("#terrain-max").textContent = num(max);
  $("#beacon").hidden = !active;
  $("#beacon span").textContent = `${active} working`;
  const range = Number(state.days);
  terrain.set({
    grid,
    max,
    labels: grid.map((_, i) => shortDay(midnight(LAST_DAY - i))),
    fromDay: range === 1 ? 12 : 14 - range,
    beacon: active ? $("#beacon") : null,
  });
  if (!described) describeHour(null);
}
let described = null;
function describeHour(at) {
  described = at;
  const g = cells.grid;
  if (!g) return;
  let text = "";
  let peak = at;
  if (!at) {
    let max = 0;
    g.forEach((row, day) => row.forEach((v, hour) => { if (v > max) { max = v; peak = { day, hour }; } }));
    if (!peak) { $("#terrain-readout").textContent = "No tokens written by these sessions in the last 14 days."; return; }
    text = "Busiest hour: ";
  }
  const c = cells[peak.day]?.[peak.hour];
  text += `${dayText(midnight(LAST_DAY - peak.day))}, ${cellText(peak.hour)}. `;
  $("#terrain-readout").textContent = text + (c && g[peak.day][peak.hour]
    ? `${num(g[peak.day][peak.hour])} tokens written in ${plural(c.sessions.size, "session")}, ${money(c.cost)} estimated.`
    : "No tokens written.");
}
$("#turn-left").addEventListener("click", () => terrain.turn(-0.5));
$("#turn-right").addEventListener("click", () => terrain.turn(0.5));
$("#flat").addEventListener("click", () => {
  const on = !terrain.isFlat();
  terrain.flat(on);
  $("#flat").setAttribute("aria-pressed", on);
  $("#turn-left").disabled = $("#turn-right").disabled = on;
});

if (innerWidth <= 640) $("#flat").click(); // too narrow to read depth, so start flat

// Columns by hour for 24 hours, otherwise by day.
function renderTrend(sel) {
  const byHour = state.days === "1";
  const slots = byHour
    ? Array.from({ length: 24 }, (_, i) => new Date(+sel.from + i * HOUR))
    : Array.from({ length: +state.days }, (_, i) => midnight(+state.days - 1 - i));
  const id = (d) => (byHour ? `${dateOf(d)}T${pad(d.getHours())}` : dateOf(d));
  const tools = Object.keys(HARNESS).filter(ofTool);
  const data = new Map(slots.map((d) => [id(d), { d, output: 0, costUsd: 0, by: {} }]));
  for (const h of sel.used) {
    const slot = data.get(byHour ? h.hour : h.hour.slice(0, 10));
    if (!slot) continue;
    const t = h.session.split(":")[0];
    const part = (slot.by[t] ||= { output: 0, costUsd: 0 });
    for (const f of ["output", "costUsd"]) { slot[f] += h[f]; part[f] += h[f]; }
  }
  const f = state.metric;
  const show = f === "output" ? num : money;
  const top = nice(Math.max(...[...data.values()].map((s) => s[f])));
  const W = Math.max(280, $("#trend").clientWidth), H = 210, L = 52, B = 26, T = 8;
  const step = (W - L) / slots.length, bw = Math.min(24, step * 0.7);
  const y = (v) => T + (H - T - B) * (1 - v / top);
  let svg = [0, 0.5, 1].map((k) => `<line class="grid" x1="${L}" x2="${W}" y1="${y(top * k)}" y2="${y(top * k)}"/><text x="${L - 8}" y="${y(top * k) + 4}" text-anchor="end">${esc(f === "output" ? num(top * k) : "$" + num(top * k))}</text>`).join("");
  const every = Math.ceil(slots.length / Math.floor((W - L) / 62));
  [...data.values()].forEach((s, i) => {
    const x = L + step * i + (step - bw) / 2;
    let base = 0;
    const parts = tools.filter((t) => s.by[t]?.[f]);
    const shapes = parts.map((t, j) => {
      const y0 = y(base), y1 = y((base += s.by[t][f]));
      const h = Math.max(1, y0 - y1 - (j ? 2 : 0));
      const r = j === parts.length - 1 ? Math.min(4, h) : 0;
      return `<path data-harness="${t}" d="M${x} ${y1 + h}V${y1 + r}q0-${r} ${r}-${r}h${bw - 2 * r}q${r} 0 ${r} ${r}V${y1 + h}z"/>`;
    }).join("");
    const label = byHour ? pad(s.d.getHours()) + ":00" : shortDay(s.d);
    const title = byHour ? `${dayText(s.d)}, ${cellText(s.d.getHours())}` : dayText(s.d);
    const tip = [title, `${show(s[f])} ${f === "output" ? "tokens written" : "estimated"}`, ...(parts.length > 1 ? parts.map((t) => `${HARNESS[t]} ${show(s.by[t][f])}`) : [])].join("\n");
    svg += `<g class="col" tabindex="0" role="button" data-tip="${esc(tip)}" aria-label="${esc(tip.replaceAll("\n", ", "))}. Open this day." data-day="${Math.round((midnight(0) - new Date(s.d).setHours(0, 0, 0, 0)) / DAY)}">
      <rect class="hit" x="${L + step * i}" y="${T}" width="${step}" height="${H - T}"/>${shapes}${i % every ? "" : `<text x="${x + bw / 2}" y="${H - 6}" text-anchor="middle">${esc(label)}</text>`}</g>`;
  });
  put("#trend", `<svg viewBox="0 0 ${W} ${H}" height="${H}" role="group" aria-label="${f === "output" ? "Tokens written" : "Estimated cost"} over time">${svg}</svg>`);
  put("#legend", tools.length > 1 ? tools.map((t) => tool({ harness: t })).join("") : "");
}
function nice(v) {
  if (!v) return 1;
  const p = 10 ** Math.floor(Math.log10(v));
  return [1, 2, 4, 5, 10].find((m) => m * p >= v) * p;
}

function group(list, name) {
  const out = new Map();
  for (const h of list) {
    const k = name(h);
    const g = out.get(k) || out.set(k, { name: k, output: 0, costUsd: 0 }).get(k);
    g.output += h.output;
    g.costUsd += h.costUsd;
  }
  return [...out.values()];
}
function bars(sel, groups, opens = "search") {
  const f = state.metric;
  const rows = groups.filter((g) => g[f] > 0).sort((a, b) => b[f] - a[f]);
  const max = rows[0]?.[f];
  const shown = rows.slice(0, 7);
  const rest = rows.slice(7);
  put(sel, shown.map((g) => `<button class="bar" data-${opens}="${esc(g.name)}" title="${opens === "project" ? "Open" : "Show only"} ${esc(g.name)}">
    <span class="name">${esc(g.name)}</span><span class="value">${f === "output" ? num(g[f]) : money(g[f])}</span>
    <span class="track"><i style="transform:scaleX(${g[f] / max})"></i></span></button>`).join("")
    + (rest.length ? `<p class="dim">${plural(rest.length, "other")}: ${f === "output" ? num(sum(rest, f)) : money(sum(rest, f))}</p>` : "")
    || `<p class="empty">Nothing used in this period.</p>`);
}

const soon = (iso) => new Date(iso).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" });
function subscription(sub) {
  const windows = (sub.windows || []).map((w) => {
    if (w.usedPercent == null) return `<p class="dim">${esc(w.name)}: reset since the last reading</p>`;
    const used = Math.min(100, Math.round(w.usedPercent));
    const left = new Date(w.resetsAt) - Date.now();
    const start = w.startsAt && new Date(w.startsAt);
    const pace = start ? Math.min(100, Math.max(0, 100 * (new Date(sub.readAt) - start) / (new Date(w.resetsAt) - start))) : null;
    const forecast = w.runsOutAt ? (new Date(w.runsOutAt) > Date.now()
      ? `At this pace it runs out ${soon(w.runsOutAt)}, before it resets`
      : `At this pace it ran out ${soon(w.runsOutAt)}, after the last reading`)
      : w.endPercent ? `At this pace, about ${Math.round(w.endPercent)}% used by the reset`
      : used < 100 ? "Too little used to forecast" : "";
    return `<div class="quota" data-level="${used >= 100 ? "none" : used >= 80 ? "low" : "ok"}">
      <span>${esc(w.name)}</span><span>${used}% used</span>
      <div class="meter"><i style="transform:scaleX(${used / 100})"></i>${pace == null ? "" : `<b style="left:${pace}%" title="Where steady use would have been at this reading"></b>`}</div>
      <span class="dim">Resets in ${esc(span(left))}</span>
      ${forecast ? `<span class="forecast${w.runsOutAt ? " warn" : ""}">${esc(forecast)}</span>` : ""}
    </div>`;
  }).join("");
  return `<section class="sub" data-state="${esc(sub.state)}">
    <h3><i class="key" data-harness="${esc(sub.id)}"></i>${esc(sub.name)}${sub.plan ? ` <span class="dim">${esc(sub.plan)} plan</span>` : ""}</h3>
    ${sub.detail ? `<p class="sub-detail">${esc(sub.detail)}</p>` : ""}
    ${windows}
    ${sub.readAt ? `<p class="dim">Read ${esc(ago(sub.readAt))}</p>` : ""}
  </section>`;
}

// Projects. All of them by the folder they are in, or everything about one.
const helpers = new Set(); // sessions with their subagents shown
const agentsOf = (k) => (network?.subagents || []).filter((a) => a.session === k);
const partName = (q) => q.path || "Everything else";
const claudeURL = (project, thread) => `https://claude.ai/code/project/${encodeURIComponent(project.slice(7))}${thread ? "?thread=" + encodeURIComponent(thread) : ""}`;
const fileText = (n) => (n ? `${plural(n, "file")} edited` : "no files edited");
function renderProjects(sel) {
  loadExtra("projects");
  const el = $("#view-projects");
  const focused = document.activeElement?.closest?.("#view-projects [data-key], #view-projects [data-helpers], #view-projects [data-fold]");
  const again = focused && ["key", "helpers", "fold"].filter((k) => focused.dataset[k]).map((k) => `[data-${k}="${CSS.escape(focused.dataset[k])}"]`)[0];
  const opened = new Set([...el.querySelectorAll("details[open]")].map((d) => d.dataset.id));
  const before = el._html;
  put("#view-projects", !extra.projects ? loadingText : state.project ? projectPage(sel) : projectList());
  if (el._html === before) return;
  el.querySelectorAll("details").forEach((d) => { d.open = opened.has(d.dataset.id); });
  if (again) el.querySelector(again)?.focus({ preventScroll: true });
}

function projectList() {
  const sel = select(true);
  const known = new Map(extra.projects.folders.map((p) => [p.name, p]));
  for (const s of sel.sessions) if (!known.has(projectOf(s))) known.set(projectOf(s), { name: projectOf(s), paths: [], parts: [], visits: [] });
  const words = state.q.toLowerCase().split(/\s+/).filter(Boolean);
  const quiet = (p) => !state.status && (state.tool === "all" || p.known?.some((k) => k.tool === state.tool)) && words.every((w) => [p.name, ...(p.known || []).map((k) => k.name)].join(" ").toLowerCase().includes(w));
  const visible = new Set(sel.sessions.map(key));
  const list = [...known.values()].filter((p) => !hidden.has(p.name)).map((p) => {
    const own = sel.sessions.filter((s) => projectOf(s) === p.name);
    const keys = new Set(own.map(key));
    const used = sel.used.filter((h) => keys.has(h.session));
    const guests = new Set(p.visits.filter((v) => visible.has(v.session)).map((v) => v.session));
    return { p, own, used, guests, agents: (network?.subagents || []).filter((a) => keys.has(a.session) && new Date(a.lastEvent) >= sel.from).length,
      last: Math.max(0, ...own.map((s) => +new Date(s.lastEvent))) };
  }).filter((x) => x.own.length || x.guests.size || quiet(x.p));
  // A folder that is itself a project heads the section of the projects in it.
  const paths = new Set(list.flatMap((x) => x.p.paths));
  const parentOf = (path) => path.slice(0, path.lastIndexOf("/")) || "/";
  const inside = new Map();
  for (const x of list) {
    const parent = x.p.paths[0] ? parentOf(x.p.paths[0]) : "";
    inside.set(parent, (inside.get(parent) || 0) + 1);
  }
  const sections = new Map();
  for (const x of list) {
    const path = x.p.paths[0] || "", parent = parentOf(path);
    const above = [...paths].filter((q) => q !== "~" && path.startsWith(q + "/")).sort((a, b) => b.length - a.length)[0];
    const at = above || (path !== "~" && [...paths].some((q) => q.startsWith(path + "/")) ? path : parent !== "~" && inside.get(parent) > 1 ? parent : "");
    sections.set(at, [...(sections.get(at) || []), x]);
  }
  const busy = (x) => x.own.filter(needsYou).length * 1e3 + x.own.filter(isActive).length;
  const order = (a, b) => busy(b) - busy(a) || b.last - a.last || a.p.name.localeCompare(b.p.name);
  const total = (l) => l.reduce((n, x) => n + busy(x), 0);
  const groupsOf = [...sections].map(([at, l]) => [at, l.sort(order)]).sort((a, b) => !a[0] - !b[0] || total(b[1]) - total(a[1]) || Math.max(...b[1].map((x) => x.last)) - Math.max(...a[1].map((x) => x.last)));
  const claude = new Map();
  if (!state.status && ["all", "claude-code"].includes(state.tool)) {
    const older = snap.sessions.filter((s) => claudeKey(s) && !hidden.has(projectOf(s))).map(claudeKey);
    for (const k of new Set([...extra.projects.claude.map((a) => "claude:" + a.id), ...older]))
      if (words.every((w) => [nameOf(k), ...(inApp(k)?.threads || []).map((t) => t.title)].join(" ").toLowerCase().includes(w))) claude.set(k, []);
  }
  for (const s of sel.sessions) if (claudeKey(s)) claude.set(claudeKey(s), [...(claude.get(claudeKey(s)) || []), s]);
  const claudeCards = [...claude].map(([k, own]) => {
    const keys = new Set(own.map(key));
    return { p: { name: k, parts: [] }, app: inApp(k), own, used: sel.used.filter((h) => keys.has(h.session)), guests: new Set(),
      agents: own.reduce((n, s) => n + agentsOf(key(s)).length, 0), last: Math.max(+new Date(inApp(k)?.opened || 0), ...own.map((s) => +new Date(s.lastEvent))) };
  }).sort(order);
  const claudeSection = !claudeCards.length ? "" : `<section class="folder" aria-labelledby="folder-claude">
    <h2 id="folder-claude">Projects in the Claude app <span class="dim">Mostly working in the cloud. Sessions they start on this computer also count in their folder below.</span></h2>
    <div class="spaces">${claudeCards.map(projectCard).join("")}</div></section>`;
  if (!list.length && !claudeCards.length) return `<p class="empty">No project matches these filters in this period.</p>`;
  return claudeSection + groupsOf.map(([at, l], i) => `<section class="folder" aria-labelledby="folder-${i}">
    <h2 id="folder-${i}">${at ? esc(at.split("/").pop()) : groupsOf.length > 1 ? "Other folders" : "Projects"} <span class="dim">${at ? `${esc(at)}, ` : ""}${plural(l.length, "project")}</span></h2>
    <div class="spaces">${l.map(projectCard).join("")}</div></section>`).join("");
}

function projectCard({ p, app, own, used, guests, agents, last }) {
  const count = (test, word) => { const n = own.filter(test).length; return n ? `${n} ${word}` : ""; };
  const now = [count(needsYou, "need you"), count(isActive, "working"), count((s) => s.openNow && !isActive(s) && !needsYou(s), "open")].filter(Boolean).join(", ");
  const parts = p.parts.filter((q) => q.package).length, claude = p.name.startsWith("claude:");
  const tools = Object.keys(HARNESS).filter((h) => own.some((s) => s.harness === h) || p.known?.some((k) => k.tool === h));
  const lead = own.find(needsYou) || own.find(isActive);
  return `<button class="card" data-project="${esc(p.name)}">
    <span class="goal">${esc(nameOf(p.name))}</span>
    ${lead ? `<span class="doing">${status(lead)}</span><span class="doing">${esc(lead.title)}</span>` : `<span class="doing dim">${own.length ? now ? "Nothing working" : "Quiet" : guests.size ? "Only worked on from other projects" : claude ? "No session on this computer in this period" : "No work in this period"}</span>`}
    ${now ? `<span class="doing">${now}</span>` : ""}
    <span class="doing">${[app?.threads.length && plural(app.threads.length, "thread"), own.length && plural(own.length, "session"), agents && plural(agents, "subagent"), guests.size && `${plural(guests.size, "session")} from other projects`, parts && plural(parts, "package")].filter(Boolean).join(", ")}</span>
    <span class="meta">${tools.map((h) => tool({ harness: h })).join("")}${app && !own.length ? `<span>Opened ${esc(ago(app.opened))}</span>` : ""}</span>
    ${own.length ? `<span class="meta"><span>${esc(ago(last))}</span><span>${num(sum(used, "output"))} tokens</span><span>${own.every(costMissing) ? "Cost not logged" : money(sum(used, "costUsd"))}</span></span>` : ""}</button>`;
}

function projectPage(sel) {
  const name = state.project, claude = name.startsWith("claude:");
  const p = extra.projects.folders.find((x) => x.name === name) || { name, paths: [], parts: [], visits: [] };
  const everyone = select(true);
  const visible = new Set(everyone.sessions.map(key));
  const own = sel.sessions;
  const tokens = perSession(sel.used, "output"), costs = perSession(sel.used, "costUsd");
  for (const view of ["messages", "risks", "hidden"]) loadExtra(view);
  const panel = (id, title, note, body, tools = "") => `<section class="panel" aria-labelledby="${id}"><div class="panel-head"><h2 id="${id}">${title}</h2>${tools ? `<div class="tools">${tools}</div>` : ""}</div>${note ? `<p class="note">${note}</p>` : ""}<div class="list">${body}</div></section>`;
  const none = (text) => `<p class="empty">${text}</p>`;
  const helperRow = (s, a) => `<button class="row helper" data-key="${esc(s.harness)}:${esc(a.id)}"><span class="goal">${esc(a.task)}</span><span class="when">${num(a.output)} tokens</span>
    <span class="meta">${status(a)}${a.type ? `<span>${esc(a.type)}</span>` : ""}${a.model ? `<span>${esc(a.model)}</span>` : ""}</span></button>`;

  const thread = (s) => s.claudeProject?.thread || "";
  const rows = own.slice(0, more.agents);
  if (claude) rows.sort((a, b) => rows.findIndex((s) => thread(s) === thread(a)) - rows.findIndex((s) => thread(s) === thread(b)));
  const threads = new Set(own.map(thread));
  const heading = (s, i) => (!claude || (threads.size < 2 && !known.length) || (i && thread(rows[i - 1]) === thread(s)) ? "" : threadName(thread(s)));
  const known = inApp(name)?.threads || [];
  const threadName = (id) => {
    const title = known.find((t) => t.id === id)?.title || (id && `Thread ${[...threads].indexOf(id) + 1}`);
    return `<h4>${id ? `<a href="${claudeURL(name, id)}" target="_blank" rel="noopener noreferrer">${esc(title)}</a>` : "No thread"}</h4>`;
  };
  const elsewhere = known.filter((t) => !threads.has(t.id)).map((t) => `${threadName(t.id)}<p class="note">No session on this computer in this period. Opened ${esc(ago(t.opened))}.</p>`).join("");
  const sessions = rows.map((s, i) => {
    const k = key(s), agents = agentsOf(k), show = helpers.has(k);
    return heading(s, i) + `<button class="row" data-key="${esc(k)}"><span class="goal">${esc(s.title)}</span><span class="when">${esc(ago(s.lastEvent))}</span>
        <span class="doing">${esc(running(s))}</span>
        <span class="meta">${status(s)}${tool(s)}${claude ? `<span>${esc(projectOf(s))}</span>` : claudeKey(s) ? `<span>Started by ${esc(nameOf(claudeKey(s)))}</span>` : ""}<span>${num(tokens[k])} tokens</span><span>${costMissing(s) ? "Cost not logged" : money(costs[k] || 0)}</span>${outcome(s) ? `<span>${outcome(s)}</span>` : ""}</span></button>
      ${agents.length ? `<button class="link" data-helpers="${esc(k)}" aria-expanded="${show}">${show ? "Hide" : "Show"} ${plural(agents.length, "subagent")}</button>` : ""}
      ${show ? agents.map((a) => helperRow(s, a)).join("") : ""}`;
  }).join("") + (own.length > more.agents ? `<button class="btn" data-fold="agents">Show all ${own.length}</button>` : "");

  const who = (v) => {
    const s = find(v.subagent ? v.session.split(":")[0] + ":" + v.subagent : v.session);
    return s ? `<button class="row" data-key="${esc(key(s))}"><span class="goal">${esc(s.title)}</span><span class="when">${fileText(v.files)}</span>
      <span class="meta">${s.of ? "<span>Subagent</span>" : ""}${tool(s)}${projectOf(s) !== name ? `<span>from ${esc(projectOf(s))}</span>` : ""}</span></button>` : "";
  };
  const files = (q) => sum(q.visits, "files");
  const all = p.parts.map((q) => ({ ...q, visits: q.visits.filter((v) => visible.has(v.session)) }));
  const parts = all.filter((q) => q.visits.length).sort((a, b) => !a.path - !b.path || files(b) - files(a) || a.path.localeCompare(b.path));
  const idle = all.filter((q) => !q.visits.length && q.package);
  const packages = p.parts.some((q) => q.package);
  const partRows = parts.map((q) => `<details class="commit" data-id="part ${esc(q.path)}"><summary><b>${esc(partName(q))}</b><span class="dim">${plural(new Set(q.visits.map((v) => v.session)).size, "session")}, ${fileText(files(q))}</span></summary>${q.visits.map(who).join("")}</details>`).join("")
    + (idle.length ? `<details class="commit" data-id="idle"><summary><b>${plural(idle.length, "package")} no agent worked in</b></summary>${idle.map((q) => `<p class="file">${esc(q.path)}</p>`).join("")}</details>` : "");

  // Projects that share work with this one, in either direction.
  const linked = new Map();
  const link = (other, text, v) => { if (other !== name && !hidden.has(other)) linked.set(other, [...(linked.get(other) || []), [text, v]]); };
  for (const s of own) {
    const v = { session: key(s) };
    if (claude) link(projectOf(s), "worked in this folder", v);
    else if (claudeKey(s)) link(claudeKey(s), "started here", v);
  }
  for (const v of p.visits) if (visible.has(v.session)) link(projectOf(find(v.session)), "worked here", v);
  const mine = new Set(own.map(key));
  for (const o of extra.projects.folders) for (const v of o.visits) if (mine.has(v.session)) link(o.name, "worked there", v);
  for (const l of network?.links || []) {
    if (mine.has(l.from) === mine.has(l.to)) continue;
    const other = mine.has(l.from) ? l.to : l.from;
    if (visible.has(other)) link(projectOf(find(other)), "is connected by messages, a fork or a start", { session: other });
  }
  const links = [...linked].map(([other, l]) => {
    const n = (text) => new Set(l.filter(([t]) => t === text).map(([, v]) => v.session)).size;
    const edits = (text) => l.filter(([t]) => t === text).reduce((m, [, v]) => m + v.files, 0);
    const words = [n("worked in this folder") && `${plural(n("worked in this folder"), "session")} belong${n("worked in this folder") === 1 ? "s" : ""} to this folder`, n("started here") && `Started ${plural(n("started here"), "session")} here from the Claude app`,
      n("worked here") && `${plural(n("worked here"), "session")} of ${esc(other)} worked here, ${fileText(edits("worked here"))}`, n("worked there") && `${plural(n("worked there"), "session")} of this project worked there, ${fileText(edits("worked there"))}`,
      n("is connected by messages, a fork or a start") && `${plural(n("is connected by messages, a fork or a start"), "session")} connected by messages, a fork or a start`].filter(Boolean);
    return `<div class="row"><button class="link goal" data-project="${esc(other)}">${esc(nameOf(other))}</button>${words.map((w) => `<span class="doing">${w}</span>`).join("")}</div>`;
  }).join("");
  const guests = p.visits.filter((v) => visible.has(v.session)).map(who).join("");

  const commits = everyone.sessions.flatMap((s) => (results[key(s)]?.commits || []).filter((c) => (claude ? mine.has(key(s)) : c.repo === name) && new Date(c.at) >= sel.from).map((c) => ({ ...c, s }))).sort((a, b) => new Date(b.at) - new Date(a.at));
  const prs = [...new Set(own.flatMap((s) => results[key(s)]?.prs || []))];
  const commitRow = (c) => `<button class="row" data-key="${esc(key(c.s))}"><span class="goal">${esc(c.title)}</span><span class="when">${esc(when(c.at))}</span><span class="doing dim">${esc(c.hash)}, ${plural(c.files.length, "file")}, by “${esc(c.s.title)}”</span></button>`;
  const longList = (id, rows) => rows.slice(0, 5).join("") + (rows.length > 5 ? `<details data-id="${id}"><summary>Show ${rows.length - 5} more</summary>${rows.slice(5).join("")}</details>` : "");

  const said = extra.messages?.filter(inPeriod(sel)).sort((a, b) => b.costUsd - a.costUsd || b.output - a.output);
  const risky = extra.risks?.filter(inPeriod(sel));
  const left = extra.hidden && { programs: extra.hidden.programs.filter((x) => x.project === name), trees: extra.hidden.worktrees.filter((w) => w.repo === name) };
  const agentCount = own.reduce((n, s) => n + agentsOf(key(s)).length, 0);
  const see = (view, text) => `<button class="btn" data-go="${view}">${text}</button>`;
  return `<div class="project-head"><button class="btn" id="project-back" data-project="">All projects</button>
      <h2>${esc(nameOf(name))}</h2><p class="note">${claude ? `A project in the Claude app. Threads that ran in the cloud can only be followed there. <a href="${claudeURL(name)}" target="_blank" rel="noopener noreferrer">Open it in Claude</a>` : ""}${p.paths.map(esc).join(", ")}${p.gone ? ". This folder no longer exists." : ""}${p.known?.length ? `. A project in ${p.known.map((k) => esc(HARNESS[k.tool]) + (k.name ? `, named “${esc(k.name)}”` : "")).join(" and ")}.` : ""}</p>
      <div class="tools find"><span class="dim">See only this project in</span>${see("board", "Board")}${see("timeline", "Timeline")}${see("connections", "Connections")}${see("table", "Table")}</div></div>
    <div class="split">
      <div class="stack">
        ${panel("pj-agents", claude ? "Threads and their sessions" : "Sessions and subagents", own.length ? `${plural(own.length, "session")}, ${plural(agentCount, "subagent")}.` : "", sessions + elsewhere || none("No session of this project in this period."))}
        ${guests ? panel("pj-guests", "Sessions from other projects", "They worked in this folder too. Their tokens and cost count for the project they started in.", guests) : ""}
        ${panel("pj-said", "Your messages that cost most", "", !said ? loadingText : said.slice(0, 5).map(promptRow).join("") || none("No messages in this period."), said?.length ? see("messages", "All messages") : "")}
      </div>
      <div class="stack">
        ${claude ? "" : panel("pj-parts", packages ? "Packages in this project" : "Folders worked in", parts.length ? "Files are counted over each session’s whole life." : "", partRows || none("No files edited here."))}
        ${panel("pj-links", claude ? "Folders it worked in" : "Works with other projects", "", links || none("No session here worked in another project, or the other way round."))}
        ${panel("pj-made", "Results", commits.length || prs.length ? `${plural(commits.length, "commit")}, ${plural(prs.length, "pull request")} opened.` : "", longList("commits", commits.map(commitRow)) + (prs.length ? `<h4>Pull requests</h4>` + longList("prs", prs.map((u) => `<p><a href="${esc(u)}" target="_blank" rel="noopener noreferrer">${esc(u.replace("https://github.com/", "").replace("/pull/", " #"))}</a></p>`)) : "") || none("No commits seen in this period."))}
        ${panel("pj-risks", "Risky actions", risky?.length ? `${risky.length} in this period, ${risky.filter((r) => r.severe).length} hard to undo.` : "", !risky ? loadingText : risky.slice(0, 5).map(riskRow).join("") || none("None in this period."), risky?.length ? see("risks", "All risky actions") : "")}
        ${claude ? "" : panel("pj-left", "Left behind", "", !left ? loadingText : left.programs.map(programRow).join("") + treeRows(left.trees).replaceAll("<details", `<details data-id="trees"`) || none("No programs or extra Git folders."))}
      </div>
    </div>`;
}
$("#view-projects").addEventListener("click", (e) => {
  const k = e.target.closest("[data-helpers]")?.dataset.helpers;
  if (k) { if (!helpers.delete(k)) helpers.add(k); return render(); }
  if (e.target.closest("[data-fold]")) { more.agents = Infinity; render(); }
});

// Board. Columns follow the status each agent reports, so nothing is dragged.
const COLUMNS = [
  ["Needs you", needsYou, "Nothing is waiting for you."],
  ["Working", isActive, "No agent is working."],
  ["Your turn", (s) => s.state === "idle" || s.state === "unknown", "No reply is waiting."],
  ["Finished", STATS.finished, "Nothing finished in this period."],
  ["Failed earlier", (s) => s.state === "failed" && !needsYou(s), "No earlier failures."],
];
const perSession = (used, field) => {
  const out = {};
  for (const h of used) out[h.session] = (out[h.session] || 0) + h[field];
  return out;
};
const columnOf = (s) => COLUMNS.findIndex(([, has]) => has(s));
let placed = null;
function renderBoard(sel) {
  const board = $("#view-board");
  if (!board.children.length) {
    board.innerHTML = COLUMNS.map(([name], i) => `<section class="lane" data-lane="${i}" aria-labelledby="lane-${i}">
      <div class="lane-head"><h2 id="lane-${i}">${name}</h2><b></b><span class="dim"></span></div><div class="cards"></div><p class="empty"></p></section>`).join("");
  }
  const tokens = perSession(sel.used, "output");
  const next = new Map(sel.sessions.map((s) => [key(s), columnOf(s)]));
  const draw = () => COLUMNS.forEach(([, , empty], i) => {
    const lane = board.children[i];
    const cards = sel.sessions.filter((s) => next.get(key(s)) === i);
    lane.querySelector("b").textContent = cards.length;
    lane.querySelector(".dim").textContent = cards.length ? `${num(cards.reduce((n, s) => n + (tokens[key(s)] || 0), 0))} tokens` : "";
    lane.querySelector(".empty").textContent = cards.length ? "" : empty;
    sync(lane.querySelector(".cards"), cards, "button", "card", (s) => `
      <span class="goal">${esc(s.title)}</span>
      ${i < 2 || s.state === "failed" ? `<span class="doing">${esc(running(s))}</span>` : ""}
      ${outcome(s) ? `<span class="doing">${outcome(s)}</span>` : ""}
      <span class="meta">${tool(s)}<span>${esc(s.project || "Unknown project")}</span></span>
      <span class="meta"><span>${esc(ago(s.lastEvent))}</span><span>${num(tokens[key(s)])} tokens</span>${i < 2 ? loadOf(s) : ""}</span>`);
  });
  // When an agent changes status, its card travels to the new column.
  const moved = placed && !calm.matches && document.startViewTransition && !document.querySelector("dialog[open]")
    ? [...next].filter(([k, col]) => placed.has(k) && placed.get(k) !== col).map(([k]) => k) : [];
  placed = next;
  if (!moved.length) return draw();
  const name = (on) => moved.forEach((k, i) => {
    const el = board.querySelector(`[data-key="${CSS.escape(k)}"]`);
    if (el) el.style.viewTransitionName = on ? "moved-" + i : "";
  });
  name(true);
  document.startViewTransition(() => { draw(); name(true); }).finished.finally(() => name(false));
}

// Timeline
const opened = new Set(); // sessions with their subagents listed
let axis = null; // the drawn range, for the pointer
function renderTimeline(sel) {
  const days = Array.from({ length: +state.days === 1 ? 2 : +state.days }, (_, i) => dateOf(midnight(i))); // latest first
  const on = days.includes(state.on) ? state.on : "";
  const start = on ? midnight(days.indexOf(on)) : sel.from;
  const next = new Date(start);
  next.setDate(next.getDate() + 1);
  let from = +start, to = on ? +next : Date.now();
  $("#time-h").textContent = on ? dayText(start, { weekday: "long", month: "long", day: "numeric" }) : state.days === "1" ? "Last 24 hours" : `Last ${state.days} days`;
  $("#time-prev").disabled = on === days.at(-1);
  $("#time-next").disabled = !on || on === days[0];
  $("#time-all").disabled = !on;
  const list = tracks ? timeRows(sel.sessions, tracks, from, to, key) : [];
  const busy = crowd(list);
  const add = (f) => list.reduce((n, r) => n + r[f], 0);
  const agents = list.reduce((n, r) => n + r.agents.length, 0);
  $("#time-sum").textContent = !tracks ? "Reading the timeline…" : !list.length ? ""
    : `${plural(list.length, "session")}${agents ? ` and ${plural(agents, "subagent")}` : ""} did ${long(add("working") + add("helped"))} of work in ${long(busy.busy)}. `
      + `At most ${busy.peak} worked at once, ${dayText(new Date(busy.at), { weekday: "short" })} ${clock(busy.at)}. `
      + (add("waiting") ? `They waited ${long(add("waiting"))} for your answers. ` : "") + (add("quiet") + add("agentsQuiet") ? `${long(add("quiet") + add("agentsQuiet"))} passed mid-task with no output.` : "");
  $("#time-empty").hidden = !tracks || list.length > 0 || !sel.sessions.length;
  $("#lanes").hidden = !list.length;
  if (!list.length) return;
  if (on) { // only the hours with something in them
    const spans = list.flatMap((r) => [r, ...r.agents]).flatMap((x) => x.spans);
    from = new Date(Math.min(...spans.map((s) => s.from))).setMinutes(0, 0, 0); // local hours: some zones are half an hour off
    to = new Date(Math.max(...spans.map((s) => s.to)) + HOUR - 1).setMinutes(0, 0, 0);
  }
  axis = { from, to, list: new Map() };

  const at = (t) => 100 * (t - from) / (to - from);
  const ticks = [];
  if (on || state.days === "1") {
    const t = new Date(from);
    const step = Math.ceil((to - from) / HOUR / 8);
    for (; +t <= to; t.setHours(t.getHours() + step)) ticks.push(`<span style="left:${at(+t)}%">${clock(+t)}</span>`);
  } else {
    for (let i = days.length - 1; i >= 0; i--) ticks.push(`<button data-on="${days[i]}" style="left:${at(+midnight(i))}%;width:${100 / days.length}%" title="Show only this day">${shortDay(midnight(i))}</button>`);
  }
  const lane = (id, spans, kind = "") => {
    axis.list.set(id, spans);
    return `<svg class="lane-bar ${kind}" data-lane-id="${esc(id)}" viewBox="0 0 1000 10" preserveAspectRatio="none" aria-hidden="true">${bar(spans, from, to)}</svg>`;
  };
  const tasks = new Map((network?.subagents || []).map((a) => [a.id, a.task]));
  const scroll = $("#lanes").scrollTop;
  const focused = document.activeElement?.closest?.("#lanes [data-key], #lanes [data-open], #lanes [data-on]");
  const again = focused && ["key", "open", "on"].filter((k) => focused.dataset[k]).map((k) => `[data-${k}="${CSS.escape(focused.dataset[k])}"]`)[0];
  const before = $("#lanes")._html;
  put("#lanes", `<div class="lane-row axis"><span class="dim">Working at once, up to ${busy.peak}</span><div class="plot"><svg class="crowd" viewBox="0 0 1000 40" preserveAspectRatio="none" aria-hidden="true"><path d="${area(busy, from, to)}"/></svg><div class="ticks">${ticks.join("")}</div></div><span></span></div>`
    + list.map((r) => {
      const k = key(r.s);
      const words = [r.working && `worked ${long(r.working)}`, r.waiting && `waited ${long(r.waiting)}`, r.quiet && `quiet ${long(r.quiet)}`].filter(Boolean).join(", ") || "only subagents worked";
      const show = opened.has(k);
      return `<div class="lane-row"><div class="who"><button class="goal" data-key="${esc(k)}" title="${esc(r.s.title)}">${esc(r.s.title)}</button>
        <span class="meta">${status(r.s)}<span class="kind">${esc(r.s.project || "Unknown project")}</span></span></div>
        <div class="plot">${lane(k, r.spans)}${r.agents.length && !show ? lane(k + " agents", r.agents.flatMap((a) => a.spans), "helper") : ""}</div>
        <div class="took"><span>${words}</span>${r.agents.length ? `<button class="link" data-open="${esc(k)}" aria-expanded="${show}">${show ? "Hide" : "Show"} ${plural(r.agents.length, "subagent")}</button>` : ""}</div></div>`
        + (show ? r.agents.map((a) => `<div class="lane-row sub-row"><span class="who"><button class="goal" data-key="${esc(r.s.harness)}:${esc(a.id)}" title="${esc(tasks.get(a.id) || "")}">${esc(tasks.get(a.id) || "Subagent")}</button></span><div class="plot">${lane(a.id, a.spans, "helper")}</div><span class="took">worked ${long(a.spans.reduce((n, s) => n + (s.kind === "working" ? s.to - s.from : 0), 0))}</span></div>`).join("") : "");
    }).join(""));
  if ($("#lanes")._html === before) return;
  $("#lanes").scrollTop = scroll;
  if (again) $("#lanes " + again)?.focus({ preventScroll: true });
}
const clock = (t) => { const d = new Date(t); return `${pad(d.getHours())}:${pad(d.getMinutes())}`; };
const long = (ms) => { const m = Math.round(ms / 60e3); return m < 1 ? "under 1m" : m < 60 ? m + "m" : `${Math.floor(m / 60)}h ${m % 60}m`; };
const SPAN = { working: "Working", waiting: "Waiting for your answer", quiet: "No output" };
$("#lanes").addEventListener("pointermove", (e) => {
  const el = e.target.closest("[data-lane-id]");
  if (!el) return tip(null);
  const r = el.getBoundingClientRect();
  const t = axis.from + (axis.to - axis.from) * (e.clientX - r.left) / r.width;
  const near = (axis.to - axis.from) * 4 / r.width; // four pixels of grace
  const s = axis.list.get(el.dataset.laneId)?.find((x) => t >= x.from - near && t <= x.to + near);
  if (!s) return tip(null);
  tip({ dataset: { tip: `${SPAN[s.kind]}, ${long(s.to - s.from)}\n${dayText(new Date(s.from))}, ${clock(s.from)} to ${clock(s.to)}` },
    getBoundingClientRect: () => ({ left: e.clientX, width: 0, top: r.top }) });
});
$("#lanes").addEventListener("pointerleave", () => tip(null));
$("#lanes").addEventListener("click", (e) => {
  const day = e.target.closest("[data-on]")?.dataset.on;
  if (day) return set({ on: day });
  const bar = e.target.closest("[data-lane-id]")?.dataset.laneId; // a session, its folded subagents, or one subagent
  if (bar && !bar.endsWith(" agents")) {
    const k = bar.includes(":") ? bar : network?.subagents.find((a) => a.id === bar)?.session.split(":")[0] + ":" + bar;
    setURL(k, "pushState");
    return showInspector(k);
  }
  const k = bar ? bar.slice(0, -" agents".length) : e.target.closest("[data-open]")?.dataset.open;
  if (!k) return;
  if (!opened.delete(k)) opened.add(k);
  render();
});
const moveDay = (by) => {
  const d = state.on ? new Date(state.on + "T00:00") : midnight(-1);
  d.setDate(d.getDate() + by);
  set({ on: dateOf(d) });
};
$("#time-prev").addEventListener("click", () => moveDay(-1));
$("#time-next").addEventListener("click", () => moveDay(1));
$("#time-all").addEventListener("click", () => set({ on: "" }));

// Connections
const expanded = new Set(); // sessions with all their subagents shown
function renderConnections(sel) {
  if (!network) return put("#net-summary", "Reading connections…");
  const tokens = perSession(sel.used, "output");
  const list = groups(sel.sessions, network, sel.from, key);
  const live = (g) => g.nodes.some((n) => isActive(n.s) || n.agents.some((a) => a.state === "running"));
  const last = (g) => Math.max(...g.nodes.map((n) => +new Date(n.s.lastEvent)));
  list.sort((a, b) => live(b) - live(a) || last(b) - last(a));
  const joined = list.reduce((n, g) => n + g.nodes.length, 0);
  const agents = list.reduce((n, g) => n + g.nodes.reduce((m, x) => m + x.agents.length, 0), 0);
  put("#net-summary", sel.sessions.length ? `${plural(joined, "session")} worked with others, using ${plural(agents, "subagent")}. ${plural(sel.sessions.length - joined, "session")} worked alone and ${sel.sessions.length - joined === 1 ? "is" : "are"} not drawn.` : "");
  $("#net-legend").hidden = !list.length;
  const focused = document.activeElement?.closest?.("#nets [data-key], #nets [data-more]");
  const again = focused && (focused.dataset.key ? `[data-key="${CSS.escape(focused.dataset.key)}"]` : `[data-more="${CSS.escape(focused.dataset.more)}"]`);
  const scrolls = Object.fromEntries([...document.querySelectorAll("#nets .stage-scroll")].map((el) => [el.parentElement.dataset.group, el.scrollLeft]));
  const before = $("#nets")._html;
  put("#nets", list.map((g) => {
    const projects = [...new Set(g.nodes.map((n) => n.s.project || "Unknown project"))].join(", ");
    const n = g.nodes.reduce((m, x) => m + x.agents.length, 0);
    return `<section class="cluster" data-group="${esc(g.id)}"><h2>${esc(projects)}</h2>
      <p class="dim">${plural(g.nodes.length, "session")}${n ? `, ${plural(n, "subagent")}` : ""}, ${num(g.nodes.reduce((m, x) => m + (tokens[key(x.s)] || 0), 0))} tokens written</p>
      ${draw(g, expanded, { key, esc, num, status, tool, plural, tokens, active: isActive })}</section>`;
  }).join(""));
  if ($("#nets")._html === before) return;
  document.querySelectorAll("#nets .stage-scroll").forEach((el) => { el.scrollLeft = scrolls[el.parentElement.dataset.group] || 0; });
  if (again) $("#nets " + again)?.focus({ preventScroll: true });
}
$("#nets").addEventListener("click", (e) => {
  const k = e.target.closest("[data-more]")?.dataset.more;
  if (!k) return;
  if (!expanded.delete(k)) expanded.add(k);
  render();
});
// Pointing at a card lights up its own links.
for (const type of ["pointerover", "focusin"]) $("#nets").addEventListener(type, (e) => {
  const el = e.target.closest(".node, .agent");
  const id = el?.dataset.id || el?.dataset.key;
  document.querySelectorAll("#nets .edge").forEach((p) => p.classList.toggle("lit", Boolean(id) && (p.dataset.a === id || p.dataset.b === id)));
});

// Table
const ORDER = Object.keys(STATE);
const FIELDS = [
  ["state", "Status", (s) => ORDER.indexOf(s.state), "asc"],
  ["goal", "Goal", (s) => s.title.toLowerCase(), "asc"],
  ["tool", "Tool", (s) => HARNESS[s.harness], "asc"],
  ["project", "Project", (s) => (s.project || "").toLowerCase(), "asc"],
  ["model", "Latest model", (s) => s.model || "", "asc"],
  ["turns", "Your messages", (s) => s.period.turns, "desc"],
  ["out", "Tokens written", (s) => s.period.output, "desc"],
  ["cost", "Estimated cost", (s) => s.period.costUsd, "desc"],
  ["result", "Results", (s) => results[key(s)]?.commits.length || 0, "desc"],
  ["last", "Last activity", (s) => +new Date(s.lastEvent), "desc"],
];
function renderTable(sel) {
  const [, , value] = FIELDS.find(([id]) => id === state.sort) || FIELDS.at(-1);
  const sign = state.dir === "asc" ? 1 : -1;
  // Like every total on the page, these count the chosen period, not the session's whole life.
  const by = Object.fromEntries(["turns", "output", "costUsd"].map((f) => [f, perSession(sel.used, f)]));
  const rows = sel.sessions.map((s) => ({ ...s, period: Object.fromEntries(Object.keys(by).map((f) => [f, by[f][key(s)] || 0])) })).sort((a, b) => {
    const x = value(a), y = value(b);
    return x < y ? -sign : x > y ? sign : new Date(b.lastEvent) - new Date(a.lastEvent);
  });
  put("#sort", FIELDS.map(([id, name]) => `<th scope="col" class="c-${id}"${id === state.sort ? ` aria-sort="${state.dir}ending"` : ""}><button data-sort="${id}">${name}</button></th>`).join(""));
  $("#sessions").hidden = !rows.length;
  const max = Math.max(1, ...rows.map((s) => s.period.output));
  sync($("#rows"), rows, "tr", "", (s) => `
    <td>${status(s)}</td>
    <td class="c-goal"><button>${esc(s.title)}</button></td>
    <td class="c-tool">${tool(s)}</td>
    <td class="c-project">${esc(s.project || "Unknown")}</td>
    <td class="c-model">${esc(s.model || "Unknown")}</td>
    <td class="c-turns n">${s.period.turns}</td>
    <td class="c-out n">${num(s.period.output)}<span class="track"><i style="transform:scaleX(${s.period.output / max})"></i></span></td>
    <td class="c-cost n">${costMissing(s) ? "Not logged" : money(s.period.costUsd)}</td>
    <td class="c-result">${outcome(s) || '<span class="dim">None seen</span>'}</td>
    <td class="c-last n">${esc(ago(s.lastEvent))}</td>`);
}
$("#sort").addEventListener("click", (e) => {
  const id = e.target.closest("[data-sort]")?.dataset.sort;
  if (!id) return;
  const natural = FIELDS.find((f) => f[0] === id)[3];
  set({ sort: id, dir: id !== state.sort ? natural : state.dir === "asc" ? "desc" : "asc" });
  $(`[data-sort=${id}]`).focus();
});

// Messages, hidden work and risky actions are only loaded while their screen is open.
const extra = {}; // what the server last said, by screen
const loadedAt = {};
const PATH = { messages: "prompts", hidden: "hidden", risks: "risks", projects: "projects" };
async function loadExtra(view) {
  if (Date.now() - (loadedAt[view] || 0) < 10e3) return;
  loadedAt[view] = Date.now();
  try {
    extra[view] = await (await fetch("/api/" + PATH[view])).json();
    if (state.view === view || state.view === "projects") render();
  } catch { loadedAt[view] = 0; }
}
const talk = createTalk({ esc, when, find, toolName: (t) => toolName(t), plural });
const inPeriod = (sel) => {
  const by = new Map(sel.sessions.map((s) => [key(s), s]));
  return (x) => by.has(x.session) && new Date(x.at) >= sel.from;
};
const more = { messages: 40, risks: 60, agents: 12 };
const where = (s) => `<span class="meta">${tool(s)}<span>${esc(projectOf(s))}</span>${claudeKey(s) ? `<span>Started by ${esc(nameOf(claudeKey(s)))}</span>` : ""}</span>`;
const loadingText = `<p class="empty">Reading…</p>`;

let promptSort = "cost";
function renderMessages(sel) {
  loadExtra("messages");
  if (!extra.messages) return put("#prompts", loadingText);
  const list = extra.messages.filter(inPeriod(sel));
  const total = sum(list, "costUsd");
  if (promptSort === "cost") list.sort((a, b) => b.costUsd - a.costUsd || b.output - a.output);
  put("#prompts-note", list.length ? `${plural(list.length, "message")} from you, ${money(total)} estimated. Each one includes everything done until your next message, subagents too.` : "");
  put("#prompts", list.slice(0, more.messages).map(promptRow).join("") || `<p class="empty">No messages in this period.</p>`);
  $("#prompts-more").hidden = list.length <= more.messages;
}
const promptRow = (p) => {
    const s = find(p.session);
    const why = [plural(p.steps, "step"), p.agents && plural(p.agents, "subagent"), `${num(p.input)} tokens read`, `${num(p.output)} written`].filter(Boolean).join(", ");
    return `<button class="row" data-talk="${esc(p.session)}" data-from="${p.offset}">
      <span class="goal">${esc(p.text || "Message without text")}</span>
      <span class="value">${costMissing(s) ? "Not logged" : money(p.costUsd)}</span>
      <span class="doing">${why}</span><span class="doing dim">${esc(s.title)}</span>
      <span class="meta">${tool(s)}<span>${esc(projectOf(s))}</span><span>${esc(when(p.at))}</span></span></button>`;
};
let searching = null;
$("#find").addEventListener("submit", async (e) => {
  e.preventDefault();
  const q = $("#find-text").value.trim();
  if (q.length < 2) return void ($("#find-note").textContent = "Type at least two letters.");
  searching?.abort();
  const mine = (searching = new AbortController());
  $("#find-note").textContent = "Searching…";
  try {
    const all = await (await fetch("/api/search?" + new URLSearchParams({ q }), { signal: mine.signal })).json();
    const found = all.filter((m) => { const s = find(m.session); return s && allowed(s); });
    $("#find-note").textContent = !found.length ? "No message holds all these words."
      : all.length === 100 ? "The latest 100 matches. Add a word to narrow them." : `${plural(found.length, "match", "matches")}, latest first.`;
    const WHO = { prompt: "You", reply: "Agent", tool: "Command", result: "Result", thinking: "Thinking", auto: "Automatic", note: "Note" };
    put("#found", found.map((m) => {
      const s = find(m.session);
      return `<button class="row" data-talk="${esc(m.subagent ? s.harness + ":" + m.subagent : m.session)}" data-from="${m.offset}">
        <span class="goal">${esc(s.title)}</span><span class="when">${esc(when(m.at))}</span>
        <span class="doing"><b>${WHO[m.kind]}</b> ${esc(m.text)}</span>${where(s)}</button>`;
    }).join(""));
  } catch (err) {
    if (err.name !== "AbortError") $("#find-note").textContent = "The search did not finish. Try again.";
  }
});

function renderHidden() {
  loadExtra("hidden");
  const h = extra.hidden;
  if (!h) return ["#bg", "#progs", "#queue", "#trees"].forEach((id) => put(id, loadingText));
  const shown = (k) => { const s = find(k); return s && allowed(s) ? s : null; };
  put("#bg-note", "Started by an agent that then went on with other work." + (h.noEnd ? ` ${plural(h.noEnd, "other")} never logged an end and ${h.noEnd === 1 ? "is" : "are"} not running now.` : ""));
  put("#bg", h.background.filter((b) => shown(b.session)).map((b) => {
    const s = shown(b.session);
    return `<button class="row" data-key="${esc(b.session)}"><span class="goal">${esc(b.what || b.command)}</span><span class="when">for ${span(age(b.at))}</span>
      ${b.what ? `<code class="doing">${esc(b.command)}</code>` : ""}<span class="doing dim">${esc(s.title)}</span>${where(s)}</button>`;
  }).join("") || `<p class="empty">No agent has a command running in the background.</p>`);
  put("#queue", h.queued.filter((q) => shown(q.session)).map((q) => {
    const s = shown(q.session);
    return `<button class="row" data-key="${esc(q.session)}"><span class="goal">${esc(s.title)}</span><span class="when">${plural(q.count, "message")}</span>${where(s)}</button>`;
  }).join("") || `<p class="empty">Nothing is waiting.</p>`);
  const here = (name) => !hidden.has(name) && (!state.project || name === state.project || state.project.startsWith("claude:"));
  put("#progs", h.programs.filter((p) => here(p.project)).map(programRow).join("") || `<p class="empty">None found.</p>`);
  put("#trees", treeRows(h.worktrees.filter((w) => here(w.repo))) || `<p class="empty">None found.</p>`);
}
const programRow = (p) => `<div class="row"><code class="goal">${esc(p.command)}</code><span class="when">for ${esc(runFor(p.for))}</span>
      <span class="doing">${p.orphan ? "No app or terminal owns it" : "Started by an app or terminal that is open"}${p.ports.length ? `, listening on port ${p.ports.join(", ")}` : ""}</span>
      <span class="meta"><span>${esc(p.folder)}</span><span>${load(p)}</span><span>Process ${p.pid}</span></span></div>`;
function treeRows(worktrees) {
  const repos = worktrees.reduce((m, w) => m.set(w.repo, [...(m.get(w.repo) || []), w]), new Map());
  return [...repos].map(([repo, list]) => {
    const gone = list.filter((w) => w.gone).length;
    return `<details class="commit"><summary><b>${esc(repo)}</b><span class="dim">${plural(list.length, "folder")}${gone ? `, ${gone} already deleted but still listed by Git` : ""}</span></summary>
      ${list.map((w) => `<p class="file">${esc(w.path)}<span class="dim">${esc(w.branch || "no branch")}${w.gone ? ", folder deleted" : ""}</span></p>`).join("")}</details>`;
  }).join("");
}
// ps writes [[days-]hours:]minutes:seconds
function runFor(text) {
  const [days, rest] = text.includes("-") ? text.split("-") : [0, text];
  return span((+days * 86400 + rest.split(":").reduce((n, x) => n * 60 + +x, 0)) * 1e3);
}

let riskLevel = "all";
function renderRisks(sel) {
  loadExtra("risks");
  if (!extra.risks) return put("#risks", loadingText);
  const all = extra.risks.filter(inPeriod(sel));
  const list = riskLevel === "severe" ? all.filter((r) => r.severe) : all;
  const kinds = new Map();
  for (const r of list) kinds.set(r.kind, (kinds.get(r.kind) || 0) + 1);
  put("#risk-kinds", [...kinds].sort((a, b) => b[1] - a[1]).map(([k, n]) => `<span><b>${n}</b> ${esc(k.toLowerCase())}</span>`).join(""));
  put("#risks", list.slice(0, more.risks).map(riskRow).join("") || `<p class="empty">None in this period.</p>`);
  $("#risks-more").hidden = list.length <= more.risks;
}
const riskRow = (r) => {
    const s = find(r.session);
    return `<button class="row" data-key="${esc(r.subagent ? s.harness + ":" + r.subagent : r.session)}"><span class="goal${r.severe ? " severe" : ""}">${esc(r.kind)}${r.severe ? ", hard to undo" : ""}</span><span class="when">${esc(when(r.at))}</span>
      <code class="doing">${esc(r.command)}</code>
      <span class="doing dim">${r.result === "failed" ? "It failed or was refused. " : r.result ? "" : "No result seen. "}${r.subagent ? "By a subagent of " : ""}${esc(s.title)}</span>${where(s)}</button>`;
};
for (const [id, view, pick] of [["#prompt-sort", "messages", (v) => { promptSort = v; }], ["#risk-level", "risks", (v) => { riskLevel = v; }]]) {
  $(id).addEventListener("click", (e) => {
    const value = e.target.closest("button")?.dataset.value;
    if (!value) return;
    pick(value);
    for (const b of $(id).children) b.setAttribute("aria-pressed", b.dataset.value === value);
    render();
  });
}
for (const [id, view] of [["#prompts-more", "messages"], ["#risks-more", "risks"]]) $(id).addEventListener("click", () => { more[view] += 100; render(); });

// Inspector. The URL is the source of truth, so Back closes it.
const urlSession = () => new URL(location.href).searchParams.get("session");
function setURL(k, method) {
  const url = new URL(location.href);
  if (k) url.searchParams.set("session", k);
  else url.searchParams.delete("session");
  history[method]({}, "", url);
}
// find returns a session, or a subagent in the same shape.
function find(k) {
  const s = snap.sessions.find((x) => key(x) === k);
  if (s) return s;
  const a = network?.subagents.find((x) => x.session.split(":")[0] + ":" + x.id === k);
  const parent = a && snap.sessions.find((x) => key(x) === a.session);
  return parent && { ...a, harness: parent.harness, title: a.task, project: parent.project, of: a.session, kind: a.type, outputTokens: a.output,
    ...(detail?.id === a.id ? { inputTokens: detail.inputTokens, cacheTokens: detail.cacheTokens, activity: detail.activity } : {}) };
}
function showInspector(k) {
  if (!find(k)) return;
  open = k;
  detail = null;
  $("#stop-btn").hidden = $("#open-link").hidden = $("#copy-cmd").hidden = true;
  $("#stop-result").textContent = $("#open-note").textContent = "";
  $("#insp-events").innerHTML = "";
  refreshInspector();
  if (!$("#inspector").open) $("#inspector").showModal();
}
function followURL() {
  const k = urlSession();
  if (k && snap) showInspector(k);
  else if ($("#inspector").open) $("#inspector").close();
}
async function refreshInspector() {
  const s = find(open);
  if (!s) return;
  fillInspector(s);
  if (!s.of) offerStop(s);
  if (detail && detail.lastEvent === s.lastEvent) return;
  const k = open;
  try {
    const res = await fetch("/api/session?" + new URLSearchParams({ harness: s.harness, id: s.id }));
    if (!res.ok || open !== k) return;
    detail = await res.json();
    fillInspector(find(k));
  } catch { /* offline: the header already says so, and the next update retries */ }
}

// Stop. The server checks the confirmed process again before it acts.
let target = null;
async function findProcess(s) {
  if (s.harness !== "claude-code") return null;
  const res = await fetch("/api/process?" + new URLSearchParams({ id: s.id }));
  return res.ok ? res.json() : null;
}
async function offerStop(s) {
  const k = key(s);
  const proc = await findProcess(s).catch(() => null);
  if (open === k) $("#stop-btn").hidden = !proc;
}
$("#stop-btn").addEventListener("click", async () => {
  const s = snap.sessions.find((x) => key(x) === open);
  if (!s) return;
  $("#stop-result").textContent = "";
  const proc = await findProcess(s).catch(() => null);
  if (open !== key(s)) return;
  if (!proc) {
    $("#stop-btn").hidden = true;
    $("#stop-result").textContent = "This session is no longer running.";
    return;
  }
  target = proc;
  $("#stop-h").textContent = `Stop "${s.title}"?`;
  $("#stop-where").textContent = [s.project, proc.app, STATE[s.state]].filter(Boolean).join(", ");
  $("#stop").showModal();
});
$("#stop-yes").addEventListener("click", async () => {
  const proc = target;
  const k = open;
  $("#stop").close();
  $("#stop-btn").disabled = true;
  $("#stop-result").textContent = "Stopping…";
  let text;
  try {
    const res = await fetch("/api/stop", { method: "POST", body: JSON.stringify(proc) });
    if (!res.ok) text = `Not stopped: ${(await res.text()).trim()}.`;
    else if ((await res.json()).exited) text = "Stopped. The saved chat is kept.";
    else text = "Still running after 10 seconds. It was not forced to quit, so close it in its own app.";
  } catch {
    text = "The dashboard did not answer, so the session may or may not have stopped.";
  }
  $("#stop-btn").disabled = false;
  if (open !== k) return;
  $("#stop-result").textContent = text;
  refreshInspector();
});

$("#talk-btn").addEventListener("click", () => talk.show(open));
$("#copy-cmd").addEventListener("click", async () => {
  const command = detail?.open?.command;
  if (!command) return;
  try {
    await navigator.clipboard.writeText(command);
    $("#stop-result").textContent = "Copied. Paste it in a terminal to continue this chat.";
  } catch {
    $("#stop-result").textContent = "Could not copy. Run this in a terminal: " + command;
  }
});
$("#test-alert").addEventListener("click", async () => {
  let text = "The dashboard did not answer.";
  try {
    const res = await fetch("/api/test-alert", { method: "POST" });
    text = res.ok
      ? "Sent. If you saw nothing in 5 seconds, allow Script Editor in System Settings, Notifications, and check Focus."
      : `Not sent: ${(await res.text()).trim()}.`;
  } catch { /* the text already says so */ }
  $("#alert-result").textContent = text;
});

function fillInspector(s) {
  const d = detail || {};
  const go = d.open || {};
  $("#open-link").hidden = !go.url;
  if (go.url) {
    $("#open-link").href = go.url;
    $("#open-link").textContent = `Open in ${go.app}`;
  }
  $("#copy-cmd").hidden = !go.command;
  $("#open-note").textContent = go.note || "";
  $("#insp-state").innerHTML = status(s);
  $("#insp-title").textContent = s.title;
  $("#parent-btn").hidden = !s.of;
  $("#hide-btn").textContent = hidden.has(projectOf(s)) ? "Show this project" : "Hide this project";
  const now = `<span class="dim" id="show-h">Show it in</span>` + placesOf(s).map(([v, name]) => `<button class="btn" data-place="${v}">${name}</button>`).join("");
  put("#show-in", now);
  fillLive(s);
  fillResult(s);
  $("#insp-note").textContent = s.of ? `A subagent of “${find(s.of)?.title}”.${s.state === "running" && s.activity ? ` ${s.activity}.` : ""}` : `${doing(s)}. ${s.stuck ? "It may still be fine, for example during a long build." : BASIS[s.stateBasis] || ""}` +
    (s.goalDerived ? " The goal is your first message, shortened." : "");
  const facts = [
    ["Harness", HARNESS[s.harness]],
    ["Subagent type", s.kind],
    ["Model", s.model],
    ["Project", d.cwd || s.project],
    ["Started by", claudeKey(s) && `${nameOf(claudeKey(s))}, a project in the Claude app`],
    ["Branch", s.gitBranch || d.gitBranch],
    ["Started", when(s.started)],
    ["Last activity", `${when(s.lastEvent)} (${ago(s.lastEvent)})`],
    ["Your messages", !s.of && s.turns],
    ["Subagents running", s.subagents],
    ["Tokens", s.inputTokens && `${num(s.inputTokens)} in (${num(s.cacheTokens)} cached), ${num(s.outputTokens)} out`],
    ["Cost at list price", s.costUsd && "$" + s.costUsd.toFixed(2)],
    [s.of ? "Subagent ID" : "Session ID", s.id],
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
    `<li data-kind="${esc(ev.kind)}"><time>${esc(when(ev.time))}</time>${esc(s.of && ev.label === "You sent a message" ? "Given its task" : ev.label)}${ev.n > 1 ? ` <span class="dim">${ev.n} times</span>` : ""}</li>`
  ).join("") || `<li>${detail ? "Nothing yet" : "Loading…"}</li>`;
}

function fillLive(s) {
  const u = using[s.of || key(s)];
  const calls = (u?.calls || []).filter((c) => !s.of || c.agent === s.id);
  const html = calls.map((c) => `<p><b>${esc(callText(c))}</b><span class="dim">${callText(c) === toolName(c.tool) ? "For" : esc(toolName(c.tool)) + ", for"} ${span(age(c.at))}${c.agent && !s.of ? ", in a subagent" : ""}</span></p>${c.command && c.command !== callText(c) ? `<pre>${esc(c.command)}</pre>` : ""}`).join("")
    + (u?.open && !s.of ? `<p>${load(u)}, with everything it started. 100% is one CPU core.</p>`
      + (u.procs.length ? `<table class="procs"><thead><tr><th>Program</th><th class="n">CPU</th><th class="n">Memory</th><th class="n">Running for</th></tr></thead><tbody>${u.procs.map((p) => `<tr><td>${esc(p.name)}</td><td class="n">${Math.round(p.cpu)}%</td><td class="n">${bytes(p.memory)}</td><td class="n">${esc(p.for)}</td></tr>`).join("")}</tbody></table>` : "") : "");
  $("#insp-live").hidden = !html;
  put("#insp-live > div", html);
}
const MANY = 12;
const fold = (items) => items.slice(0, MANY).join("") + (items.length > MANY ? `<details><summary>Show ${items.length - MANY} more</summary>${items.slice(MANY).join("")}</details>` : "");
function fillResult(s) {
  const all = results[s.of || key(s)];
  const r = all && { ...all, commits: all.commits.filter((c) => !s.of || c.by === s.id) };
  const html = !r ? "" : (r.commits.length ? (s.of ? "" : `<p>${plural(r.commits.length, "commit")} changed ${plural(r.files, "file")}.${lines(r)}</p>`) + fold(r.commits.map((c) => `<details class="commit"><summary><b>${esc(c.title)}</b>
      <span class="dim">${esc(c.hash)} in ${esc(c.repo)}, ${esc(when(c.at))}, ${plural(c.files.length, "file")}</span></summary>${fold(c.files.map((f) => `<p class="file">${esc(f.path)}${lines(f)}</p>`))}</details>`)) : "")
    + (!s.of && r.prs.length ? `<h4>${plural(r.prs.length, "pull request")} opened</h4>${fold(r.prs.map((u) => `<p><a href="${esc(u)}" target="_blank" rel="noopener noreferrer">${esc(u.replace("https://github.com/", "").replace("/pull/", " #"))}</a></p>`))}` : "")
    + (!s.of && r.edited.length ? `<h4>${plural(r.edited.length, "file")} edited, not in ${r.commits.length ? "these commits" : "a commit by this session"}</h4>${fold(r.edited.map((f) => `<p class="file">${esc(f)}</p>`))}` : "");
  $("#insp-result").hidden = !html;
  put("#insp-result > div", html);
}
$("#parent-btn").addEventListener("click", () => {
  const k = find(open)?.of;
  if (!k) return;
  setURL(k, "pushState");
  showInspector(k);
});
$("#hide-btn").addEventListener("click", () => {
  const name = projectOf(find(open));
  hide(name, !hidden.has(name));
  if (hidden.has(name)) $("#inspector").close();
});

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

// Daily summary, from the same hours as the charts and under the same filters.
let daysBack = 0;
const cost = (u, missing) => (u ? `${money(u)}${missing ? " or more" : ""}` : missing ? "cost not logged" : "$0.00");
const usage = (list) => `${num(sum(list, "output"))} tokens written, ${num(sum(list, "input"))} read (${num(sum(list, "cached"))} from cache)`;
function showDay(back) {
  daysBack = Math.min(LAST_DAY, Math.max(0, back));
  const d = midnight(daysBack);
  $("#day-h").textContent = daysBack === 0 ? "Today" : daysBack === 1 ? "Yesterday" : dayText(d, { weekday: "long", month: "long", day: "numeric" });
  $("#day-prev").disabled = daysBack === LAST_DAY;
  $("#day-next").disabled = daysBack === 0;
  const date = dateOf(d);
  const list = select().all.filter((h) => h.hour.startsWith(date));
  const projects = new Map();
  for (const h of list) {
    const s = sessionOf(h);
    if (!s) continue;
    const name = s.project || "Unknown project";
    const p = projects.get(name) || projects.set(name, { hours: [], sessions: new Map() }).get(name);
    p.hours.push(h);
    const mine = p.sessions.get(s) || p.sessions.set(s, []).get(s);
    mine.push(h);
  }
  const sessions = [...projects.values()].flatMap((p) => [...p.sessions.keys()]);
  const missing = sessions.filter(costMissing).length;
  $("#day-total").textContent = sessions.length
    ? `${plural(sessions.length, "session")}. ${usage(list)}. ${cost(sum(list, "costUsd"), missing)}.`
    : "No agent worked on this day.";
  $("#day-note").textContent = !sessions.length ? "" : "Costs are estimates at list price, not what your subscription charged."
    + (missing ? ` ${plural(missing, "session")} logged no cost, so the total is incomplete.` : "");
  const byOutput = (a, b) => sum(b[1].hours || b[1], "output") - sum(a[1].hours || a[1], "output");
  $("#day-projects").innerHTML = [...projects].sort(byOutput).map(([name, p]) => `<section>
    <h3>${esc(name)}</h3>
    <p class="dim">${esc(usage(p.hours))}, ${esc(cost(sum(p.hours, "costUsd"), [...p.sessions.keys()].some(costMissing)))}</p>
    ${[...p.sessions].sort(byOutput).map(([s, h]) => `<button class="row" data-day-key="${esc(key(s))}">
      ${status(s)}<span class="when">${num(sum(h, "output"))} tokens</span><span class="goal">${esc(s.title)}</span>
      <span class="meta">${tool(s)}<span>${plural(sum(h, "turns"), "message")} from you</span></span></button>`).join("")}
  </section>`).join("");
  if (!$("#day").open) $("#day").showModal();
}
$("#day-btn").addEventListener("click", () => snap && showDay(0));
$("#day-prev").addEventListener("click", () => showDay(daysBack + 1));
$("#day-next").addEventListener("click", () => showDay(daysBack - 1));
$("#day-time").addEventListener("click", () => {
  $("#day").close();
  const days = midnight(daysBack) >= since(Number(state.days)) ? state.days : "14";
  set({ view: "timeline", on: dateOf(midnight(daysBack)), days });
});
$("#day-projects").addEventListener("click", (e) => {
  const k = e.target.closest("[data-day-key]")?.dataset.dayKey;
  if (!k) return;
  setURL(k, "pushState");
  showInspector(k); // opens above the summary, so closing it returns here
});

// Controls
for (const [id, field] of [["#view-tabs", "view"], ["#range-chips", "days"], ["#harness-chips", "tool"], ["#metric", "metric"]]) {
  $(id).addEventListener("click", (e) => {
    const value = e.target.closest("button")?.dataset.value;
    if (field === "view") seek = Boolean(state.at);
    if (value) set(field === "days" ? { days: value, on: "" } : { [field]: value });
  });
}
$("#search").addEventListener("input", (e) => set({ q: e.target.value.trim() }));
$("#clear").addEventListener("click", () => {
  $("#search").value = "";
  set({ tool: "all", q: "", status: "", project: "" });
  $("#search").focus();
});
$(".readouts").addEventListener("click", (e) => {
  const stat = e.target.closest("[data-stat]")?.dataset.stat;
  if (stat) set({ status: state.status === stat ? "" : stat });
});
document.addEventListener("click", (e) => {
  const go = e.target.closest("[data-go]")?.dataset.go;
  if (go) return set({ view: go }, "pushState");
  const project = e.target.closest("[data-project]")?.dataset.project;
  if (project != null) {
    more.agents = 12;
    set({ view: "projects", project }, "pushState");
    scrollTo(0, 0);
    return void ($("#project-back") || $("#view-projects button"))?.focus({ preventScroll: true });
  }
  const name = e.target.closest("[data-search]")?.dataset.search;
  if (name) {
    $("#search").value = name;
    set({ q: name });
    return;
  }
  const said = e.target.closest("[data-talk]");
  if (said) return void talk.show(said.dataset.talk, said.dataset.from);
  const day = e.target.closest("[data-day]")?.dataset.day;
  if (day) return showDay(Number(day));
  const k = e.target.closest("[data-key]")?.dataset.key;
  if (k) {
    setURL(k, "pushState");
    showInspector(k);
  }
});
document.addEventListener("keydown", (e) => {
  if (e.key === "/" && !document.querySelector("dialog[open]") && !e.target.matches("input, textarea")) {
    e.preventDefault();
    $("#search").focus();
  }
  if (e.key === "Enter" && e.target.dataset?.day) showDay(Number(e.target.dataset.day));
});
document.querySelectorAll("dialog").forEach((d) => d.addEventListener("click", (e) => {
  if (e.target === d || e.target.closest("[data-close]")) d.close();
}));
$("#inspector").addEventListener("close", () => {
  open = null;
  if (urlSession()) setURL(null, "replaceState");
});
window.addEventListener("popstate", () => {
  Object.assign(state, fromURL());
  $("#search").value = state.q;
  render();
  followURL();
});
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

// Tooltip for chart columns, on hover and on keyboard focus.
function tip(el) {
  const t = $("#tip");
  t.hidden = !el;
  if (!el) return;
  t.textContent = el.dataset.tip;
  const r = el.getBoundingClientRect();
  const x = Math.max(8, Math.min(innerWidth - t.offsetWidth - 8, r.left + r.width / 2 - t.offsetWidth / 2));
  t.style.transform = `translate(${x}px, ${Math.max(8, r.top - t.offsetHeight + 4)}px)`;
}
for (const type of ["pointerover", "focusin"]) document.addEventListener(type, (e) => tip(e.target.closest?.("[data-tip]")));
document.addEventListener("focusout", () => tip(null));
document.addEventListener("scroll", () => tip(null), { passive: true });

let resized = 0;
window.addEventListener("resize", () => {
  cancelAnimationFrame(resized);
  resized = requestAnimationFrame(render);
});

// Live data
const live = new EventSource("/api/events");
const fresh = (text, stale) => {
  $("#freshness").textContent = text;
  $("#freshness").classList.toggle("stale", stale);
};
let usageAt = 0, resultsAt = 0;
async function loadUsage() {
  if (Date.now() - usageAt < 10e3) return;
  usageAt = Date.now();
  try {
    [hours, network, tracks] = await Promise.all(["usage", "network", "timeline"].map(async (p) => (await fetch("/api/" + p)).json()));
    addModels();
    render();
    if (urlSession() && !open) followURL(); // a subagent is only known now
    if (Date.now() - resultsAt > 60e3) {
      resultsAt = Date.now();
      results = await (await fetch("/api/results")).json();
      render();
    }
  } catch {
    usageAt = resultsAt = 0; // the next update retries
  }
}
// Search finds a session by any model it used, not only its latest.
function addModels() {
  const used = {};
  for (const h of hours) if (h.model) (used[h.session] ||= new Set()).add(h.model);
  for (const s of snap.sessions) s.used = [...(used[key(s)] || [])];
}
live.addEventListener("snapshot", (e) => {
  const first = !snap || snap.loading;
  snap = JSON.parse(e.data);
  addModels();
  fresh(snap.loading ? "Reading logs…" : "Live", false);
  render();
  if (!snap.loading) loadUsage();
  talk.refresh();
  if (first) { followURL(); loadLive(); }
});
live.onerror = () => fresh("Disconnected, retrying", true);
setInterval(() => { if (!document.hidden) render(); }, 20e3); // keeps "5m ago" honest
