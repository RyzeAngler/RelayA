import { resolve } from "node:path";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { createCodexRunner, installCodexPlugin, resolveCodexExecutable } = require("../desktop/codex-plugin.cjs");
const args = process.argv.slice(2);
function option(name) {
  const index = args.indexOf(name);
  if (index < 0) return undefined;
  if (!args[index + 1] || args[index + 1].startsWith("--")) throw new Error(`${name} requires a value`);
  return args[index + 1];
}

const marketplace = option("--marketplace");
if (args.includes("--help") || !marketplace) {
  console.log("Usage: node scripts/install-codex-plugin.mjs --marketplace DIRECTORY [--codex EXECUTABLE] [--codex-home DIRECTORY]");
  if (!args.includes("--help")) process.exitCode = 1;
} else {
  const environment = { ...process.env };
  if (option("--codex")) environment.RELAYA_CODEX_PATH = resolve(option("--codex"));
  if (option("--codex-home")) environment.CODEX_HOME = resolve(option("--codex-home"));
  const executable = resolveCodexExecutable(environment);
  const run = createCodexRunner({ executable, environment });
  console.log(JSON.stringify(await installCodexPlugin({ marketplaceRoot: resolve(marketplace), run }), null, 2));
}
