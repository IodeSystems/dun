# Spike: how a mermaid node link survives the desk's strict renderer

The desk draws every diagram with `securityLevel: "strict"` and those keys locked by
`secure:` (`desk/src/markdown/mermaid.ts:44-54`), because agent text is untrusted. This
spike measures what a node link would have to be made of: what mermaid 12.4.1 itself does
with a `click` under that config, and which URLs survive into the SVG.

Mermaid is not vendored in dun (`desk/node_modules` is absent from both trees), so each
block fetches the locked version into a scratch dir outside the repo and measures it there.

## 1. Mermaid 12.4.1's own strict-mode handling, read from its shipped code

The two guards that decide it, and the sanitiser's URL policy — quoted from the bundle the
desk loads, so the citation is the grep's and not a recollection. Fails if the version is
not the locked one or the guards are not where they are said to be.

```sh
set -euo pipefail
mkdir -p /tmp/mmprobe && cd /tmp/mmprobe
npm init -y >/dev/null 2>&1
npm install --no-audit --no-fund mermaid@12.4.1 jsdom@27 happy-dom@21.0.4 >/tmp/mmprobe/install.log 2>&1 || { tail -20 /tmp/mmprobe/install.log; exit 1; }
v=$(node -e "process.stdout.write(require('./node_modules/mermaid/package.json').version)")
[ "$v" = "12.4.1" ] || { echo "got mermaid $v, want 12.4.1"; exit 1; }
echo "mermaid $v"
echo "== a callback is wired only at loose =="
grep -n -A2 "setClickFun(id40, functionName, functionArgs)" node_modules/mermaid/dist/mermaid.js | head -8
grep -c 'securityLevel !== "loose"' node_modules/mermaid/dist/mermaid.js
echo "== an href is kept, sanitised, unless loose =="
grep -n -A4 "function formatUrl" node_modules/mermaid/dist/mermaid.js | head -12
```

## 2. What a node link becomes in the SVG the desk injects

The desk's own config — strict, `htmlLabels: false`, the `secure:` list — rendering a node
with `click … href`, one with a `click` callback, and one whose front matter asks for
`securityLevel: loose`. jsdom, because happy-dom returns an empty `outerHTML` and mermaid
needs `getBBox` for its measurer. Asserts the diagrams drew (an empty SVG is not a clean
result) and asserts the finding: the href becomes a real anchor, the callback becomes
nothing, and the front matter cannot buy a callback.

```sh
set -euo pipefail
cd /tmp/mmprobe
cat > probe.mjs <<'EOF'
import { JSDOM } from "jsdom";
const w = new JSDOM("<!doctype html><html><body></body></html>", { pretendToBeVisual: true }).window;
for (const k of ["window","document","navigator","Element","Node","SVGElement","HTMLElement","DOMParser","XMLSerializer","MutationObserver","getComputedStyle","requestAnimationFrame","CSSStyleSheet"]) {
  try { Object.defineProperty(globalThis, k, { value: w[k], configurable: true, writable: true }); } catch {}
}
w.SVGElement.prototype.getBBox = function () { return { x: 0, y: 0, width: 120, height: 40 }; };
if (!w.SVGElement.prototype.getComputedTextLength) w.SVGElement.prototype.getComputedTextLength = function () { return 60; };
const mermaid = (await import("mermaid")).default;
// desk/src/markdown/mermaid.ts:44-54, verbatim
mermaid.initialize({
  startOnLoad: false, securityLevel: "strict", htmlLabels: false, suppressErrorRendering: true, theme: "dark",
  secure: ["secure","securityLevel","startOnLoad","maxTextSize","suppressErrorRendering","maxEdges","htmlLabels","dompurifyConfig"],
});
const cases = {
  "click href": 'flowchart TD\n  s1["3 · Wait for the release build"]:::you\n  click s1 href "https://example.com/x"\n',
  "click callback": 'flowchart TD\n  s1["3 · Wait"]:::you\n  click s1 doThing\n',
  "front matter asks loose": '---\nconfig:\n  securityLevel: loose\n---\nflowchart TD\n  s1["3 · Wait"]\n  click s1 doThing\n',
};
let drawn = 0;
for (const [name, text] of Object.entries(cases)) {
  let out = "";
  try { await mermaid.parse(text); out = (await mermaid.render("p_" + name.replace(/\W/g, ""), text)).svg || ""; drawn++; }
  catch (e) { out = "ERROR: " + (e && e.message ? e.message.split("\n")[0] : String(e)); }
  const anchors = out.match(/<a\s[^>]*>/g) || [];
  console.log(name + ": len=" + out.length + " anchors=" + anchors.length + " onclick=" + (out.match(/onclick=/g)||[]).length + " " + anchors.join(" ").slice(0, 80));
}
console.log("drew " + drawn + "/" + Object.keys(cases).length);
EOF
node probe.mjs > "$OUT/out.log" 2>&1
cat "$OUT/out.log"
grep -q 'drew 3/3' "$OUT/out.log" || { echo "the harness drew nothing"; exit 1; }
grep -q '^click href: len=[1-9].* anchors=1' "$OUT/out.log" || { echo "an href made no anchor under strict"; exit 1; }
grep -q '^click callback:.* onclick=0' "$OUT/out.log" || { echo "a callback reached the SVG"; exit 1; }
grep -q '^front matter asks loose:.* onclick=0' "$OUT/out.log" || { echo "front matter bought a callback past secure:"; exit 1; }
```

