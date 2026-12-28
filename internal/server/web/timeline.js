// Turns recorded stretches of time into rows on one shared time axis.
const KINDS = ["working", "waiting", "quiet"];
const clip = (spans, from, to) => spans
  .map((s) => ({ kind: s.kind, from: Math.max(s.from * 1000, from), to: Math.min(s.to * 1000, to) }))
  .filter((s) => s.to > s.from);
const total = (spans, kind) => spans.reduce((n, s) => n + (s.kind === kind ? s.to - s.from : 0), 0);

// without cuts the busy stretches out of the quiet ones: a session waiting for its subagents is not quiet.
const without = (spans, busy) => spans.flatMap((s) => {
  if (s.kind !== "quiet") return [s];
  let left = [s];
  for (const b of busy) left = left.flatMap((x) => (b.to <= x.from || b.from >= x.to ? [x]
    : [{ ...x, to: b.from }, { ...x, from: b.to }].filter((y) => y.to > y.from)));
  return left;
});

// rows returns the sessions that did something between from and to, latest first.
export function rows(sessions, tracks, from, to, key) {
  const byKey = new Map(sessions.map((s) => [key(s), { s, spans: [], agents: [] }]));
  for (const t of tracks) {
    const row = byKey.get(t.session);
    const spans = row ? clip(t.spans, from, to) : [];
    if (!spans.length) continue;
    if (t.subagent) row.agents.push({ id: t.subagent, spans });
    else row.spans.push(...spans);
  }
  const out = [...byKey.values()].filter((r) => r.spans.length || r.agents.length);
  for (const r of out) {
    const all = [r, ...r.agents].flatMap((x) => x.spans);
    r.last = Math.max(...all.map((s) => s.to));
    r.spans = without(r.spans, r.agents.flatMap((a) => a.spans).filter((s) => s.kind === "working"));
    r.agents.sort((a, b) => a.spans[0].from - b.spans[0].from);
    for (const k of KINDS) r[k] = total(r.spans, k);
    r.agentsQuiet = r.agents.reduce((n, a) => n + total(a.spans, "quiet"), 0);
    r.helped = r.agents.reduce((n, a) => n + total(a.spans, "working"), 0);
  }
  return out.sort((a, b) => b.last - a.last);
}

// crowd returns how many agents worked at once, as steps, and the busiest moment.
export function crowd(list) {
  const turns = [];
  for (const r of list) for (const x of [r, ...r.agents]) for (const s of x.spans) {
    if (s.kind === "working") turns.push([s.from, 1], [s.to, -1]);
  }
  turns.sort((a, b) => a[0] - b[0] || a[1] - b[1]);
  const steps = [];
  let n = 0, peak = 0, at = 0, busy = 0;
  turns.forEach(([t, by], i) => {
    if (n > 0) busy += t - turns[i - 1][0];
    n += by;
    if (n > peak) [peak, at] = [n, t];
    if (steps.at(-1)?.[0] === t) steps.at(-1)[1] = n;
    else steps.push([t, n]);
  });
  return { steps, peak, at, busy };
}

// bar draws one lane as one path per kind, in thousandths of the width.
export function bar(spans, from, to) {
  const x = (t) => 1000 * (t - from) / (to - from);
  return KINDS.map((k) => {
    // A stretch too short to see still gets a visible mark.
    const d = spans.filter((s) => s.kind === k).map((s) => `M${x(s.from).toFixed(2)} 0h${Math.max(1, x(s.to) - x(s.from)).toFixed(2)}v10h-${Math.max(1, x(s.to) - x(s.from)).toFixed(2)}z`).join("");
    return d && `<path data-kind="${k}" d="${d}"/>`;
  }).join("");
}

export function area({ steps, peak }, from, to) {
  if (!peak) return "";
  const x = (t) => (1000 * (t - from) / (to - from)).toFixed(2);
  const y = (n) => (40 - 40 * n / peak).toFixed(2);
  return `M${x(steps[0][0])} 40` + steps.map(([t, n]) => `H${x(t)}V${y(n)}`).join("") + "V40z";
}
