import { execFileSync, spawn } from "node:child_process";
import { mkdirSync, rmSync } from "node:fs";
const id = process.env.VPS_TEST_ID;
if (!/^[a-f0-9-]{36}$/.test(id)) throw Error("Missing test ID");
const dir = "/tmp/vps-web-" + id;
mkdirSync(dir, { mode: 0o700 });
process.on("exit", () => rmSync(dir, { recursive: true, force: true }));
const bin = dir + "/monitor";
execFileSync("go", ["build", "-o", bin, "./cmd/vps-monitor"], { cwd: ".." });
const server = spawn(bin, ["auth-test", dir, "serve-fixtures"], { stdio: "inherit" });
process.on("SIGTERM", () => server.kill("SIGTERM"));
server.on("exit", (code) => {
  process.exitCode = code ?? 1;
});
