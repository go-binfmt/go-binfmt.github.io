// Copyright (c) the go-binfmt authors.
// SPDX-License-Identifier: BSD-3-Clause
//
// Browser proof of the fwimg playground: a real headless Chrome, synthetic
// mouse and keyboard input, a synthetic file drop, and assertions on the canvas
// PIXELS and on the view-model the page exposes (binfmtDebug). Run once per
// theme, each theme FORCED (Chrome otherwise inherits the host's appearance),
// and the page's own colours are checked first so a "light" run cannot silently
// be a dark one. The same script runs against the built site in CI and against
// the published one.
//
// usage: node drive.cjs <url> <outdir>   (CHROME=<path> to pick the browser)
// Screenshots go to <outdir>, which must not be inside a git work tree.
"use strict";
const fs = require("fs"), path = require("path");
const puppeteer = require("puppeteer-core");
const CHROME = process.env.CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const [url, out] = process.argv.slice(2);

// Captures must never land in a git work tree.
for (let d = path.resolve(out); ; d = path.dirname(d)) {
  if (fs.existsSync(path.join(d, ".git"))) { console.error("REFUSE: " + out + " is inside the git tree " + d); process.exit(2); }
  if (d === path.dirname(d)) break;
}
fs.mkdirSync(out, { recursive: true });

let failures = 0;
const ok = (cond, msg) => { console.log((cond ? "  PASS " : "  FAIL ") + msg); if (!cond) failures++; };

// What each bundled sample must show: the detected format in the title, how
// many spans the input map holds, and whether the FIT tree reports a mismatch.
const SAMPLES = [
  { title: /firmware\.elf — ELF, 3 segments/, spans: 3, detail: /gap +0x08001800..0x08002000[^]*entry 0x08000101/ },
  { title: /bootloader\.hex — Intel HEX, 3 segments/, spans: 3, detail: /segment 2  0x0001f800/ },
  { title: /rom\.srec — S-record, 2 segments/, spans: 2, detail: /segment 1  0x00008000/ },
  { title: /app\.uf2 — UF2, 2 segments/, spans: 2, detail: /segment 1  0x10010000/ },
  { title: /boot\.itb — FIT/, spans: 3, tree: /\[OK\]/, fit: /all 4 hashes match/ },
  { title: /boot-bad\.itb — FIT/, spans: 3, tree: /\[MISMATCH\]/, fit: /2 of 4 hashes DIFFER/ },
];

async function canvasPixel(page, cssX, cssY) {
  return page.evaluate((x, y) => {
    const c = document.getElementById("binfmt-canvas");
    const s = c.width / c.clientWidth;
    const d = c.getContext("2d").getImageData(Math.round(x * s), Math.round(y * s), 1, 1).data;
    return [d[0], d[1], d[2]];
  }, cssX, cssY);
}
// How many distinct colours a CSS rect of the canvas holds, and how many pixels
// differ from the page background: a map with cells, labels and hatching has
// many; an empty one has the background alone.
async function paint(page, r, bg) {
  return page.evaluate((r, bg) => {
    const c = document.getElementById("binfmt-canvas");
    const s = c.width / c.clientWidth;
    const d = c.getContext("2d").getImageData(Math.round(r[0] * s), Math.round(r[1] * s), Math.round(r[2] * s), Math.round(r[3] * s)).data;
    const seen = new Set(); let off = 0;
    for (let i = 0; i < d.length; i += 4) {
      seen.add((d[i] << 16) | (d[i + 1] << 8) | d[i + 2]);
      if (Math.abs(d[i] - bg[0]) + Math.abs(d[i + 1] - bg[1]) + Math.abs(d[i + 2] - bg[2]) > 24) off++;
    }
    return { colours: seen.size, off };
  }, r, bg);
}
const hex = h => [1, 3, 5].map(i => parseInt(h.slice(i, i + 2), 16));
const dbg = page => page.evaluate(() => JSON.parse(JSON.stringify(binfmtDebug())));
const canvasOrigin = page => page.evaluate(() => { const r = document.getElementById("binfmt-canvas").getBoundingClientRect(); return [r.left, r.top]; });
async function clickRect(page, r, fx = 0.5, fy = 0.5) {
  const [ox, oy] = await canvasOrigin(page);
  await page.mouse.click(ox + r[0] + r[2] * fx, oy + r[1] + r[3] * fy);
}
// Open a drop-down and click its nth row of n.
async function pick(page, name, nth, n) {
  let d = await dbg(page);
  await clickRect(page, d.rects[name]);
  d = await dbg(page);
  if (!d.rects.popover) { ok(false, `${name} did not open its option list`); return false; }
  const p = d.rects.popover;
  const [ox, oy] = await canvasOrigin(page);
  await page.mouse.click(ox + p[0] + p[2] / 2, oy + p[1] + p[3] * (nth + 0.5) / n);
  await new Promise(r => setTimeout(r, 60));
  return true;
}
async function waitFor(page, fn, what, ms = 8000) {
  const t0 = Date.now();
  while (Date.now() - t0 < ms) { if (await page.evaluate(fn)) return true; await new Promise(r => setTimeout(r, 50)); }
  ok(false, "timed out waiting for " + what); return false;
}

