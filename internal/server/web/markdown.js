// Turns an agent's Markdown into HTML. Everything is escaped first, links must be
// http or https, and pictures become links, so a message cannot run or load anything.
const esc = (s) => s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
const link = (url, text) => `<a href="${esc(url)}" target="_blank" rel="noopener noreferrer">${text}</a>`;

function inline(text) {
  const kept = []; // finished HTML, so later rules leave it alone
  const keep = (html) => `\u0000${kept.push(html) - 1}\u0000`;
  const style = (s) => esc(s)
    .replace(/\*\*(?=\S)(.+?)(?<=\S)\*\*/g, "<strong>$1</strong>")
    .replace(/(^|[^\w*])\*(?=[^\s*])([^*]*?[^\s*])\*(?![\w*])/g, "$1<em>$2</em>")
    .replace(/(^|[^\w])_(?=[^\s_])([^_]*?[^\s_])_(?!\w)/g, "$1<em>$2</em>")
    .replace(/~~(?=\S)(.+?)~~/g, "<del>$1</del>");
  let s = text.replaceAll("\u0000", "")
    .replace(/(`+)(.+?)\1(?!`)/g, (_, t, code) => keep(`<code>${esc(code.replace(/^ (.*) $/, "$1"))}</code>`))
    .replace(/\\([\\`*_{}[\]()#+\-.!|~>])/g, (_, c) => keep(esc(c)))
    .replace(/!?\[([^\]]*)\]\((https?:\/\/[^\s()]*(?:\([^\s()]*\)[^\s()]*)*)(?:\s+"[^"]*")?\)/g, (_, t, url) => keep(link(url, style(t) || esc(url))))
    .replace(/<?(https?:\/\/[^\s<>"'`|\u0000]*[^\s<>"'`|\u0000.,;:!?)\]*])>?/g, (_, url) => keep(link(url, esc(url))));
  s = style(s);
  for (let i = 0; i < 4 && s.includes("\u0000"); i++) s = s.replace(/\u0000(\d+)\u0000/g, (_, n) => kept[n]);
  return s;
}

const ITEM = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/;
const FENCE = /^\s*(`{3,}|~{3,})\s*([^`]*)$/;
const HEAD = /^ {0,3}(#{1,6})\s+(.*?)\s*#*$/;
const RULE = /^ {0,3}([-*_])(?:\s*\1){2,}\s*$/;
const SPLIT = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;
const row = (line) => line.trim().replace(/^\||\|$/g, "").split(/(?<!\\)\|/).map((c) => c.trim());
const indent = (line) => line.replaceAll("\t", "    ").match(/^ */)[0].length;

export function markdown(text, depth = 0) {
  const lines = text.replaceAll("\r", "").split("\n");
  const out = [];
  let words = [];
  const flush = () => { if (words.length) out.push(`<p>${words.map((w) => inline(w.trim())).join("<br>")}</p>`); words = []; };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    let m;
    if (!line.trim()) { flush(); continue; }
    if ((m = line.match(FENCE))) {
      flush();
      const code = [], close = new RegExp(`^\\s*${m[1][0]}{${m[1].length},}\\s*$`), pad = indent(line);
      while (++i < lines.length && !close.test(lines[i])) code.push(lines[i].slice(Math.min(pad, indent(lines[i]))));
      out.push(`<pre><code>${esc(code.join("\n"))}</code></pre>`);
    } else if ((m = line.match(HEAD))) {
      flush();
      out.push(`<h4 data-level="${m[1].length}">${inline(m[2])}</h4>`);
    } else if (RULE.test(line)) {
      flush();
      out.push("<hr>");
    } else if (/^ {0,3}>/.test(line) && depth < 6) {
      flush();
      const quote = [];
      for (; i < lines.length && /^ {0,3}>/.test(lines[i]); i++) quote.push(lines[i].replace(/^ {0,3}> ?/, ""));
      i--;
      out.push(`<blockquote>${markdown(quote.join("\n"), depth + 1)}</blockquote>`);
    } else if (line.includes("|") && lines[i + 1]?.includes("-") && SPLIT.test(lines[i + 1]) && row(line).length === row(lines[i + 1]).length) {
      flush();
      const head = row(line), body = [];
      for (i += 2; i < lines.length && lines[i].trim() && lines[i].includes("|"); i++) body.push(row(lines[i]));
      i--;
      out.push(`<div class="scroll"><table><thead><tr>${head.map((c) => `<th>${inline(c)}</th>`).join("")}</tr></thead><tbody>${
        body.map((r) => `<tr>${head.map((_, j) => `<td>${inline(r[j] || "")}</td>`).join("")}</tr>`).join("")}</tbody></table></div>`);
    } else if ((m = line.match(ITEM)) && depth < 6) {
      flush();
      const base = indent(line), ordered = /\d/.test(m[2]), items = [];
      for (; i < lines.length; i++) {
        const next = lines[i].match(ITEM);
        if (next && indent(lines[i]) <= base + 1) {
          if (/\d/.test(next[2]) !== ordered || indent(lines[i]) < base) break;
          items.push([next[3]]);
        } else if (!lines[i].trim()) {
          const after = lines[i + 1]; // a blank line ends the list unless it goes on below
          if (!after?.trim() || !(indent(after) > base || ITEM.test(after))) break;
          items.at(-1).push("");
        } else if (indent(lines[i]) > base) {
          items.at(-1).push(lines[i].replaceAll("\t", "    ").slice(Math.min(indent(lines[i]), base + (ordered ? 3 : 2))));
        } else break;
      }
      i--;
      const tag = ordered ? "ol" : "ul", start = ordered ? parseInt(m[2], 10) : 1;
      out.push(`<${tag}${start !== 1 ? ` start="${start}"` : ""}>${items.map((it) => {
        const task = it[0].match(/^\[([ xX])\]\s+(.*)$/);
        if (task) it[0] = (task[1] === " " ? "☐ " : "☑ ") + task[2];
        const html = markdown(it.join("\n"), depth + 1);
        return `<li>${html.replace(/^<p>([\s\S]*?)<\/p>/, "$1")}</li>`;
      }).join("")}</${tag}>`);
    } else words.push(line);
  }
  flush();
  return out.join("");
}
