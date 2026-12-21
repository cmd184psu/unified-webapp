// indexhtml.test.ts: the page is served for every route (/issue/UNIFIED-179 as well as /issues), so
// its scripts and styles must be addressed from the root. A relative "js/bundle.js" resolves to
// /issue/js/bundle.js on a deep link and the page stays blank.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const html = readFileSync("web/issuetracker/index.html", "utf8");

test("every script and stylesheet is addressed from the root", () => {
  const refs = [...html.matchAll(/<(?:script|link)\b[^>]*\b(?:src|href)="([^"]+)"/g)].map((m) => m[1]);
  assert.ok(refs.length >= 2, `found ${refs.length} references`);
  for (const ref of refs) {
    assert.ok(/^(\/|https?:\/\/)/.test(ref), `${ref} is relative and breaks on /issue/<id>`);
  }
});