async function run(theme) {
  console.log(`== theme forced: ${theme}`);
  const browser = await puppeteer.launch({
    executablePath: CHROME, headless: true,
    args: ["--no-sandbox", "--blink-settings=preferredColorScheme=" + (theme === "dark" ? 0 : 1), "--window-size=1440,900"],
    defaultViewport: { width: 1440, height: 900, deviceScaleFactor: 2 },
  });
  const page = await browser.newPage();
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: theme }]);
  const errors = [];
  page.on("pageerror", e => errors.push(String(e)));
  page.on("console", m => { if (m.type() === "error") errors.push(m.text()); });
  await page.goto(url, { waitUntil: "load" });
  await waitFor(page, () => document.querySelector(".stage.ready") !== null, "the canvas to be revealed", 60000);
  await new Promise(r => setTimeout(r, 300));

  // The reference: does the PAGE look like the theme we forced?
  const bgCss = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--bg").trim());
  ok(bgCss === (theme === "dark" ? "#0b0e14" : "#ffffff"), `page --bg is the ${theme} one (${bgCss})`);
  const bg = hex(bgCss);
  const px = await canvasPixel(page, 4, 4);
  ok(JSON.stringify(px) === JSON.stringify(bg), `canvas background ${px} == page --bg ${bg}`);
  // Capture every download the page hands to the browser.
  await page.evaluate(() => {
    globalThis.saved = [];
    const real = globalThis.binfmtSave;
    globalThis.binfmtSave = (name, bytes) => { globalThis.saved.push({ name, size: bytes.length, head: Array.from(bytes.slice(0, 4)) }); real(name, bytes); };
  });
  let d = await dbg(page);
  ok(d.problem === "", "no problem reported at start");

  // 1. Every bundled sample, picked with the mouse: its title, its map and, for
  // a FIT, its tree and verify line.
  for (let i = 0; i < SAMPLES.length; i++) {
    const s = SAMPLES[i];
    if (i > 0 && !(await pick(page, "sample", i, SAMPLES.length))) continue;
    d = await dbg(page);
    ok(d.sample === i && s.title.test(d.inputTitle), `sample ${i}: ${d.inputTitle}`);
    ok(d.problem === "" && d.inputSpans.length === s.spans, `sample ${i}: ${d.inputSpans.length} spans in the input map`);
    if (s.detail) ok(s.detail.test(d.inputDetail), `sample ${i}: detail lists its segments`);
    if (s.tree) ok(s.tree.test(d.fitTree) && s.fit.test(d.fitTitle), `sample ${i}: FIT tree and verify (${d.fitTitle})`);
    const m = await paint(page, d.rects.inMap, bg);
    ok(m.colours > 8 && m.off > 800, `sample ${i}: the input map is painted (${m.colours} colours, ${m.off} pixels off the background)`);
    if (i === 0 || i === 5) await page.screenshot({ path: path.join(out, `pg-${theme}-sample${i}.png`) });
  }

  // 2. Back to the ELF; convert it to every output; the map shows the result.
  await pick(page, "sample", 0, SAMPLES.length);
  const names = ["firmware.hex", "firmware.srec", "firmware.uf2", "firmware.bin"];
  for (let o = 0; o < 4; o++) {
    if (o > 0 && !(await pick(page, "output", o, 4))) continue;
    d = await dbg(page);
    ok(d.output === o && d.canDownload && d.outputSpans.length >= 3, `output ${o}: ${d.outputTitle} (${d.outputSpans.length} spans)`);
    if (o === 3) ok(d.outputSpans.some(s => s.group === 2 && /fill 0xFF/.test(s.label)), "the flat binary shows its fill regions");
    if (o === 0 || o === 1) ok(/identical to the input/.test(d.outputDetail), `output ${o}: read back identical`);
    if (o === 2) ok(/DIFFERENT/.test(d.outputDetail) && /entry|start address/.test(d.outputDetail), "UF2 reports the entry point it cannot hold");
    const m = await paint(page, d.rects.outMap, bg);
    ok(m.off > 800, `output ${o}: the output map is painted`);
    await clickRect(page, d.rects.download);
    const got = (await page.evaluate(() => globalThis.saved)).pop();
    ok(got && got.name === names[o] && got.size > 0, `output ${o}: download ${got && got.name} ${got && got.size} bytes`);
  }
  await page.screenshot({ path: path.join(out, `pg-${theme}-binary.png`) });

  // 3. The fill byte is typed into its field; the binary follows.
  await clickRect(page, d.rects.fill);
  for (let i = 0; i < 4; i++) await page.keyboard.press("Backspace");
  await page.keyboard.type("0x00");
  d = await dbg(page);
  ok(d.output === 3 && d.outputSpans.some(s => /fill 0x00/.test(s.label)), "typing the fill byte re-flattens with it");
  await clickRect(page, d.rects.fill);
  for (let i = 0; i < 4; i++) await page.keyboard.press("Backspace");
  await page.keyboard.type("zz");
  d = await dbg(page);
  ok(!d.canDownload && /zz/.test(d.outputTitle), `a bad fill disables the download (${d.outputTitle})`);

  // 4. Drop a file on the page: a hand-written Intel HEX with a hole.
  await page.evaluate(() => {
    const text = ":0400000001020304F2\n:04100000AABBCCDDDE\n:00000001FF\n";
    const dt = new DataTransfer();
    dt.items.add(new File([text], "dropped.hex", { type: "text/plain" }));
    const stage = document.querySelector(".stage");
    stage.dispatchEvent(new DragEvent("dragenter", { dataTransfer: dt, bubbles: true, cancelable: true }));
    stage.dispatchEvent(new DragEvent("drop", { dataTransfer: dt, bubbles: true, cancelable: true }));
  });
  await waitFor(page, () => binfmtDebug().name === "dropped.hex", "the dropped file to load");
  d = await dbg(page);
  ok(/dropped\.hex — Intel HEX, 2 segments/.test(d.inputTitle) && d.inputSpans.length === 2, `dropped file read in the page: ${d.inputTitle}`);
  ok(/gap +0x00000004..0x00001000 +4092 bytes/.test(d.inputDetail), "the dropped file's gap is listed");

  // 5. Refusals are shown, not thrown: junk, and a file over the size bound.
  await page.evaluate(() => {
    const dt = new DataTransfer();
    dt.items.add(new File(["this is not firmware"], "junk.bin"));
    document.querySelector(".stage").dispatchEvent(new DragEvent("drop", { dataTransfer: dt, bubbles: true, cancelable: true }));
  });
  await waitFor(page, () => binfmtDebug().name === "junk.bin", "the junk file to load");
  d = await dbg(page);
  ok(/not a firmware image/.test(d.problem) && d.inputSpans.length === 0 && !d.canDownload, `junk refused: ${d.problem}`);
  await page.evaluate(() => binfmtLoadFile("huge.elf", { length: 9 * 1024 * 1024 }));
  d = await dbg(page);
  ok(/was not read/.test(d.problem) && d.name === "huge.elf", `an oversized file is refused unread: ${d.problem}`);
  await page.screenshot({ path: path.join(out, `pg-${theme}-refused.png`) });

  // 6. Flip the theme with the page's own toggle: the canvas follows.
  const want = theme === "light" ? "#0b0e14" : "#ffffff";
  for (let i = 0; i < 3; i++) {
    await page.click("#theme-toggle");
    await new Promise(r => setTimeout(r, 150));
    const b = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--bg").trim());
    if (b === want) break;
  }
  await new Promise(r => setTimeout(r, 200));
  const px2 = await canvasPixel(page, 4, 4);
  ok(JSON.stringify(px2) === JSON.stringify(hex(want)), `after the toggle the canvas background is ${px2}, want ${hex(want)}`);
  await page.screenshot({ path: path.join(out, `pg-${theme}-toggled.png`) });

  // 7. Phone width: the page itself never scrolls sideways; the stage does,
  // over a canvas that keeps its working size and still paints.
  await page.setViewport({ width: 390, height: 844, deviceScaleFactor: 2 });
  await new Promise(r => setTimeout(r, 400));
  const phone = await page.evaluate(() => {
    const st = document.querySelector(".stage"), c = document.getElementById("binfmt-canvas");
    return { doc: document.documentElement.scrollWidth, stage: st.scrollWidth, cw: c.clientWidth, w: c.width };
  });
  ok(phone.doc <= 390 && phone.stage >= 1100 && phone.cw === 1100 && phone.w === 2200, `phone: page ${phone.doc}px wide, stage scrolls ${phone.stage}px, canvas ${phone.cw} CSS / ${phone.w} device px`);
  await page.screenshot({ path: path.join(out, `pg-${theme}-phone.png`) });

  ok(errors.length === 0, "no page errors" + (errors.length ? ": " + errors.join(" | ") : ""));
  await closeBrowser(browser);
}

