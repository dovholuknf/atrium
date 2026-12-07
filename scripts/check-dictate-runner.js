// The mic and its key type the words into any runner's terminal, not only Claude's, in a real browser.
//
//   NODE_PATH=<dir with playwright> node scripts/check-dictate-runner.js
//
// It serves the concatenated board from board-source.js, the way scripts/check-pr-paste.js does. The attached card is a
// codex card on a runner with no bracketed paste, so nothing Claude only can be what the mic waits for. The recorder is
// stubbed to answer a clip, and the input the board would send to the terminal is captured.

const http = require("http");
const { wholeBoard } = require("./board-source.js");

let chromium;
try { ({ chromium } = require("@playwright/test")); } catch (e) {
  try { ({ chromium } = require("playwright")); } catch (e2) { console.log("playwright is not installed"); process.exit(0); }
}

const HTML = wholeBoard();
const server = http.createServer((req, res) => {
  const p = new URL(req.url, "http://x").pathname;
  if (p === "/" || p === "/index.html") { res.writeHead(200, { "Content-Type": "text/html" }); return res.end(HTML); }
  if (p.startsWith("/v1/events")) {
    res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" });
    return res.write(": open\n\n");
  }
  res.writeHead(200, { "Content-Type": "application/json" });
  if (p === "/v1/tasks") return res.end(JSON.stringify({ tasks: [] }));
  if (p === "/v1/health") return res.end(JSON.stringify({ build: "check", settling: false, halted: false }));
  if (p === "/v1/settings") return res.end(JSON.stringify({ board_skin: "harbour", board_skins: ["harbour"], scrollback_lines: 5000 }));
  res.end("{}");
});

let fail = false;
const bad = msg => { console.error("FAIL: " + msg); fail = true; };