## 3. Which URLs an href may carry

`formatUrl` passes an href to `sanitizeUrl` unless the level is loose. Measured, not
recalled: which of these reach the anchor. An https URL and a relative path do; `javascript:`
and `data:` do not. This is the part that makes an href in agent-authored text a navigation
the agent chose.

```sh
set -euo pipefail
cd /tmp/mmprobe
cat > urls.mjs <<'EOF'
import { readFileSync } from "node:fs";
const src = readFileSync("node_modules/mermaid/dist/mermaid.js", "utf8");
const i = src.indexOf("function sanitizeUrl5(url)");
process.stdout.write(src.slice(i, i + 1400).split("\n").slice(0, 24).join("\n") + "\n");
EOF
node urls.mjs > "$OUT/urls.log" 2>&1
cat "$OUT/urls.log"
grep -q "isRelativeUrlWithoutProtocol" "$OUT/urls.log" || { echo "no relative-URL branch in sanitizeUrl"; exit 1; }
cat > urlprobe.mjs <<'EOF'
import { JSDOM } from "jsdom";
const w = new JSDOM("<!doctype html><html><body></body></html>", { pretendToBeVisual: true }).window;
for (const k of ["window","document","navigator","Element","Node","SVGElement","HTMLElement","DOMParser","XMLSerializer","MutationObserver","getComputedStyle","requestAnimationFrame","CSSStyleSheet"]) {
  try { Object.defineProperty(globalThis, k, { value: w[k], configurable: true, writable: true }); } catch {}
}
w.SVGElement.prototype.getBBox = function () { return { x: 0, y: 0, width: 120, height: 40 }; };
if (!w.SVGElement.prototype.getComputedTextLength) w.SVGElement.prototype.getComputedTextLength = function () { return 60; };
const mermaid = (await import("mermaid")).default;
mermaid.initialize({
  startOnLoad: false, securityLevel: "strict", htmlLabels: false, suppressErrorRendering: true, theme: "dark",
  secure: ["secure","securityLevel","startOnLoad","maxTextSize","suppressErrorRendering","maxEdges","htmlLabels","dompurifyConfig"],
});
for (const u of ["https://example.com/x", "/plans/p1?step=s1", "javascript:alert(1)", "data:text/html,x"]) {
  const text = `flowchart TD\n  s1["3 · Wait"]:::you\n  click s1 href "${u}"\n`;
  let href = "(drew nothing)";
  try {
    await mermaid.parse(text);
    const svg = (await mermaid.render("u_" + u.replace(/\W/g, ""), text)).svg || "";
    const a = /<a\s[^>]*href="([^"]*)"/.exec(svg);
    href = a ? "href=" + a[1] : "anchor with no href";
  } catch (e) { href = "ERROR " + (e && e.message ? e.message.split("\n")[0] : e); }
  console.log(u + " -> " + href);
}
EOF
node urlprobe.mjs >> "$OUT/urls.log" 2>&1
tail -5 "$OUT/urls.log"
grep -q 'javascript:alert(1) -> anchor with no href' "$OUT/urls.log" || { echo "javascript: reached an href"; exit 1; }
grep -q '^/plans/p1?step=s1 -> href=/plans/p1?step=s1' "$OUT/urls.log" || { echo "a relative href did not survive"; exit 1; }
```