// A browser that does not close is a driver that never ends, and a driver that
// never ends gates nothing (the live run once printed 104 PASS and hung). So
// close is bounded, a browser that outlives the bound is killed, and that is
// itself a failure (exit 3), as is the watchdog below.
//   exit 0  ALL PASS      exit 1  some check FAILED      exit 3  the driver hung
// DRIVE_HANG_AT_CLOSE=1 makes close never return: the negative control in
// selftest.cjs.
const CLOSE_MS = Number(process.env.DRIVE_CLOSE_MS) || 30000;
const WATCHDOG_MS = Number(process.env.DRIVE_WATCHDOG_MS) || 600000;
function hung(why) { console.log("HUNG: " + why); process.exit(3); }

async function closeBrowser(browser) {
  const proc = browser.process();
  const closing = process.env.DRIVE_HANG_AT_CLOSE ? new Promise(() => {})
    : Promise.all((await browser.pages()).map(p => p.close({ runBeforeUnload: false }).catch(() => {}))).then(() => browser.close());
  let timer;
  const timeout = new Promise(r => { timer = setTimeout(() => r("timeout"), CLOSE_MS); });
  const done = await Promise.race([closing.then(() => "closed", () => "closed"), timeout]);
  clearTimeout(timer);
  if (done === "timeout") {
    if (proc) proc.kill("SIGKILL");
    hung(`the browser did not close within ${CLOSE_MS} ms and was killed`);
  }
}

(async () => {
  setTimeout(() => hung(`the run exceeded ${WATCHDOG_MS} ms`), WATCHDOG_MS).unref();
  for (const t of ["light", "dark"]) await run(t);
  console.log(failures ? `FAILURES: ${failures}` : "ALL PASS");
  process.exit(failures ? 1 : 0);
})();
