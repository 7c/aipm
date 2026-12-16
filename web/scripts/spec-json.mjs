// Writes the API contract as JSON next to the generated types, so the Docs section of the
// web UI can render it without parsing YAML in the browser. Run by `npm run gen`.
import { readFileSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import yaml from "js-yaml";

const here = dirname(fileURLToPath(import.meta.url));
const spec = yaml.load(readFileSync(resolve(here, "../../api/openapi.yaml"), "utf8"));
writeFileSync(resolve(here, "../src/api/openapi.json"), JSON.stringify(spec) + "\n");
console.log(`  openapi.json: ${Object.keys(spec.paths).length} paths, ${Object.keys(spec.components.schemas).length} schemas`);