(async () => {
  await new Promise(r => server.listen(0, "127.0.0.1", r));
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
  try {
    await page.goto("http://127.0.0.1:" + server.address().port + "/");
    await page.waitForFunction(() => typeof dictFinish === "function" && !!document.querySelector(".dict-mic"));
    const shown = await page.evaluate(() => getComputedStyle(document.querySelector(".dict-dock")).display);
    if (shown === "none") bad("the mic is hidden with no Claude card attached");
    const where = await page.evaluate(() => ({ inBar: !!document.querySelector(".bar > .dict-dock"), others: document.querySelectorAll("button.mic").length }));
    if (!where.inBar || where.others) bad("the one mic is not alone in the header: " + JSON.stringify(where));
    const sent = await page.evaluate(async () => {
      const out = [];
      reconcileAttached = () => {}; // the stub lists no tasks, so the boot render would detach the fake card
      termTask = { id: "codex1", harness: "codex", provider: "codex", supervised: true };
      termCaps = {};
      window.sendInput = (d, quiet, pasted) => out.push([d, !!pasted]);
      window.atriumVoice = { stop: async () => "run the tests send it", timing: () => null };
      dictState = "listening";
      dictCard = "codex1";
      await dictFinish(false);
      for (const end = Date.now() + 5000; out.length < 2 && Date.now() < end;) await new Promise(r => requestAnimationFrame(r));
      return out;
    });
    if (sent.length !== 2 || sent[0][0] !== "run the tests" || !sent[0][1] || sent[1][0] !== "\r") {
      bad("the words were not typed and sent like a typed line: " + JSON.stringify(sent));
    }
    await page.evaluate(() => {
      window.__sent = [];
      window.sendInput = d => window.__sent.push(d);
      window.sendPasteText = d => window.__sent.push(d);
      Element.prototype.setPointerCapture = () => {};
      switchView("terms");
    });
    await page.waitForFunction(() => { const q = document.getElementById("term-q"); return q && q.offsetParent !== null; });
    await page.click("#term-q");
    await page.keyboard.type("superpowers");
    const typed = await page.evaluate(() => ({ value: document.getElementById("term-q").value, sent: window.__sent }));
    if (typed.value !== "superpowers" || typed.sent.length) bad("keys typed in the filter box left it: " + JSON.stringify(typed));
    await page.fill("#term-q", "");
    await page.evaluate(() => { termTask = { id: "codex1", harness: "codex", provider: "codex", supervised: true }; window.atriumVoice = Object.assign({}, window.atriumVoice, { blocked: () => "", ready: async () => "", start: async () => {}, cancel: () => {}, stop: async () => "Superpowers", timing: () => null }); });
    await page.dispatchEvent(".dict-mic", "pointerdown", { pointerId: 1 }).catch(() => {});
    await page.waitForFunction(() => dictState === "listening");
    await page.evaluate(() => dictFinish(false));
    await page.waitForFunction(() => !dictState);
    await new Promise(r => setTimeout(r, 400)); // wait: an Enter to the terminal would follow after a fixed 250ms
    const said = await page.evaluate(() => ({ value: document.getElementById("term-q").value, focus: document.activeElement.id, sent: window.__sent }));
    if (said.value !== "Superpowers" || said.focus !== "term-q" || said.sent.length) bad("words dictated with the filter box focused went elsewhere: " + JSON.stringify(said));
    await page.evaluate(() => document.activeElement.blur());
    const chat = await page.evaluate(async () => {
      document.getElementById("terms").hidden = true;
      const c = document.getElementById("chat");
      c.hidden = false;
      let f = document.getElementById("chat-frame");
      if (!f) { f = document.createElement("iframe"); f.id = "chat-frame"; c.appendChild(f); }
      const got = [];
      f.contentWindow.addEventListener("message", e => got.push(e.data));
      chatId = "chat1";
      f.focus();
      dictWhere = dictTarget();
      window.atriumVoice = { stop: async () => "hello chat", timing: () => null };
      dictState = "listening";
      dictCard = "chat1";
      await dictFinish(false);
      await new Promise(r => setTimeout(r, 200)); // wait: postMessage arrives on a later task
      return { where: dictWhere, got };
    });
    if (chat.where !== "chat" || chat.got.length !== 1 || chat.got[0].atriumDictate !== "hello chat") {
      bad("the chat view did not post the words to the chat box: " + JSON.stringify(chat));
    }
    await page.evaluate(() => {
      document.getElementById("chat").hidden = true;
      chatId = "";
      termTask = null;
      lastTasks = [{ id: "codex1" }];
      window.__sent = [];
      window.__clip = [];
      Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async t => { window.__clip.push(t); } } });
      window.atriumVoice = { blocked: () => "", ready: async () => "", start: async () => {}, cancel: () => {}, stop: async () => "copy this please, send it", timing: () => null };
    });
    await page.dispatchEvent(".dict-mic", "pointerdown", { pointerId: 1 }).catch(() => {});
    await page.waitForFunction(() => dictState === "listening");
    const pillListen = await page.evaluate(() => ({ where: dictWhere, card: dictCard, pill: document.querySelector(".dict-pill").textContent }));
    await page.evaluate(() => dictFinish(true));
    await page.waitForFunction(() => !dictState);
    await new Promise(r => setTimeout(r, 400)); // wait: an Enter to a terminal would follow after a fixed 250ms
    const clip = await page.evaluate(() => ({ clip: window.__clip, sent: window.__sent, pill: document.querySelector(".dict-pill").textContent }));
    if (pillListen.where !== "clipboard" || pillListen.card !== "codex1" || !/into the clipboard/.test(pillListen.pill)) bad("no target did not record into the clipboard: " + JSON.stringify(pillListen));
    if (clip.clip.length !== 1 || clip.clip[0] !== "copy this please" || clip.sent.length || !/on the clipboard/.test(clip.pill)) bad("no target did not put the words on the clipboard alone: " + JSON.stringify(clip));
    await page.evaluate(() => { navigator.clipboard.writeText = async () => { throw new Error("denied"); }; window.atriumVoice.stop = async () => "keep these words"; });
    await page.dispatchEvent(".dict-mic", "pointerdown", { pointerId: 1 }).catch(() => {});
    await page.waitForFunction(() => dictState === "listening");
    await page.evaluate(() => dictFinish(false));
    await page.waitForFunction(() => !dictState);
    const refused = await page.evaluate(() => { const p = document.querySelector(".dict-pill"); return { hidden: p.hidden, text: p.textContent, sent: window.__sent }; });
    if (refused.hidden || !/clipboard refused/.test(refused.text) || !/keep these words/.test(refused.text) || refused.sent.length) bad("a refused clipboard lost the words: " + JSON.stringify(refused));
    const arm = () => page.evaluate(() => {
      document.activeElement.blur();
      document.getElementById("terms").hidden = false;
      if (!window.__xt) {
        const d = document.createElement("div");
        d.className = "xterm";
        d.innerHTML = "<textarea class=xterm-helper-textarea></textarea>";
        document.getElementById("terms").appendChild(d);
        window.__xt = { element: d, focus: () => d.firstChild.focus() };
      }
      term = window.__xt;
      termTask = { id: "codex1", harness: "codex", provider: "codex", supervised: true };
      termCaps = {};
      window.__sent = [];
      window.__clip = [];
      navigator.clipboard.writeText = async t => { window.__clip.push(t); };
      window.atriumVoice = { blocked: () => "", ready: async () => "", start: async () => {}, cancel: () => {}, stop: async () => "words for here", timing: () => null };
    });
    const micPress = async () => {
      await page.hover(".dict-mic");
      await page.mouse.down();
      await page.waitForFunction(() => dictState === "listening");
      const where = await page.evaluate(() => dictWhere);
      await page.mouse.up();
      return where;
    };
    const landed = () => page.evaluate(() => ({ clip: window.__clip, sent: window.__sent, focused: term.element.contains(document.activeElement) }));
    await arm();
    const offWhere = await micPress();
    await page.waitForFunction(() => !dictState && window.__clip.length);
    await new Promise(r => setTimeout(r, 400)); // wait: an Enter to the terminal would follow after a fixed 250ms
    const off = await landed();
    if (offWhere !== "clipboard" || off.clip[0] !== "words for here" || off.sent.length) bad("an attached but unfocused terminal took the words: " + JSON.stringify({ offWhere, off }));
    await arm();
    await page.evaluate(() => term.focus());
    const micWhere = await micPress();
    await page.waitForFunction(() => window.__sent.length >= 2);
    const onMic = await landed();
    if (micWhere !== "terminal" || onMic.sent[0] !== "words for here" || onMic.sent[1] !== "\r" || onMic.clip.length || !onMic.focused) bad("a focused terminal and the mic button did not type into it and keep the focus: " + JSON.stringify({ micWhere, onMic }));
    await arm();
    await page.evaluate(() => term.focus());
    await page.keyboard.down("ControlRight");
    await page.waitForFunction(() => dictState === "listening");
    const keyWhere = await page.evaluate(() => dictWhere);
    await page.keyboard.up("ControlRight");
    await page.waitForFunction(() => window.__sent.length >= 2);
    const onKey = await landed();
    if (keyWhere !== "terminal" || onKey.sent[0] !== "words for here" || onKey.sent[1] !== "\r" || onKey.clip.length || !onKey.focused) bad("a focused terminal and the held key did not type into it: " + JSON.stringify({ keyWhere, onKey }));
    const hang = () => page.evaluate(() => {
      window.__n = { start: 0, stop: 0, cancel: 0, keys: [] };
      window.__done = [];
      window.atriumVoice = { blocked: () => "", ready: async () => "", timing: () => null,
        start: async () => { window.__n.start++; }, cancel: () => { window.__n.cancel++; },
        stop: () => { window.__n.stop++; return new Promise(r => window.__done.push(r)); } };
      const ta = term.element.firstChild;
      if (!ta.__keys) { ta.__keys = true; ta.addEventListener("keydown", e => window.__n.keys.push(e.key)); }
      term.focus();
    });
    const mic = ev => page.dispatchEvent(".dict-mic", ev, { pointerId: 1 });
    await arm();
    await hang();
    await mic("pointerdown");
    await page.waitForFunction(() => dictState === "listening");
    await mic("pointerdown");
    const again = await page.evaluate(() => ({ st: dictState, n: window.__n }));
    if (again.st !== "transcribing" || again.n.start !== 1 || again.n.stop !== 1) bad("a click on the mic while it records did not stop it: " + JSON.stringify(again));
    await mic("pointerup");
    await page.evaluate(() => window.dispatchEvent(new Event("blur")));
    const blurred = await page.evaluate(() => ({ st: dictState, pill: document.querySelector(".dict-pill").textContent }));
    if (blurred.st !== "transcribing" || !/any other key to cancel/.test(blurred.pill)) bad("focus loss dropped a transcription, or the pill does not offer any other key: " + JSON.stringify(blurred));
    await page.keyboard.press("x");
    const esc = await page.evaluate(() => ({ st: dictState, keys: window.__n.keys }));
    if (esc.st || esc.keys.length) bad("another key while transcribing did not cancel, or reached the terminal: " + JSON.stringify(esc));
    await mic("pointerdown");
    await page.waitForFunction(() => dictState === "listening");
    await page.evaluate(() => window.__done[0]("late words"));
    await new Promise(r => setTimeout(r, 400)); // wait: a stale transcription would type and reset within a task or two
    const stale = await page.evaluate(() => ({ st: dictState, sent: window.__sent, n: window.__n }));
    if (stale.st !== "listening" || stale.sent.length) bad("a cancelled transcription that answered late reset a live recording or typed: " + JSON.stringify(stale));
    await page.keyboard.press("Escape");
    await page.keyboard.press("a");
    const after = await page.evaluate(() => ({ st: dictState, n: window.__n }));
    if (after.st || after.n.cancel < 1 || after.n.keys.join() !== "a") bad("Esc while recording did not cancel, or the terminal stopped taking keys: " + JSON.stringify(after));
    await mic("pointerup");
    await page.evaluate(() => { dictWaitMs = 300; });
    await mic("pointerdown");
    await page.waitForFunction(() => dictState === "listening");
    await mic("pointerup");
    await page.waitForFunction(() => !dictState, null, { timeout: 5000 }).catch(() => {});
    const slow = await page.evaluate(() => ({ st: dictState, pill: document.querySelector(".dict-pill").textContent }));
    if (slow.st || !/too long/.test(slow.pill)) bad("a transcription that never answered did not end with a message: " + JSON.stringify(slow));
    await page.evaluate(() => { dictWaitMs = 200000; });
  } catch (e) { bad(String((e && e.stack) || e)); }
  await browser.close();
  server.close();
  if (fail) process.exit(1);
  console.log("dictate runner: the mic types the words and Enter into a codex card, with no Claude-only gate.");
})();
