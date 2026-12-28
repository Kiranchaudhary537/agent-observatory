// Lays out connected sessions left to right: what came first, then what grew from it.
const SESSION = { w: 264, h: 88 };
const AGENT = { w: 264, h: 52 };
const GAP = { x: 88, y: 12 };
const FEW = 3; // subagents shown before "Show all"
const KIND = { fork: "Forked from", started: "Started by", message: "Got a message from" };

// groups returns one entry per set of connected sessions, busiest first.
export function groups(sessions, network, from, key) {
  const nodes = new Map(sessions.map((s) => [key(s), { s, agents: [], children: [], parent: null }]));
  for (const a of network.subagents) {
    if (a.state === "running" || new Date(a.lastEvent) >= from) nodes.get(a.session)?.agents.push(a);
  }
  const links = network.links.filter((l) => nodes.has(l.from) && nodes.has(l.to));
  const group = new Map([...nodes.keys()].map((k) => [k, k]));
  const root = (k) => { while (group.get(k) !== k) k = group.get(k); return k; };
  // Each session hangs under one other: what it came from, before who wrote to it.
  const order = ["fork", "started", "message"];
  const sorted = [...links].sort((a, b) => order.indexOf(a.kind) - order.indexOf(b.kind));
  for (const l of sorted) {
    const child = nodes.get(l.to);
    if (!child.parent && root(l.from) !== root(l.to)) {
      child.parent = l;
      nodes.get(l.from).children.push(child);
    }
    group.set(root(l.to), root(l.from));
  }
  const out = new Map();
  for (const [k, n] of nodes) {
    const id = root(k);
    const g = out.get(id) || out.set(id, { id, nodes: [], links: [] }).get(id);
    g.nodes.push(n);
  }
  for (const l of links) out.get(root(l.from)).links.push(l);
  return [...out.values()].filter((g) => g.links.length || g.nodes.some((n) => n.agents.length));
}

// place gives every node a position and returns the size of the whole drawing.
export function place(group, all) {
  let y = 0, width = 0;
  const walk = (n, depth) => {
    n.x = depth * (SESSION.w + GAP.x);
    const top = y;
    // Working agents first, then the newest.
    const agents = [...n.agents].sort((a, b) => (b.state === "running") - (a.state === "running") || new Date(b.started) - new Date(a.started));
    n.shown = all.has(n.key) ? agents : agents.slice(0, FEW);
    n.more = agents.length > FEW;
    const x = n.x + SESSION.w + GAP.x;
    n.spots = n.shown.map((a) => { const at = { a, x, y }; y += AGENT.h + GAP.y; return at; });
    if (n.more) { n.moreAt = { x, y }; y += 36 + GAP.y; }
    if (n.spots.length) width = Math.max(width, x + AGENT.w);
    for (const c of n.children) walk(c, depth + 1);
    const bottom = Math.max(y, top + SESSION.h + GAP.y);
    n.y = top; // level with its first link, so the start of a group is never far down
    y = bottom;
    width = Math.max(width, n.x + SESSION.w);
  };
  for (const n of group.nodes) if (!n.parent) walk(n, 0);
  return { width, height: y - GAP.y };
}

const bend = (x1, x2) => Math.max(x1, x2 + SESSION.w) + 44;
const curve = (x1, y1, x2, y2) => {
  if (x2 <= x1) { // back or sideways: leave and arrive on the right
    const out = bend(x1, x2);
    return `M${x1} ${y1}C${out} ${y1} ${out} ${y2} ${x2 + SESSION.w} ${y2}`;
  }
  const mid = (x1 + x2) / 2;
  return `M${x1} ${y1}C${mid} ${y1} ${mid} ${y2} ${x2} ${y2}`;
};

export function draw(group, all, { key, esc, num, status, tool, plural, tokens, active }) {
  for (const n of group.nodes) n.key = key(n.s);
  const size = place(group, all);
  const at = new Map(group.nodes.map((n) => [n.key, n]));
  const edges = [], signals = [], notes = [];
  const edge = (kind, a, b, live, d) => {
    edges.push(`<path class="edge" data-kind="${kind}" data-a="${esc(a)}" data-b="${esc(b)}"${live ? " data-live" : ""} d="${d}"/>`);
    if (live) signals.push(`<i class="signal" style="offset-path:path('${d}')"></i>`);
  };
  let html = "";
  for (const n of group.nodes) {
    const right = n.x + SESSION.w, middle = n.y + SESSION.h / 2;
    for (const { a, x, y } of n.spots) {
      edge("subagent", n.key, a.id, a.state === "running", curve(right, middle, x, y + AGENT.h / 2));
      html += `<button class="agent" data-id="${esc(a.id)}" data-key="${esc(a.session.split(":")[0])}:${esc(a.id)}" data-state="${esc(a.state)}" style="left:${x}px;top:${y}px" title="${esc(a.task)}">
        <span class="goal">${esc(a.task)}</span>
        <span class="meta">${status(a)}<span>${num(a.output)} tokens</span><span class="kind">${esc(a.type || "")}</span></span></button>`;
    }
    if (n.more) html += `<button class="btn more" data-more="${esc(n.key)}" style="left:${n.moreAt.x}px;top:${n.moreAt.y}px">${all.has(n.key) ? "Show fewer" : `Show all ${n.agents.length} subagents`}</button>`;
    const from = n.parent && at.get(n.parent.from);
    html += `<button class="node" data-key="${esc(n.key)}" data-state="${esc(n.s.state)}" style="left:${n.x}px;top:${n.y}px" title="${esc(n.s.title)}">
      <span class="goal">${esc(n.s.title)}</span>
      <span class="meta">${status(n.s)}${tool(n.s)}</span>
      <span class="meta"><span>${num(tokens[n.key])} tokens</span>${n.agents.length ? `<span>${plural(n.agents.length, "subagent")}</span>` : ""}</span>
      ${from ? `<span class="sr">${KIND[n.parent.kind]} ${esc(from.s.title)}</span>` : ""}</button>`;
  }
  // Two links between the same sessions run side by side.
  const pairs = {};
  for (const l of group.links) {
    const a = at.get(l.from), b = at.get(l.to);
    const pair = [l.from, l.to].sort().join();
    const shift = 14 * (pairs[pair] = (pairs[pair] ?? -1) + 1);
    const y1 = a.y + SESSION.h / 2 + shift, y2 = b.y + SESSION.h / 2 + shift;
    edge(l.kind, l.from, l.to, l.kind !== "fork" && active(b.s), curve(a.x + SESSION.w, y1, b.x, y2));
    if (l.kind === "message") {
      const end = a.x + SESSION.w; // the middle of the curve
      const x = b.x > end ? (end + b.x) / 2 : (end + 6 * bend(end, b.x) + b.x + SESSION.w) / 8;
      notes.push(`<span class="count" style="left:${x}px;top:${(y1 + y2) / 2}px" title="${plural(l.count, "message")}">${l.count}</span>`);
    }
  }
  const wide = size.width + 60;
  return `<div class="stage-scroll"><div class="net" style="width:${wide}px;height:${size.height}px">
    <svg width="${wide}" height="${size.height}" aria-hidden="true">${edges.join("")}</svg>${signals.join("")}${html}${notes.join("")}</div></div>`;
}
