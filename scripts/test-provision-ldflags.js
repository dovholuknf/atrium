// provision-room.ps1's -FromCheckout go build ldflags: every -X flag is its own word, so the linker gets four.
// subject: scripts/provision-room.ps1
const fs = require("fs");
const path = require("path");
const src = fs.readFileSync(path.join(__dirname, "provision-room.ps1"), "utf8");
const m = /-ldflags "([^"]*)"/.exec(src);
if (!m) { console.error("FAIL: no -ldflags string in provision-room.ps1"); process.exit(1); }
const words = m[1].replace(/\$\w+/g, "V").split(" ");
const xs = words.filter((w) => w === "-X").length;
const bad = words.filter((w) => w.includes("-X") && w !== "-X");
if (xs !== 4 || bad.length || words.some((w) => w.startsWith("github.com/") && !/=V$/.test(w))) {
  console.error("FAIL: ldflags do not split into four -X flags: " + m[1]);
  process.exit(1);
}
console.log("test-provision-ldflags: ok");
