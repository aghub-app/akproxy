import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { join, sep } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import ts from "typescript";
import { english } from "./i18n.ts";

const src = fileURLToPath(new URL("../", import.meta.url));
const han = /\p{Script=Han}/u;

function isRendererSource(path) {
  return /\.tsx?$/.test(path)
    && !/\.(test|spec)\.tsx?$/.test(path)
    && !/(^|\/)(bindings|__tests__|tests)\//.test(path)
    && path !== "lib/i18n.ts" && path !== "lib/errors.ts";
}

function isJsxValue(node) {
  let parent = node.parent;
  while (ts.isParenthesizedExpression(parent) || (ts.isConditionalExpression(parent) && parent.condition !== node)) {
    node = parent;
    parent = node.parent;
  }
  return ts.isJsxAttribute(parent) || ts.isJsxExpression(parent);
}

function sourceIssues(path, source) {
  const file = ts.createSourceFile(path, source, ts.ScriptTarget.Latest, true);
  const issues = [];
  function report(node, message) {
    const { line, character } = file.getLineAndCharacterOfPosition(node.getStart(file));
    issues.push(`src/${path}:${line + 1}:${character + 1} ${message}: ${node.getText(file).trim()}`);
  }

  function visit(node) {
    if (ts.isJsxText(node) && han.test(node.text)) {
      report(node, "Translate JSX text with t()");
    } else if (ts.isStringLiteralLike(node) && han.test(node.text)) {
      if (!Object.hasOwn(english, node.text)) {
        report(node, "Missing English translation");
      } else if (isJsxValue(node)) {
        report(node, "Translate JSX literals with t()");
      }
    } else if (ts.isTemplateExpression(node)) {
      // Only check the literal segments. Expressions can contain nested t() calls.
      if (han.test(node.head.text) || node.templateSpans.some(span => han.test(span.literal.text))) {
        report(node, "Use a translation key with {placeholders} before interpolation");
      }
    }
    ts.forEachChild(node, visit);
  }

  visit(file);
  return issues;
}

function placeholders(text) {
  return [...new Set(text.match(/\{\w+\}/g))].sort().join(", ");
}

function dictionaryIssues(dictionary) {
  const issues = [];
  for (const [key, value] of Object.entries(dictionary)) {
    if (!value.trim() || han.test(value)) issues.push(`Invalid English translation for "${key}": ${value}`);
    if (placeholders(key) !== placeholders(value)) {
      issues.push(`Placeholder mismatch for "${key}": [${placeholders(key)}] vs [${placeholders(value)}]`);
    }
  }
  return issues;
}

test("renderer copy uses registered keys and translated JSX", () => {
  const paths = readdirSync(src, { recursive: true })
    .map(path => path.split(sep).join("/")).filter(isRendererSource).sort();
  assert.ok(paths.length > 0, "No renderer sources found");
  const issues = paths.flatMap(path => sourceIssues(path, readFileSync(join(src, path), "utf8")));
  if (issues.length) assert.fail(issues.join("\n"));
});

test("English translations contain no Han characters and preserve named placeholders", () => {
  const issues = dictionaryIssues(english);
  if (issues.length) assert.fail(issues.join("\n"));
});

test("guard catches untranslated JSX, attributes, branches, maps and template segments", () => {
  const issues = sourceIssues("example.tsx", [
    '<p>重试</p>;',
    '<input aria-label="重试" title={"测试漏翻"} placeholder="测试占位符" />;',
    't(ok ? "重试" : "测试漏翻");',
    'const labels = { start: "测试漏翻" };',
    'throw new Error(`测试漏翻`);',
    'const title = `授权 ${name} 账号`;',
    'const suffix = `${name} 账号`;',
    '<p>{ok ? "重试" : t("关闭")}</p>;',
  ].join("\n"));
  assert.deepEqual(issues.map(issue => Number(issue.split(":")[1])), [1, 2, 2, 2, 3, 4, 5, 6, 7, 8]);
  assert.deepEqual(sourceIssues("example.tsx", [
    '// 未收录的注释',
    'const labels = { retry: "重试" };',
    '<p title={t(labels.retry)}>{`${name} · ${t("重试")}`}</p>;',
  ].join("\n")), []);
  assert.equal(dictionaryIssues({ "重试": "Retry 重试", "授权 {name}": "Authorize {id}" }).length, 2);
  assert.deepEqual(dictionaryIssues({ "{a} 和 {b}": "{b} and {a}" }), []);
});
