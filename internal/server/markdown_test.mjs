// node internal/server/markdown_test.mjs
import assert from "node:assert/strict";
import { markdown as md } from "./web/markdown.js";

for (const [text, html] of [
  ["Hi **bold** and *soft*", "<p>Hi <strong>bold</strong> and <em>soft</em></p>"],
  ["one\ntwo\n\nthree", "<p>one<br>two</p><p>three</p>"],
  ["## Title", '<h4 data-level="2">Title</h4>'],
  ["`a*b*c <x>`", "<p><code>a*b*c &#60;x&#62;</code></p>"],
  ["```js\nif (a < b) *x*\n```\nafter", "<pre><code>if (a &#60; b) *x*</code></pre><p>after</p>"],
  ["```\nnever closed", "<pre><code>never closed</code></pre>"],
  ["- a\n- b\n  - c\n\nend", "<ul><li>a</li><li>b<ul><li>c</li></ul></li></ul><p>end</p>"],
  ["3. x\n4. y", '<ol start="3"><li>x</li><li>y</li></ol>'],
  ["1. x\n   ```\n   code\n   ```\n2. y", "<ol><li>x<pre><code>code</code></pre></li><li>y</li></ol>"],
  ["| a | b |\n|---|--:|\n| 1 | `x` |", '<div class="scroll"><table><thead><tr><th>a</th><th>b</th></tr></thead><tbody><tr><td>1</td><td><code>x</code></td></tr></tbody></table></div>'],
  ["> quoted\n> more", "<blockquote><p>quoted<br>more</p></blockquote>"],
  ["snake_case_name and 2 * 3 * 4", "<p>snake_case_name and 2 * 3 * 4</p>"],
  ["[docs](https://a.b/c_d_e)", '<p><a href="https://a.b/c_d_e" target="_blank" rel="noopener noreferrer">docs</a></p>'],
  ["See https://a.b/x.", '<p>See <a href="https://a.b/x" target="_blank" rel="noopener noreferrer">https://a.b/x</a>.</p>'],
  ["---", "<hr>"],
]) assert.equal(md(text), html, text);

// Nothing in a message may become a tag, an attribute or a script.
for (const text of [
  "<img src=x onerror=alert(1)>", "[x](javascript:alert(1))", '[x](https://a.b/"onmouseover="alert(1))', "![p](https://evil.example/p.png)",
  "**<script>alert(1)</script>**", "```\n</code><script>x</script>\n```", "| <b>x</b> |\n|---|\n| <svg onload=x> |", "\u00000\u0000<i>", "`<a>` \u00000\u0000",
  "https://a.b/'onclick='x", "[<img src=x>](https://a.b)",
]) {
  const tags = md(text).match(/<[^>]*>/g) || [];
  for (const t of tags) assert.match(t, /^<\/?(p|br|strong|em|del|code|pre|div class="scroll"|div|table|thead|tbody|tr|th|td|a|a href="https?:[^"<>]*" target="_blank" rel="noopener noreferrer")>$/, `${text} made ${t}`);
}
const slow = performance.now();
for (const c of ["*", "_", "`", "[", "|", "> ", "- ", "**a", "https://", "\\", "(", "| a |\n"]) md(c.repeat(20000 / c.length));
assert.ok(performance.now() - slow < 3000, `odd text took ${Math.round(performance.now() - slow)} ms`);
console.log("markdown ok");
