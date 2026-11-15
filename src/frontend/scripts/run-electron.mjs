import { createRequire } from "node:module";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";

const desktopRequire = createRequire(
  new URL("../../../desktop/package.json", import.meta.url),
);
const electron = desktopRequire("electron");
const entry = process.argv[2] ?? "verify-ui";
if (!["verify-ui", "demo"].includes(entry))
  throw new Error("Unknown Electron entry");
const environment = { ...process.env };
delete environment.ELECTRON_RUN_AS_NODE;
const child = spawn(
  electron,
  [fileURLToPath(new URL(`./${entry}.cjs`, import.meta.url))],
  {
    env: environment,
    stdio: "inherit",
  },
);
child.on("error", (error) => {
  console.error(error.message);
  process.exitCode = 1;
});
child.on("exit", (code) => {
  process.exitCode = code ?? 1;
});
for (const signal of ["SIGINT", "SIGTERM"]) {
  process.once(signal, () => child.kill(signal));
}
