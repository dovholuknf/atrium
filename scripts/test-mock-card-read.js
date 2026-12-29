// The suite's mock answers the read of one card, GET /v1/tasks/{id}, with the card its list holds. It used to answer most
// ids with the default card, so the board held two cards under one id and whichever read landed last was painted.
const http = require("http");
const { hooks, server, T1 } = require("./lib/mock.js");

let bad = 0;
function fail(msg) {
  console.error("FAIL: " + msg);
  bad++;
}

const cards = ["any-a", "room-x~any-b"].map(id => Object.assign({}, T1, { id, display_title: "card " + id }));
hooks.tasks = () => cards;

// Plain http and no process.exit: on Windows node asserts when it exits while fetch still has a socket closing.
const read = url => new Promise((ok, no) => {
  http.get(url, { agent: false }, res => {
    let raw = "";
    res.on("data", c => { raw += c; });
    res.on("end", () => ok({ status: res.statusCode, body: JSON.parse(raw) }));
  }).on("error", no);
});

async function main() {
  await new Promise(r => server.listen(0, "127.0.0.1", r));
  const base = "http://127.0.0.1:" + server.address().port + "/v1/tasks";
  const { tasks } = (await read(base)).body;
  if (tasks.length !== cards.length) fail("the list holds " + tasks.length + " cards, not " + cards.length);
  for (const t of tasks) {
    const one = (await read(base + "/" + encodeURIComponent(t.id))).body;
    if (one.id !== t.id || one.display_title !== t.display_title) {
      fail(`${t.id} is "${t.display_title}" in the list, and its own read answers ${one.id} "${one.display_title}"`);
    }
  }
  const gone = await read(base + "/no-such-card");
  if (gone.status !== 404) fail("the read of a card nothing holds answers " + gone.status + ", not 404");
  if (!bad) console.log("mock card read ok");
  process.exitCode = bad ? 1 : 0;
  server.close();
}
main().catch(e => { console.error(e); process.exitCode = 1; server.close(); });
