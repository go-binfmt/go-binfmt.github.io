// Copyright (c) the go-binfmt authors.
// SPDX-License-Identifier: BSD-3-Clause
//
// Negative control for drive.cjs: with the browser forced never to close, the
// driver must still END, with exit status 3 and the HUNG line, within a bound.
// A driver whose hang guard is broken would run past the bound and fail here.
//
// usage: node selftest.cjs <url> <outdir>
"use strict";
const { spawn } = require("child_process");
const path = require("path");
const [url, out] = process.argv.slice(2);
const BOUND_MS = 240000;

const t0 = Date.now();
const child = spawn(process.execPath, [path.join(__dirname, "drive.cjs"), url, out], {
  env: { ...process.env, DRIVE_HANG_AT_CLOSE: "1", DRIVE_CLOSE_MS: "3000" },
  stdio: ["ignore", "pipe", "inherit"],
});
let text = "";
child.stdout.on("data", d => { text += d; });
const bound = setTimeout(() => {
  console.log("SELFTEST FAIL: drive.cjs ran past " + BOUND_MS + " ms with its close forced to hang");
  child.kill("SIGKILL");
  process.exit(1);
}, BOUND_MS);
child.on("exit", code => {
  clearTimeout(bound);
  const secs = ((Date.now() - t0) / 1000).toFixed(1);
  const good = code === 3 && text.includes("HUNG: the browser did not close") && !text.includes("ALL PASS");
  console.log(good ? `SELFTEST PASS: a forced hang at close exits 3 after ${secs}s`
                   : `SELFTEST FAIL: exit ${code} after ${secs}s\n${text.slice(-400)}`);
  process.exit(good ? 0 : 1);
});
