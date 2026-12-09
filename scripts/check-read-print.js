// The read view under print media: black on white, no header, a wide table inside the page.
//   node scripts/check-read-print.js [--pdf <file>]
"use strict";
const fs = require("fs");
const path = require("path");
const web = path.join(__dirname, "..", "internal", "api", "web");
let chromium;
for (const m of ["@playwright/test", "playwright"]) { try { ({ chromium } = require(m)); break; } catch (e) {} }
if (!chromium) { console.log("check-read-print: playwright missing, skipped"); process.exit(0); }
const argv = process.argv.slice(2);
const pdf = argv.includes("--pdf") ? argv[argv.indexOf("--pdf") + 1] : "";

const css = ["css/tokens.css", "css/themes.css", "read.css"].map(f => fs.readFileSync(path.join(web, f), "utf8")).join("\n");
const inline = fs.readFileSync(path.join(web, "read.html"), "utf8").match(/<style>([\s\S]*?)<\/style>/)[1];
const cols = 9;
const head = Array.from({ length: cols }, (_, i) => `<th>Column ${i}</th>`).join("");
const row = n => `<tr>${Array.from({ length: cols }, (_, i) => `<td>${i ? "<a href='#'>#" + (4000 + n) + "</a> some words that wrap " + "x".repeat(i === 3 ? 60 : 4) : "row " + n}</td>`).join("")}</tr>`;
const html = `<!doctype html><html><head><meta charset="utf-8"><style>${css}</style><style>${inline}</style></head><body>
<header id="h"><code>where</code></header><article class="md"><h1>Report</h1><table><thead><tr>${head}</tr></thead><tbody>${Array.from({ length: 150 }, (_, n) => row(n)).join("")}</tbody></table></article></body></html>`;

(async () => {
  const b = await chromium.launch();
  const p = await b.newPage();
  await p.setContent(html);
  await p.emulateMedia({ media: "print" });
  const r = await p.evaluate(() => {
    const t = document.querySelector(".md table").getBoundingClientRect();
    const cell = document.querySelector(".md td a");
    return { right: t.right, vw: document.documentElement.clientWidth, a: getComputedStyle(cell).color,
      td: getComputedStyle(document.querySelector(".md td")).color, under: getComputedStyle(cell).textDecorationLine,
      header: getComputedStyle(document.getElementById("h")).display, bg: getComputedStyle(document.body).backgroundColor,
      scrollW: document.documentElement.scrollWidth };
  });
  const bad = [];
  if (r.right > r.vw + 1 || r.scrollW > r.vw + 1) bad.push("table runs past the page: right " + r.right + " of " + r.vw + ", scroll " + r.scrollW);
  if (r.a !== "rgb(0, 0, 0)" || r.td !== "rgb(0, 0, 0)") bad.push("text is not black: " + r.a + " " + r.td);
  if (!r.under.includes("underline")) bad.push("links are not underlined");
  if (r.header !== "none") bad.push("header shows in print");
  if (r.bg !== "rgb(255, 255, 255)") bad.push("background is " + r.bg);
  if (pdf) await p.pdf({ path: pdf, format: "Letter", landscape: true });
  await b.close();
  if (bad.length) { console.error("check-read-print FAILED:\n  " + bad.join("\n  ")); process.exit(1); }
  console.log("check-read-print ok", JSON.stringify(r));
})();
