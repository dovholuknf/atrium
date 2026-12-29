// The board as a browser ends up with it, in one string: the stylesheet goes where the link is and the whole script
// where the tags are, in load order. The checkers in this directory assert things that span the markup, the style and
// the script.

const fs = require("fs");
const path = require("path");

const web = path.join(__dirname, "..", "internal", "api", "web");

// loadOrder is the js files the page names, in the order it names them. The order matters, because these are classic
// scripts that share a global scope.
function loadOrder() {
  const page = fs.readFileSync(path.join(web, "index.html"), "utf8");
  const names = [];
  const re = /src="\/js\/([A-Za-z0-9_-]+\.js)"/g;
  let m;
  while ((m = re.exec(page))) names.push(m[1]);
  return names;
}

// boardScript is every script the page loads, concatenated in load order.
function boardScript() {
  return loadOrder().map(n => fs.readFileSync(path.join(web, "js", n), "utf8")).join("");
}

// styleOrder is the stylesheets the page links, in the order it links them, which is the cascade.
function styleOrder() {
  const page = fs.readFileSync(path.join(web, "index.html"), "utf8");
  const names = [];
  const re = /href="\/css\/([A-Za-z0-9_-]+\.css)"/g;
  let m;
  while ((m = re.exec(page))) names.push(m[1]);
  return names;
}

// boardStyle is every stylesheet the page links, concatenated in link order.
function boardStyle() {
  return styleOrder().map(n => fs.readFileSync(path.join(web, "css", n), "utf8")).join("\n");
}

// wholeBoard is the page with the stylesheets and the script inlined. The first link becomes the whole style block and
// the rest are dropped. The script tags are treated the same way.
function wholeBoard() {
  const page = fs.readFileSync(path.join(web, "index.html"), "utf8");
  const css = boardStyle();
  let styled = false;
  let inlined = false;
  return page.split("\n").map(line => {
    if (/^<link rel="stylesheet" href="\/css\/[A-Za-z0-9_-]+\.css">$/.test(line.trim())) {
      if (styled) return null;
      styled = true;
      return "<style>\n" + css.replace(/\n$/, "") + "\n</style>";
    }
    if (/^<script src="\/js\/[A-Za-z0-9_-]+\.js"><\/script>$/.test(line.trim())) {
      if (inlined) return null;
      inlined = true;
      return "<script>\n" + boardScript().replace(/\n$/, "") + "\n</script>";
    }
    return line;
  }).filter(l => l !== null).join("\n");
}

module.exports = { web, loadOrder, boardScript, styleOrder, boardStyle, wholeBoard };

// Called directly, it writes the whole page to stdout, which is how the shell
// checker hands it to the node checkers without reimplementing any of this.
if (require.main === module) {
  process.stdout.write(process.argv[2] === "--script" ? boardScript() : wholeBoard());
}
