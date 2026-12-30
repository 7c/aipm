// Sets the version everything is on the way to, in every file that carries it, and opens its
// section in CHANGELOG.md:  make bump TO=0.2.0
import { readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(fileURLToPath(import.meta.url), "../..");
const read = (file) => readFileSync(resolve(root, file), "utf8");
const from = read("VERSION").trim();
const to = process.argv[2] ?? "";

const stop = (why) => {
  console.error(why);
  process.exit(1);
};
const parts = (v) => v.split(".").map(Number);
// A number with a zero in front (0.02.0) makes no valid version.
if (!/^(0|[1-9]\d*)(\.(0|[1-9]\d*)){2}$/.test(to)) stop(`usage: make bump TO=0.2.0   (now: ${from})`);
const [a, b] = [parts(from), parts(to)];
const first = a.findIndex((n, i) => n !== b[i]);
if (first < 0 || b[first] < a[first]) stop(`${to} is not later than ${from}`);

// Where the number stands: the text around it, and how often that text is there.
const places = [
  ["VERSION", (v) => `${v}\n`, 1],
  ["api/openapi.yaml", (v) => `\n  title: AIPM API\n  version: ${v}\n`, 1],
  ["web/src/api/openapi.json", (v) => `"info":{"title":"AIPM API","version":"${v}"`, 1],
  ["web/package.json", (v) => `\n  "version": "${v}",\n`, 1],
  ["web/package-lock.json", (v) => `"name": "aipm-web",\n  "version": "${v}",`, 1],
  ["web/package-lock.json", (v) => `"name": "aipm-web",\n      "version": "${v}",`, 1],
  ["CHANGELOG.md", (v) => `\n## ${v}\n`, 1, `\n## ${to}\n\nNothing yet.\n\n## ${from}\n`],
];
// What was out before: a build on the way to the next version tells machines to have this one.
const published = "internal/ver/published.go";
const wasOut = /\nconst Published = "[^"]*"\n/;
if (!wasOut.test(read(published))) stop(`${published}: no line that says which version was published before. Nothing was changed.`);
const texts = {};
for (const [file, around, times, instead] of places) {
  texts[file] ??= read(file);
  const pieces = texts[file].split(around(from));
  if (pieces.length !== times + 1) stop(`${file}: expected ${JSON.stringify(around(from))} ${times} time(s), found ${pieces.length - 1}. Nothing was changed.`);
  texts[file] = pieces.join(instead ?? around(to));
}
texts[published] = read(published).replace(wasOut, `\nconst Published = "${from}"\n`);
for (const [file, text] of Object.entries(texts)) writeFileSync(resolve(root, file), text);
console.log(`AIPM is on the way to ${to} now (it was ${from}). Say what is new in CHANGELOG.md.`);
