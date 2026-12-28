// The conversation of one session or subagent, read from its log on demand.
const $ = (sel) => document.querySelector(sel);
const FROM = { prompt: "You", reply: "Agent", thinking: "Thinking", note: "" };

// create needs the page's own helpers: esc, when, find, toolName and plural.
export function createTalk({ esc, when, find, toolName, plural }) {
  let key = null, page = null, busy = false, reply = null, timer = 0;
  const box = $("#talk-list"), dialog = $("#talk");
  const query = (s, more) => "/api/conversation?" + new URLSearchParams({ harness: s.harness, id: s.id, ...more });
  const cut = (m) => (m.cut ? `<p class="dim">${m.cut.toLocaleString("en")} more characters are not shown.</p>` : "");

  function html(messages, subagent) {
    const results = new Map(messages.filter((m) => m.kind === "result").map((m) => [m.call, m]));
    const tools = new Set(messages.filter((m) => m.kind === "tool").map((m) => m.call));
    return messages.map((m) => {
      const time = m.at.startsWith("0001") ? "" : `<time>${esc(when(m.at))}</time>`;
      if (m.kind === "tool") {
        const r = results.get(m.call);
        return `<details class="msg" data-kind="tool"${r?.bad ? " data-bad" : ""}><summary><b>${esc(toolName(m.from || "tool"))}</b> ${esc(m.what || m.text.split("\n")[0].slice(0, 140))}${r?.bad ? ` <span class="failed">failed</span>` : ""}</summary>
          ${time}<pre>${esc(m.text)}</pre>${cut(m)}${r ? `<p class="dim">Result</p><pre>${esc(r.text || "(empty)")}</pre>${cut(r)}` : ""}</details>`;
      }
      if (m.kind === "result") {
        if (tools.has(m.call)) return "";
        return `<details class="msg" data-kind="tool"${m.bad ? " data-bad" : ""}><summary><b>Result</b> ${esc(m.text.split("\n")[0].slice(0, 140))}</summary>${time}<pre>${esc(m.text)}</pre>${cut(m)}</details>`;
      }
      if (m.kind === "auto" || m.kind === "system" || m.kind === "thinking") {
        return `<details class="msg" data-kind="auto"><summary><b>${esc(m.from || FROM[m.kind])}</b> ${esc(m.text.split("\n")[0].slice(0, 140))}</summary>${time}<pre class="prose">${esc(m.text)}</pre>${cut(m)}</details>`;
      }
      const who = m.kind === "prompt" ? (subagent ? "Its task" : m.from ? `You, ${m.from}` : "You") : FROM[m.kind];
      return `<article class="msg" data-kind="${esc(m.kind)}"><header><b>${esc(who)}</b>${time}</header><div class="prose">${esc(m.text)}</div>${cut(m)}</article>`;
    }).join("");
  }
  function draw() {
    const s = find(key);
    box.innerHTML = html(page.messages, Boolean(s?.of)) || `<p class="empty">Nothing was said here yet.</p>`;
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
    const opened = new Set([...box.children].map((el, i) => (el.open ? i : -1)));
    const follow = page.end && low;
    page = { ...page, to: got.to, end: got.end, messages: [...page.messages, ...got.messages] };
    draw();
    [...box.children].forEach((el, i) => { if (opened.has(i)) el.open = true; });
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
