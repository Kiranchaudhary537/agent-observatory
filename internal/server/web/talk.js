// The conversation of one session or subagent, read from its log on demand.
import { markdown } from "./markdown.js";

const $ = (sel) => document.querySelector(sel);
const FROM = { prompt: "You", reply: "Agent", thinking: "Thinking", note: "" };

// create needs the page's own helpers: esc, when, find, toolName and plural.
export function createTalk({ esc, when, find, toolName, plural }) {
  let key = null, page = null, busy = false, reply = null, timer = 0;
  const box = $("#talk-list"), dialog = $("#talk");
  const query = (s, more) => "/api/conversation?" + new URLSearchParams({ harness: s.harness, id: s.id, ...more });
  const cut = (m) => (m.cut ? `<p class="dim">${m.cut.toLocaleString("en")} more characters are not shown.</p>` : "");

  const made = new WeakMap(); // Markdown by message, because a live chat is drawn again and again
  const prose = (m) => {
    if (!made.has(m)) made.set(m, markdown(m.text));
    return `<div class="md">${made.get(m)}</div>`;
  };
  const brief = (text) => esc(text.split("\n").find((l) => l.trim())?.slice(0, 140) || "");
  const fold = (id, kind, summary, body, bad) => `<details class="msg" data-id="${esc(id)}" data-kind="${kind}"${bad ? " data-bad" : ""}><summary>${summary}${bad ? ` <span class="failed">failed</span>` : ""}</summary>${body}</details>`;

  function html(messages, subagent) {
    const results = new Map(messages.filter((m) => m.kind === "result").map((m) => [m.call, m]));
    const tools = new Set(messages.filter((m) => m.kind === "tool").map((m) => m.call));
    const out = [];
    let run = []; // tools used one after another fold into one line
    const flush = () => {
      if (run.length > 1) {
        const names = new Map();
        for (const t of run) names.set(t.name, (names.get(t.name) || 0) + 1);
        const failed = run.filter((t) => t.bad).length;
        out.push(fold("run " + run[0].id, "tool", `<b>${plural(run.length, "step")}</b> ${esc([...names].map(([n, c]) => (c > 1 ? `${n} ${c} times` : n)).join(", "))}${failed ? ` <span class="failed">${failed} failed</span>` : ""}`,
          `<div class="run">${run.map((t) => t.html).join("")}</div>`));
      } else if (run.length) out.push(run[0].html);
      run = [];
    };
    messages.forEach((m) => {
      if (m.kind === "result" && tools.has(m.call)) return; // shown with its tool
      const time = m.at.startsWith("0001") ? "" : `<time>${esc(when(m.at))}</time>`;
      const id = m.call || m.kind + m.at + m.text.slice(0, 20);
      if (m.kind === "tool" || m.kind === "result") {
        const r = m.kind === "tool" ? results.get(m.call) : null, bad = m.bad || r?.bad;
        const name = m.kind === "tool" ? toolName(m.from || "tool") : "Result";
        run.push({ id, name, bad, html: fold(id, "tool", `<b>${esc(name)}</b> ${m.what ? esc(m.what) : brief(m.text)}`,
          `${time}<pre>${esc(m.text)}</pre>${cut(m)}${r ? `<p class="dim">Result</p><pre>${esc(r.text || "(empty)")}</pre>${cut(r)}` : ""}`, bad) });
        return;
      }
      flush();
      if (m.kind === "auto" || m.kind === "system" || m.kind === "thinking") {
        out.push(fold(id, "auto", `<b>${esc(m.from || FROM[m.kind])}</b> ${brief(m.text)}`, time + prose(m) + cut(m)));
        return;
      }
      const who = m.kind === "prompt" ? (subagent ? "Its task" : m.from ? `You, ${m.from}` : "You") : FROM[m.kind];
      out.push(`<article class="msg" data-kind="${esc(m.kind)}"><header><b>${esc(who)}</b>${time}</header>${prose(m)}${cut(m)}</article>`);
    });
    flush();
    return out.join("");
  }
  function draw() {
    const s = find(key);
    const opened = new Set([...box.querySelectorAll("details[open]")].map((el) => el.dataset.id));
    box.innerHTML = html(page.messages, Boolean(s?.of)) || `<p class="empty">Nothing was said here yet.</p>`;
    for (const el of box.querySelectorAll("details")) el.open = opened.has(el.dataset.id);
    $("#talk-earlier").hidden = page.from === 0;
    $("#talk-later").hidden = page.end;
  }
  async function get(more) {
    const s = find(key), k = key;
    if (!s || busy) return null;
    busy = true;
    try {
      const res = await fetch(query(s, more));
      if (k !== key) return null;
      if (!res.ok) throw new Error((await res.text()).trim());
      return await res.json();
    } catch (e) {
      $("#talk-note").textContent = `Could not read the conversation: ${e.message}.`;
      return null;
    } finally { busy = false; }
  }
  async function show(k, from) {
    const s = find(k);
    if (!s) return;
    key = k; page = null; busy = false; reply = null;
    $("#talk-h").textContent = s.title;
    $("#talk-note").textContent = "";
    $("#reply-result").textContent = "";
    $("#reply").hidden = $("#reply-stop").hidden = true;
    $("#reply-why").textContent = "";
    box.innerHTML = `<p class="empty">Reading…</p>`;
    $("#talk-earlier").hidden = $("#talk-later").hidden = true;
    if (!dialog.open) dialog.showModal();
    loadReply();
    const got = await get(from == null ? {} : { from });
    if (!got) return;
    page = got;
    draw();
    dialog.scrollTop = from == null ? dialog.scrollHeight : 0;
  }
  async function earlier() {
    const got = page && await get({ before: page.from });
    if (!got) return;
    const height = dialog.scrollHeight;
    page = { ...page, from: got.from, messages: [...got.messages, ...page.messages] };
    draw();
    dialog.scrollTop += dialog.scrollHeight - height; // keep your place
  }
  async function later() {
    const got = page && await get({ from: page.to });
    if (!got) return;
    if (!got.messages.length) { page = { ...page, to: got.to, end: got.end }; return; }
    const low = dialog.scrollHeight - dialog.scrollTop - dialog.clientHeight < 80;
    const follow = page.end && low;
    page = { ...page, to: got.to, end: got.end, messages: [...page.messages, ...got.messages] };
    draw();
    if (follow) dialog.scrollTop = dialog.scrollHeight;
  }

  // Reply. The server refuses a session that is open elsewhere.
  async function loadReply() {
    const s = find(key), k = key;
    clearTimeout(timer);
    if (!s || s.of) return;
    try {
      const r = await (await fetch("/api/reply?" + new URLSearchParams({ harness: s.harness, id: s.id }))).json();
      if (k !== key || !dialog.open) return;
      const was = reply?.state;
      reply = r.reply;
      const running = reply?.state === "running";
      $("#reply").hidden = !r.can || running;
      $("#reply-stop").hidden = !running;
      $("#reply-why").textContent = r.can || running ? "" : `You cannot reply from here: ${r.why}.`;
      if (running) $("#reply-result").textContent = "Claude Code is working on your reply.";
      else if (was === "running") $("#reply-result").textContent = reply.state === "done" ? "It answered." : `It did not finish. ${reply.note || ""}`;
      if (running) timer = setTimeout(loadReply, 3e3);
      if (page?.end && (running || was === "running")) later();
    } catch { /* offline: the header already says so */ }
  }
  $("#reply").addEventListener("submit", async (e) => {
    e.preventDefault();
    const s = find(key), text = $("#reply-text").value;
    if (!s || !text.trim()) return $("#reply-text").focus();
    $("#reply button").disabled = true;
    let problem = "The dashboard did not answer, so check the conversation before you send it again.";
    try {
      const res = await fetch("/api/reply", { method: "POST", body: JSON.stringify({ harness: s.harness, id: s.id, text }) });
      problem = res.ok ? "" : `Not sent: ${(await res.text()).trim()}.`;
    } catch { /* the text already says so */ }
    $("#reply button").disabled = false;
    $("#reply-result").textContent = problem;
    if (problem) return;
    $("#reply-text").value = "";
    loadReply();
  });
  $("#reply-stop").addEventListener("click", async () => {
    const s = find(key);
    if (s) await fetch("/api/reply/stop?" + new URLSearchParams({ id: s.id }), { method: "POST" }).catch(() => {});
    loadReply();
  });
  $("#talk-earlier").addEventListener("click", earlier);
  $("#talk-later").addEventListener("click", later);
  $("#talk-latest").addEventListener("click", () => show(key));
  for (const kind of ["tool", "auto"]) $("#talk-" + kind).addEventListener("change", (e) => box.classList.toggle("no-" + kind, !e.target.checked));
  dialog.addEventListener("close", () => { key = null; clearTimeout(timer); });

  let seen = "";
  return {
    show,
    // refresh adds what the agent said since, when you are reading the end.
    refresh() {
      const s = key && find(key);
      if (!s || !page?.end || seen === key + s.lastEvent) return;
      seen = key + s.lastEvent;
      later();
      loadReply();
    },
  };
}
