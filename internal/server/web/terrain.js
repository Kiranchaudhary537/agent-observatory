// The signature view: 14 days by 24 hours, height and brightness are tokens
// written. Parallel projection, so equal columns look equal wherever they stand.
const DAYS = 14;
const HOURS = 24;
const DEEP = 1.3; // one day is deeper than one hour is wide
const TALL = 8;
const HOME = { yaw: -0.5, pitch: 0.47, flat: 0 };
const FLAT = { yaw: 0, pitch: Math.PI / 2, flat: 1 };

export function createTerrain(canvas, { onHover, onPick, calm, format }) {
  const ctx = canvas.getContext("2d");
  const css = getComputedStyle(document.documentElement);
  const token = (name) => css.getPropertyValue(name).trim();
  const rgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
  const RAMP = [1, 2, 3, 4, 5].map((i) => rgb(token(`--ramp-${i}`)));
  const INK = token("--dim");
  const BRIGHT = token("--text");
  const EMPTY = token("--cell");
  const LINE = token("--line");
  const FONT = `12px ${token("--font-body")}`;

  let cam = { ...HOME };
  const blank = () => Array.from({ length: DAYS }, () => Array(HOURS).fill(0));
  let shown = blank(); // each hour's share of the busiest hour, as drawn
  let max = 0;
  let hover = null;
  let faces = [];
  let frame = 0;
  let labels = [];
  let fromDay = 0;
  let beacon = null;

  const heightOf = (share) => (share ? Math.max(0.12, share * TALL) * (1 - cam.flat) : 0);
  const mix = (a, b, t) => a + (b - a) * t;
  const ease = (t) => 1 - (1 - t) ** 4;
  function color(t, shade = 1) {
    const at = Math.min(0.9999, Math.max(0, t)) * (RAMP.length - 1);
    const i = Math.floor(at);
    return `rgb(${RAMP[i].map((c, k) => Math.round(mix(c, RAMP[i + 1][k], at - i) * shade)).join(",")})`;
  }

  function projector() {
    const w = canvas.clientWidth, h = canvas.clientHeight;
    const c = Math.cos(cam.yaw), s = Math.sin(cam.yaw), up = Math.sin(cam.pitch), side = Math.cos(cam.pitch);
    const wide = HOURS * Math.abs(c) + DAYS * DEEP * Math.abs(s);
    const deep = HOURS * Math.abs(s) + DAYS * DEEP * Math.abs(c);
    // Fit the tallest thing really drawn: the back wall, standing on the far corner.
    const inner = w - (w < 500 ? 104 : 150); // room for the labels
    const scale = Math.min(inner / wide, (h - 52) / (deep * up + TALL * side));
    const stretch = mix(1, Math.max(1, inner / HOURS / scale), cam.flat);
    const midY = 16 + TALL * side * scale + (deep * up * scale) / 2;
    return (x, y, z) => {
      const X = x - HOURS / 2, Z = (z - DAYS / 2) * DEEP;
      const depth = X * s + Z * c;
      return [w / 2 + (X * c - Z * s) * scale * stretch + cam.flat * 14, midY + depth * up * scale - y * side * scale, depth];
    };
  }

  function draw() {
    frame = 0;
    const w = canvas.clientWidth, h = canvas.clientHeight, dpr = devicePixelRatio || 1;
    if (!w) return;
    if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(h * dpr);
    }
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);
    const P = projector();
    const rightSide = Math.sin(cam.yaw) > 0;

    // Back walls carry the height scale, so a column can be read against it.
    const wall = max ? 1 - cam.flat : 0;
    const farX = rightSide ? 0 : HOURS;
    if (wall > 0.02) {
      ctx.lineWidth = 1;
      ctx.font = FONT;
      ctx.textBaseline = "middle";
      ctx.textAlign = rightSide ? "right" : "left";
      for (const k of [0.25, 0.5, 0.75, 1]) {
        const line = [P(rightSide ? HOURS : 0, k * TALL, 0), P(farX, k * TALL, 0), P(farX, k * TALL, DAYS)];
        ctx.globalAlpha = wall;
        ctx.strokeStyle = LINE;
        ctx.beginPath();
        line.forEach(([x, y], i) => (i ? ctx.lineTo(x, y) : ctx.moveTo(x, y)));
        ctx.stroke();
        if (k === 0.5 || k === 1) {
          ctx.fillStyle = INK;
          ctx.fillText(format(max * k), line[2][0] + (rightSide ? -8 : 8), line[2][1]);
        }
      }
      ctx.globalAlpha = 1;
    }
    const cells = [];
    for (let d = 0; d < DAYS; d++) for (let t = 0; t < HOURS; t++) cells.push([P(t + 0.5, 0, d + 0.5)[2], d, t]);
    cells.sort((a, b) => a[0] - b[0]);

    faces = [];
    const fill = (points, style) => {
      ctx.beginPath();
      points.forEach(([x, y], i) => (i ? ctx.lineTo(x, y) : ctx.moveTo(x, y)));
      ctx.closePath();
      ctx.fillStyle = style;
      ctx.fill();
    };
    for (const [, d, t] of cells) {
      const share = shown[d][t];
      const v = share > 0;
      const y = heightOf(share);
      const on = hover && hover.day === d && hover.hour === t;
      const a = 0.06, b = 0.94;
      const corner = (x, z, height) => P(t + x, height, d + z);
      const tone = Math.sqrt(share);
      ctx.globalAlpha = d < fromDay ? 0.3 : 1;
      const top = [corner(a, a, y), corner(b, a, y), corner(b, b, y), corner(a, b, y)];
      if (v && y > 0.01) {
        const sx = rightSide ? b : a;
        const across = [corner(sx, a, y), corner(sx, b, y), corner(sx, b, 0), corner(sx, a, 0)];
        const front = [corner(a, b, y), corner(b, b, y), corner(b, b, 0), corner(a, b, 0)];
        // Lit from the top: each face fades into the floor.
        const lit = (face, shade) => {
          const g = ctx.createLinearGradient(0, face[0][1], 0, Math.max(face[2][1], face[0][1] + 1));
          g.addColorStop(0, color(tone, shade));
          g.addColorStop(1, color(tone * 0.35, shade * 0.55));
          return g;
        };
        fill(across, on ? BRIGHT : lit(across, 0.55));
        fill(front, on ? BRIGHT : lit(front, 0.8));
        faces.push([across, d, t], [front, d, t]);
      }
      fill(top, on ? BRIGHT : v ? color(tone) : EMPTY);
      if (v && y > 0.01) {
        ctx.strokeStyle = on ? BRIGHT : color(Math.min(1, tone + 0.25));
        ctx.lineWidth = 1;
        ctx.stroke();
      }
      faces.push([top, d, t]);
    }
    ctx.globalAlpha = 1;

    ctx.font = FONT;
    ctx.fillStyle = INK;
    ctx.textBaseline = "middle";
    ctx.textAlign = "center";
    for (const t of [0, 6, 12, 18, 24]) {
      const [x, yy] = P(t, 0, DAYS + 0.75);
      ctx.fillText(`${String(t).padStart(2, "0")}:00`, x, yy + 4);
    }
    // Days sit on whichever side faces left, so they never cross the columns.
    const left = P(0, 0, DAYS / 2)[0] < P(HOURS, 0, DAYS / 2)[0];
    ctx.textAlign = left ? "right" : "left";
    const gap = Math.abs(P(0, 0, 1)[1] - P(0, 0, 0)[1]);
    const step = Math.max(1, Math.ceil(13 / Math.max(1, gap))); // skip days rather than overlap them
    for (let d = DAYS - 1; d >= 0; d -= step) {
      const [x, yy] = P(left ? -0.4 : HOURS + 0.4, 0, d + 0.5);
      ctx.fillStyle = hover?.day === d ? BRIGHT : INK;
      ctx.fillText(labels[d] || "", x, yy);
    }
    if (beacon) {
      const now = new Date().getHours();
      const [x, yy] = P(now + 0.5, heightOf(shown[DAYS - 1][now]), DAYS - 0.5);
      beacon.style.transform = `translate(${x}px, ${yy}px)`;
    }
  }
  const redraw = () => { frame ||= requestAnimationFrame(draw); };

  const runs = { camera: 0, data: 0 };
  function animate(kind, ms, step) {
    const mine = ++runs[kind];
    if (calm.matches) { step(1); redraw(); return; }
    const start = performance.now();
    const tick = (now) => {
      if (mine !== runs[kind]) return;
      const t = Math.min(1, (now - start) / ms);
      step(ease(t));
      redraw();
      if (t < 1) requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  }
  function moveTo(to, ms = 650) {
    const from = { ...cam };
    animate("camera", ms, (t) => { for (const k in to) cam[k] = mix(from[k], to[k], t); });
  }

  function hit(x, y) {
    for (let i = faces.length - 1; i >= 0; i--) {
      const [p, day, hour] = faces[i];
      let inside = false;
      for (let a = 0, b = p.length - 1; a < p.length; b = a++) {
        if (p[a][1] > y !== p[b][1] > y && x < ((p[b][0] - p[a][0]) * (y - p[a][1])) / (p[b][1] - p[a][1]) + p[a][0]) inside = !inside;
      }
      if (inside) return { day, hour };
    }
    return null;
  }
  function setHover(next) {
    if (next?.day === hover?.day && next?.hour === hover?.hour) return;
    hover = next;
    onHover(hover);
    redraw();
  }
  const isFlat = () => cam.flat > 0.5;
  function turn(by) {
    cam.yaw = Math.max(-1.45, Math.min(1.45, cam.yaw + by));
    redraw();
  }

  let drag = null;
  canvas.addEventListener("pointerdown", (e) => {
    drag = { x: e.clientX, y: e.clientY, moved: false };
    canvas.setPointerCapture(e.pointerId);
  });
  canvas.addEventListener("pointermove", (e) => {
    if (drag && !isFlat()) {
      const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
      if (!drag.moved && Math.hypot(dx, dy) < 5) return;
      runs.camera++; // the hand wins over any running animation
      drag = { x: e.clientX, y: e.clientY, moved: true };
      if (e.pointerType === "mouse") cam.pitch = Math.max(0.25, Math.min(1.2, cam.pitch + dy * 0.006));
      turn(-dx * 0.006);
      return;
    }
    const r = canvas.getBoundingClientRect();
    setHover(hit(e.clientX - r.left, e.clientY - r.top));
  });
  canvas.addEventListener("pointerup", (e) => {
    const clicked = drag && !drag.moved;
    drag = null;
    const r = canvas.getBoundingClientRect();
    const at = clicked && hit(e.clientX - r.left, e.clientY - r.top);
    if (at) {
      setHover(at);
      onPick(at);
    }
  });
  canvas.addEventListener("pointercancel", () => { drag = null; });
  canvas.addEventListener("pointerleave", () => { if (!drag) setHover(null); });
  canvas.addEventListener("blur", () => setHover(null));
  canvas.addEventListener("keydown", (e) => {
    const step = { ArrowLeft: [0, -1], ArrowRight: [0, 1], ArrowUp: [-1, 0], ArrowDown: [1, 0] }[e.key];
    if (step) {
      e.preventDefault();
      if (e.shiftKey) return turn(step[1] * 0.12);
      const at = hover || { day: DAYS - 1, hour: new Date().getHours() };
      setHover({
        day: Math.max(0, Math.min(DAYS - 1, at.day + step[0])),
        hour: Math.max(0, Math.min(HOURS - 1, at.hour + step[1])),
      });
    } else if (e.key === "Enter" && hover) onPick(hover);
  });
  new ResizeObserver(redraw).observe(canvas);

  return {
    set(next) {
      ({ max, labels, fromDay, beacon } = next);
      const from = shown;
      const to = next.grid.map((row) => row.map((v) => (max ? v / max : 0)));
      if (from.every((row, d) => row.every((v, t) => v === to[d][t]))) return redraw();
      // Columns travel from their old height to the new one, so a filter shows its effect.
      animate("data", 700, (t) => { shown = t < 1 ? from.map((row, d) => row.map((v, h) => mix(v, to[d][h], t))) : to; });
    },
    flat(on) { moveTo(on ? FLAT : HOME); },
    turn: (by) => { if (!isFlat()) moveTo({ yaw: Math.max(-1.45, Math.min(1.45, cam.yaw + by)) }, 350); },
    isFlat,
  };
}
