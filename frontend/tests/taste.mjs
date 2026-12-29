import assert from "node:assert/strict";
import { readdirSync, readFileSync, writeFileSync } from "node:fs";

const read = (file) => readFileSync(new URL(file, import.meta.url), "utf8");
const canvas = "../../taste/akproxy/index.html";
const css = read("../src/taste.css");
const html = read(canvas);
const shared = /<style id="desktop">[\s\S]*?<\/style>/;
const updated = html.replace(shared, () => `<style id="desktop">\n${css}</style>`);
assert.match(html, shared);
if (process.argv.includes("--sync")) {
  writeFileSync(new URL(canvas, import.meta.url), updated);
} else {
  assert.ok(updated === html, "Taste styles differ. Run node tests/taste.mjs --sync in frontend.");
}

const roles = [...css.matchAll(/(--taste-[\w-]+):/g)].map(([, role]) => role);
assert.ok(new Set(roles).size >= 4 && new Set(roles).size <= 12);
for (const piece of ["Palette", "Fonts", "Type scale", "Signature", "Application"]) {
  assert.ok(html.includes(`data-name="${piece} ·`), `Missing ${piece}`);
}
assert.match(read("../src/index.css"), /@import ".\/taste.css" layer\(components\)/);
const numbers = value => value.split(",").map(Number);
assert.deepEqual(numbers(css.match(/--taste-ease: cubic-bezier\(([^)]+)\)/)[1]),
  numbers(read("../src/lib/ui-motion.ts").match(/const easeOut = \[([^\]]+)\]/)[1]));
for (const [, name, duration] of html.matchAll(/animation:(enter|back|fade) (\d+ms) var\(--taste-ease\)/g)) {
  assert.ok(read("../src/index.css").includes(`animation: vt-${name}-in ${duration} var(--taste-ease)`),
    `Canvas and desktop disagree on ${name}`);
}
assert.doesNotMatch(html, /(?:href|src)="https?:/);
for (const [file, source] of [
  ["brand", "@fontsource-variable/bricolage-grotesque/files/bricolage-grotesque-latin-wght-normal.woff2"],
  ["mono", "@fontsource-variable/jetbrains-mono/files/jetbrains-mono-latin-wght-normal.woff2"],
  ["inter", "@fontsource-variable/inter/files/inter-latin-wght-normal.woff2"],
]) {
  const bytes = (path) => readFileSync(new URL(path, import.meta.url));
  assert.ok(bytes(`../../taste/akproxy/${file}.woff2`).equals(bytes(`../node_modules/${source}`)),
    `Update the offline ${file} font and license after upgrading fonts`);
}

// Apply to new pages too. Internal coss widgets and the two shell borders have
// separate responsibilities. Rich-text selectors for update notes are scoped.
const violations = [];
for (const dir of ["features", "app"]) {
  const path = new URL(`../src/${dir}/`, import.meta.url);
  for (const name of readdirSync(path, {recursive: true}).filter(name => name.endsWith(".tsx"))) {
    const file = read(`../src/${dir}/${name}`);
    const rules = [
      [/\bCardFrame\w*\b/, "no stacked card frames"],
      [/(?:^|[\s"'])(?:text-(?:base|lg|xl|\dxl|\[)|font-(?:bold|semibold)|tracking-|leading-|shadow-|rounded-\[)/, "use a shared role"],
      [/\b(?:fontSize|fontWeight|lineHeight|letterSpacing|borderRadius|backgroundColor)\s*:/, "no inline design values"],
      [/<(?:Button|Input|SelectTrigger|CardTitle|DialogTitle|PageHeader)\b[^>]*className="[^"]*\b(?:h-\d|text-\w*xl|font-bold|rounded-|py-\d)/, "use component sizing"],
    ];
    if (dir === "features") rules.push([/(?:^|[\s"'])(?:divide-|border(?:[\s"']|-[btlryx]\b))/, "no page separators"]);
    for (const [pattern, message] of rules) {
      const hit = pattern.exec(file);
      if (hit) violations.push(`${dir}/${name}:${file.slice(0,hit.index).split("\n").length} ${message}: ${hit[0]}`);
    }
  }
}
assert.equal(violations.join("\n"), "");
console.log("Desktop roles, offline assets and page constraints passed.");
