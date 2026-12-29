// The terminal pane's invariants. There is no browser here, so what is checked is the shape of the code. Each rule
// names the failure it prevents.
const fs = require("fs");

const html = fs.readFileSync(process.argv[2], "utf8");
let bad = 0;

function fail(msg) {
  console.error("FAIL: " + msg);
  bad++;
}

// Rule 1: one keystroke listener, and it is disposable. `connectTerm` runs again on every reconnect and the terminal
// object survives it, so a `term.onData` that is not disposed first sends every keypress once per listener.
const onData = (html.match(/\bterm\.onData\(/g) || []).length;
if (onData !== 1) {
  fail(`term.onData is registered ${onData} times. It must be exactly once, and the ` +
    `previous listener disposed first, or keystrokes are sent once per listener.`);
}
// The dispose has to come BEFORE the registration, so the window between them
// is checked by position rather than by presence.
const onDataAt = html.indexOf("term.onData(");
const disposeAt = html.lastIndexOf("termData.dispose()", onDataAt);
if (onDataAt < 0 || disposeAt < 0) {
  fail("the keystroke listener is not disposed before being replaced. " +
    "Look for `if (termData) { termData.dispose() }` above `term.onData`.");
}

// Rule 2: one socket per pane. `connectTerm` can be entered while an earlier socket is open. A replaced socket keeps
// receiving and writes into the same terminal, so every byte lands twice.
if (!/if \(termSock\) \{ try \{ termSock\.close\(\)/.test(html)) {
  fail("connectTerm does not close any existing socket before opening a new one. " +
    "Two open sockets write the runner's output into one terminal twice.");
}

// Rule 3: the message handler is guarded by socket identity, like onclose. Closing is asynchronous, so an old socket
// can still deliver another runner's output.
const onmessage = html.slice(html.indexOf("termSock.onmessage"),
  html.indexOf("termSock.onmessage") + 400);
if (!/termSock !== sock/.test(onmessage)) {
  fail("termSock.onmessage has no `termSock !== sock` guard. A socket that is no " +
    "longer current can still deliver what was already in flight.");
}

// Rule 4: input goes through one function, and that function scrolls. Paste and dropped files do not go through xterm,
// so a scroll on the keystroke handler misses them.
// Sliced, because the function contains an object literal and a match on the next `}` stops early.
const sendInputAt = html.indexOf("function sendInput(");
if (sendInputAt < 0) {
  fail("there is no sendInput. Every path that sends input is supposed to go through it.");
} else if (!/scrollToBottom\(\)/.test(html.slice(sendInputAt, sendInputAt + 400))) {
  fail("sendInput does not scroll to the bottom. Typing scrolls and pasting does not, " +
    "which is the case that matters: a paste is what happens when you are scrolled up.");
}

// And the scroll has to outlive the send. The echo comes back after the bytes are sent and moves the bottom, so the
// write path keeps the view down for a moment too, in write's callback, because `term.write` parses later than it is
// called.
if (!/followScroll/.test(html)) {
  fail("nothing follows the output down after input is sent. `sendInput` scrolling by " +
    "itself scrolls before the runner has echoed anything, so a multi-line paste lands " +
    "with the view short by however many lines it was.");
} else {
  const onmsgAt = html.indexOf("termSock.onmessage");
  const onmsg = html.slice(onmsgAt, onmsgAt + 2500);
  // `lagOnOutput(followScroll)` is the same callback, wrapped only while
  // input-lag logging times a keystroke. See js/inputlag.js.
  if (!/term\.write\([^)]*,\s*(lagOnOutput\()?followScroll\)/.test(onmsg)) {
    fail("the follow-scroll is not passed as term.write's callback. Called after the " +
      "write instead, it runs before the bytes have been parsed and scrolls a buffer " +
      "that has not grown yet.");
  }
}

// Rule 5: a paste is framed as a paste. atrium intercepts `ctrl-v`, so xterm never applies its framing, and without
// bracketed paste markers every newline in a paste is Enter.
if (!/bracketedPasteMode/.test(html)) {
  fail("nothing consults `term.modes.bracketedPasteMode`. A multi-line paste sent " +
    "without the markers arrives as one Enter per line.");
}
if (!/\\x1b\[200~/.test(html) || !/\\x1b\[201~/.test(html)) {
  fail("the bracketed paste markers are missing. See `sendPasteText`.");
}

// Rule 6: search decorations need the proposed API turned on. `registerDecoration` throws unless `allowProposedApi` is
// set, and the addon calls it inside `findNext` before it searches, so every search would find nothing. Either both are
// present or neither is.
const wantsDecorations = /decorations:\s*\{/.test(html);
const proposedOn = /allowProposedApi:\s*true/.test(html);
if (wantsDecorations && !proposedOn) {
  fail("the search options ask for `decorations` and the terminal is built without " +
    "`allowProposedApi: true`. registerDecoration throws on that, from inside findNext, " +
    "so EVERY search reports zero matches. Set it in the Terminal constructor.");
}

// Rule 7: the teardown for a dead terminal has a caller. `markTermDead` strips the bar down to a close button and is
// the only caller of `offerSoloClose`, which closes a popped-out window when its runner exits.
const deadCalls = (html.match(/markTermDead\(\)/g) || []).length;
const deadDef = /function markTermDead\(/.test(html);
if (deadDef && deadCalls < 2) {
  fail("markTermDead is defined and never called. It is the teardown for a terminal " +
    "whose runner exited, and the only caller of offerSoloClose, so a popped-out " +
    "window will sit there forever with a live-looking toolbar.");
}

// Rule 8: Tab is the runner's unless atrium is confident. Two properties keep path completion safe:
//
// The tracked buffer is abandoned on anything ambiguous. An arrow key moves the cursor, and completing would then
// insert text in the wrong place.
//
// Tab passes through when there is nothing to complete, or claude's own completion stops working.
if (/completePath/.test(html)) {
  if (!/typedSure\s*=\s*false/.test(html)) {
    fail("path completion never abandons its tracked buffer. An arrow key or an escape " +
      "sequence moves the cursor, and completing against a stale buffer types into the " +
      "wrong place.");
  }
  if (!/if \(!done\) sendInput\("\\t"\)/.test(html)) {
    fail("Tab is swallowed without being passed through when nothing was completed, so the " +
      "runner's own completion stops working everywhere atrium cannot help.");
  }
  // And there has to be a way back other than Enter. A passed-through Tab abandons the tracker, so one Tab that
  // completes nothing would turn the feature off until the next submitted line.
  if (!/d === " " && !typedSure/.test(html)) {
    fail("nothing re-arms path tracking except Enter. A passed-through Tab abandons it, so " +
      "one unproductive Tab disables completion until the next submitted line.");
  }
}

// Rule 9: a fit does not move the viewport. xterm's `resize()` clamps the viewport to the bottom when the row count
// changes, and every layout event runs `fit()`. So a fit that changed nothing is not a resize, and one that did puts
// the viewport back.
const fitAt = html.indexOf("function onTermResize(");
if (fitAt < 0) {
  fail("there is no onTermResize. The layout handler is where a fit gets its position wrong.");
} else {
  const body = html.slice(fitAt, fitAt + 1700);
  if (!/wasCols \|\| term\.rows !== wasRows/.test(body)) {
    fail("onTermResize does not check whether the size actually changed. A fit that changes " +
      "nothing still reaches xterm's resize, which snaps a scrolled-up terminal to the bottom.");
  }
  if (!/holdScrollAt\(/.test(body)) {
    fail("onTermResize never restores the viewport. A resize that changes the row count clamps " +
      "to the bottom, so a terminal somebody scrolled up loses their place on any layout event.");
  }
}

// Rule 10: xterm does not decide when input scrolls. `scrollOnUserInput` defaults to true and also fires on focus and
// on a click. `sendInput` scrolls instead, because a paste and a dropped file never reach xterm.
if (/new Terminal\(/.test(html) && !/scrollOnUserInput:\s*false/.test(html)) {
  fail("the terminal is built without `scrollOnUserInput: false`, so xterm scrolls to the " +
    "bottom on focus and on a click. atrium already scrolls on input in sendInput, which is " +
    "the path that also covers a paste and a dropped file.");
}

// Rule 11: focusing the terminal does not take the viewport with it. xterm moves its hidden textarea to the cursor, and
// browsers scroll a focused element into view. The position is recorded when a pointer goes down and when the window
// leaves, and put back after.
// Rule 12: a focus report is not a keystroke. Claude Code asks about focus and the mouse, and xterm answers through
// `onData`, the same channel as typing. `sendInput` would scroll to the bottom on it, and `noteTyped` would abandon its
// buffer.
if (!/function isAutoReport\(/.test(html)) {
  fail("nothing tells a focus or mouse report apart from a keystroke. xterm delivers both on " +
    "`onData`, so a click becomes input, and input scrolls to the bottom.");
} else {
  const at = html.indexOf("term.onData(");
  const body = at < 0 ? "" : html.slice(at, at + 1500);
  if (!/isAutoReport\(d\)/.test(body)) {
    fail("the onData handler does not check `isAutoReport`. A mouse or focus report reaching " +
      "sendInput as ordinary input is what makes a click jump to the bottom.");
  }
  if (!/function sendInput\(text, quiet[,)]/.test(html)) {
    fail("sendInput cannot be told the input was not typed, so it scrolls for xterm's own " +
      "focus and mouse reports.");
  }
}

if (!/\.xterm-helper-textarea\s*\{[^}]*top:\s*0\s*!important/.test(html)) {
  fail("xterm's helper textarea is not pinned. It is a 20x20 box parked at the CURSOR, and a " +
    "browser scrolls a focused element into view, so clicking the terminal, returning to the " +
    "window or closing the find bar all take the viewport to the bottom. Nothing calls a scroll " +
    "function, so this cannot be fixed anywhere in the scroll code: four attempts proved it.");
}

// And the focuses atrium performs itself do not scroll either, such as `closeFind` after a search.
if (!/preventScroll/.test(html)) {
  fail("something focuses the terminal without `preventScroll`. Use `focusTerm`, which focuses " +
    "xterm's textarea without asking the browser to scroll to it.");
}

// And the position atrium holds must be releasable by hand. `holdScrollAt` re-asserts it for a moment, because the
// runner repaints after a resize. A hold with no release fights the wheel.
if (/function holdScrollAt\(/.test(html) && !/releaseScrollHold/.test(html)) {
  fail("the scroll hold has no release. It re-asserts a position for several hundred " +
    "milliseconds, so a wheel or a scrollbar drag during that window is fought rather than " +
    "obeyed.");
}

// Rule 13: a clicked path opens where the click was. `files/open` runs a command on the daemon's machine, which may not
// be the one the board is read on.
if (/registerLinkProvider/.test(html)) {
  const at = html.indexOf("function openFromTerminal(");
  if (at < 0) {
    fail("the terminal registers a link provider and there is no openFromTerminal. " +
      "Clicking a path has to go through one place, or the next caller picks the " +
      "wrong one of the two ways to open a file.");
  } else {
    const body = html.slice(at, at + 2000);
    if (/openOnDaemon|files\/open/.test(body)) {
      fail("a path clicked in the terminal opens through files/open, which starts an " +
        "editor on the DAEMON'S machine. Over a share that window appears where " +
        "nobody is sitting. Use openEditor, which opens in this browser.");
    }
    if (!/openEditor\(/.test(body)) {
      fail("openFromTerminal never reaches openEditor, so clicking a path opens nothing " +
        "the person who clicked can see.");
    }
  }
  // And the answer has to be the daemon's, because `v2.1.263`, `zrok.io` and `foo.bar()` are all shaped like filenames.
  if (!/files\/probe/.test(html)) {
    fail("the terminal's links are decided without asking files/probe. Anything that " +
      "tells a filename from a version string by looking at it underlines half the " +
      "words on the screen.");
  }
}

// Rule 14: two link providers, and the URL one goes first. xterm drops a link that overlaps one an earlier provider
// claimed, so the other order would let the path matcher claim part of a URL and open it in atrium's file viewer.
if (/WebLinksAddon/.test(html)) {
  if (!/vendor\/xterm-addon-web-links\.js/.test(html)) {
    fail("WebLinksAddon is used and /vendor/xterm-addon-web-links.js is never loaded. " +
      "The board has to work offline, so the addon is vendored, not fetched.");
  }
  if (!/typeof WebLinksAddon === "undefined"/.test(html)) {
    fail("nothing says so when the web links addon is missing. A bundle that did not " +
      "load looks exactly like URLs never having been clickable, which is the state " +
      "this replaced.");
  }
  const web = html.indexOf("useWebLinks(term)");
  const file = html.indexOf("useFileLinks(term");
  if (web < 0 || file < 0) {
    fail("useWebLinks or useFileLinks is not called from openTerm, so one of the two " +
      "link providers is never registered on the terminal.");
  } else if (web > file) {
    fail("the file-path link provider is registered BEFORE the web-links addon. xterm " +
      "gives a disputed run of text to whichever registered first, so a path matched " +
      "inside a URL now wins and clicking it opens atrium's file viewer on something " +
      "that is not a file.");
  }
  // And a URL is not a file, so it must not go anywhere near the file viewer.
  const at = html.indexOf("function openTermURL(");
  if (at < 0) {
    fail("there is no openTermURL. A clicked URL has to go through one place, or the " +
      "next caller picks the wrong one of the ways to open something.");
  } else {
    const body = html.slice(at, at + 600);
    if (/openEditor|openOnDaemon|files\//.test(body)) {
      fail("a clicked URL is routed through a file endpoint. It is not a file in the " +
        "card, and the daemon has no business being asked about it.");
    }
    // The referrer is withheld page-wide, since `rel=noreferrer` would force a
    // new tab and defeat openLinkReused.
    if (!/openLinkReused\(/.test(body)) {
      fail("openTermURL does not go through openLinkReused, so every click opens a new tab.");
    }
    if (!/<meta name="referrer" content="no-referrer">/.test(html)) {
      fail("a URL opened from the terminal carries a referrer. A published board's " +
        "address is not something to hand to whatever an agent printed a link to.");
    }
  }
}

// Rule 15: a theme is looked up through a table that inherits nothing, or a theme named `constructor` answers a
// function. `allThemes()` builds the table with a null prototype, and `themeNamed` is the only way the page looks one
// up. Both are checked.
if (!/Object\.assign\(Object\.create\(null\), TERM_THEMES/.test(html)) {
  fail("the merged theme table is not built with a null prototype, so a theme named " +
    "`constructor` or `toString` resolves to a function and xterm is handed one instead " +
    "of a palette.");
}
const themeIndex = (html.match(/TERM_THEMES\[(?!"[a-z-]+"\])/g) || []).length;
if (themeIndex) {
  fail(`a theme is indexed out of TERM_THEMES directly in ${themeIndex} place(s). Use ` +
    `themeNamed(), which reads the merged null-prototype table: brought themes are ` +
    `missing from the shipped one, and a name off the prototype chain answers a function.`);
}

// Rule 16: a right click paste never leaves the operator with a bar that hangs or a silence. `navigator.clipboard.read` is
// gated by a permission per origin, every share is a new origin, and an unanswered prompt leaves the promise unsettled.
// The bar ends on a timer, and a refusal names the key, which needs no permission.
if (/function pasteIntoTerm\(/.test(html)) {
  const at = html.indexOf("async function pasteIntoTerm(");
  const body = html.slice(at, html.indexOf("\n}", at));
  if (!/setTimeout\([\s\S]*pasteEnd\([\s\S]*pasteWaitMs\)/.test(body)) {
    fail("pasteIntoTerm shows its bar without a bound. An unanswered permission prompt never settles, so the bar " +
      "hangs on a shared board. End it after pasteWaitMs.");
  }
  if (!/toast\("press "[\s\S]*ctrl-v/.test(body)) {
    fail("pasteIntoTerm does not name ctrl-v when the browser refuses. A board on a share may never be able to read " +
      "the clipboard from script, and the key is the way to paste there.");
  }
}

// Rule 17: the thing a clicked path opens has to be on screen. `#t-edit` is a panel inside `#t-files-panel`, and the
// drawer starts hidden, so `openEditor` alone draws the file nowhere.
if (/function openFromTerminal\(/.test(html)) {
  const at = html.indexOf("function openFromTerminal(");
  const body = html.slice(at, at + 1200);
  if (!/setTermFiles\(true\)/.test(body)) {
    fail("openFromTerminal opens a file without opening the drawer. The editor is a panel " +
      "inside #t-files-panel, so unhiding it while the drawer is hidden puts the file on " +
      "screen nowhere and says nothing about it.");
  }
  // Both branches, because the directory branch opens the drawer on its own.
  const dirAt = body.indexOf("hit.dir");
  const openAt = body.indexOf("setTermFiles(true)");
  if (dirAt >= 0 && openAt > dirAt) {
    fail("openFromTerminal opens the drawer inside the directory branch only, so clicking a " +
      "FILE still opens an editor nobody can see. The drawer is opened for both.");
  }
}

// Rule 13: the font size goes through the resize path, and dies with the pane. Changing xterm's `fontSize` changes how
// many rows and columns fit, so rules 9 to 12 apply to it.
if (/function setTermFont\(/.test(html)) {
  const fontAt = html.indexOf("function setTermFont(");
  const fontEnd = html.indexOf("\nfunction ", fontAt + 1);
  const fontBody = html.slice(fontAt, fontEnd < 0 ? html.length : fontEnd);
  if (!/onTermResize\(\)/.test(fontBody)) {
    fail("setTermFont does not go through onTermResize. A font change is a resize, and " +
      "fitting on its own is a second copy of the viewport handling that rules 9 to 12 " +
      "exist to protect.");
  }
  // It survives a switch: `openTerm` runs on every switch to another session, so a size that resets there is lost.
  if (!/localStorage/.test(fontBody)) {
    fail("setTermFont does not remember the size, so switching to another session and back " +
      "clears it. It is kept per card in localStorage, the way a popped-out window's size " +
      "already is.");
  }
  // And not on the daemon, because the size belongs to the screen somebody is reading.
  if (/patchTask|\/v1\//.test(fontBody)) {
    fail("setTermFont sends the size to the daemon. It belongs to the browser reading the " +
      "terminal, not to the card, and a guest holding a share must not inherit it.");
  }
  const openAt = html.indexOf("function openTerm(");
  if (openAt >= 0) {
    const openEnd = html.indexOf("\nfunction ", openAt + 1);
    const openBody = html.slice(openAt, openEnd < 0 ? html.length : openEnd);
    if (!/termFontSize = readTermFont\(/.test(openBody)) {
      fail("openTerm does not restore this card's font size, so switching sessions loses it. " +
        "It used to reset to the default here, which is the bug rather than the design.");
    }
  }
}

// Rule: the terminal font goes through the resize path, stays in the browser, and only a known face is honoured.
if (/function applyTermFontFamily\(/.test(html)) {
  const at = html.indexOf("function applyTermFontFamily(");
  const end = html.indexOf("\nfunction ", at + 1);
  const body = html.slice(at, end < 0 ? html.length : end);
  if (!/onTermResize\(\)/.test(body)) {
    fail("applyTermFontFamily does not go through onTermResize. A new face re-measures the cell, so it is a resize.");
  }
  if (/patchTask|\/v1\//.test(body + html.slice(html.indexOf("function setTermFontFamily("), at))) {
    fail("the terminal font is sent to the daemon. It belongs to the browser, like the size.");
  }
  const read = html.slice(html.indexOf("function readTermFontFamily("), html.indexOf("function termFontStack("));
  if (!/termFontKnown\(/.test(read) || !/TERM_FONT_FACES\.some/.test(html.slice(html.indexOf("const termFontKnown")))) {
    fail("readTermFontFamily no longer checks the stored name against TERM_FONT_FACES, so a stale or edited value " +
      "would reach xterm as a font-family.");
  }
  if (!/fontFamily: termFontStack\(termFontFor\(task\)\)/.test(html)) {
    fail("a new terminal does not open in the chosen font.");
  }
  if (!/term\.options\.fontFamily = stack/.test(html.slice(html.indexOf("function keepShow(")))) {
    fail("a kept terminal does not pick up a font changed while it was hidden.");
  }
}

// Rule 14: back and forward do not record the journey they are undoing. An entry pushed while handling a popstate makes
// the two buttons walk in a circle. `navApplying` is the guard.
if (/function navPush\(/.test(html)) {
  if (!/navApplying/.test(html)) {
    fail("navPush exists with no navApplying guard, so going back records the arrival and " +
      "forward points at where you came from.");
  }
  for (const [fn, what] of [["switchView", "switching view"], ["openTerm", "attaching a session"]]) {
    const at = html.indexOf("function " + fn + "(");
    if (at < 0) { fail(`${fn} is gone, so ${what} cannot be checked.`); continue; }
    const end = html.indexOf("\nfunction ", at + 1);
    const body = html.slice(at, end < 0 ? html.length : end);
    if (!/navPush\(\)/.test(body)) {
      fail(`${fn} does not record a history entry, so back steps over ${what}.`);
    }
    if (!/!navApplying/.test(body)) {
      fail(`${fn} pushes a history entry unconditionally, so going back records the arrival ` +
        `and forward points at where you came from.`);
    }
  }
  // The address bar stays out of it. `#term=<id>` is how a popped-out window resolves its card on load.
  const pushAt = html.indexOf("function navPush(");
  const pushEnd = html.indexOf("\nfunction ", pushAt + 1);
  const pushBody = html.slice(pushAt, pushEnd < 0 ? html.length : pushEnd);
  if (/location\.hash|#term=/.test(pushBody)) {
    fail("navPush writes the address. The hash already means a popped-out window's card, and " +
      "a view in it makes every reload of a solo window a negotiation between the two.");
  }
}

// Require one terminal pane and look it up by id. Duplicate panes can send
// theme, sizing, and teardown operations to the wrong element. Count markup
// declarations and reject class-based lookups in the script below.
const declared = (html.match(/class="[^"]*\bterm-pane\b[^"]*"/g) || []).length;
if (declared !== 1) {
  fail(`the page declares .term-pane ${declared} times. There is one terminal, so there is ` +
    `one pane: a second one takes the theme, the tab bridge or the teardown to whichever ` +
    `section happens to come first in the document.`);
}
if (!/<section class="term-pane" id="term-pane">/.test(html)) {
  fail("the terminal pane has no `id=\"term-pane\"`. Every lookup asks for it by id, so " +
    "without it the theme, the bridge and the teardown all silently find nothing.");
}
// The script alone, so the markup's own comment about this rule is not read as
// a breach of it.
const paneScript = html.slice(html.indexOf("\n<script>\n"), html.lastIndexOf("\n</script>\n"));
const byClass = (paneScript.match(/querySelector(?:All)?\("[^"]*\.term-pane/g) || []).length;
if (byClass) {
  fail(`${byClass} lookup(s) still find the pane by class. \`querySelector\` returns the first ` +
    `match, which is the right pane only while there is exactly one. Use ` +
    `\`document.getElementById("term-pane")\`.`);
}

// Rule 18: a reconnect resets the terminal before the replay lands. The daemon replays the whole scrollback on every
// attach, and a reconnect keeps the same terminal, so without a reset the history is there twice.
//
// `termReplayed` is false on a fresh terminal and true once a socket has opened, so onopen resets only when it is set.
// Both halves are checked: a reset with no guard wipes the first attach's replay, and openTerm must re-arm the guard.
if (/\btermReplayed\b/.test(html)) {
  const openAt = html.indexOf("function openTerm(");
  if (openAt >= 0) {
    const openEnd = html.indexOf("\nfunction ", openAt + 1);
    const openBody = html.slice(openAt, openEnd < 0 ? html.length : openEnd);
    if (!/termReplayed = false/.test(openBody)) {
      fail("openTerm builds a fresh terminal without clearing termReplayed, so the first " +
        "attach onto it would be treated as a reconnect and reset away its own replay.");
    }
  }
  const openHandlerAt = html.indexOf("termSock.onopen");
  const openHandler = openHandlerAt < 0 ? "" : html.slice(openHandlerAt, openHandlerAt + 2200);
  if (!/const reattach = termReplayed/.test(openHandler)) {
    fail("termSock.onopen does not read termReplayed before flipping it, so it cannot tell " +
      "a reconnect from a first attach and either resets always or never.");
  }
  if (!/if \(reattach && term\)/.test(openHandler) || !/\b(?:term\.reset|resetTerm)\(/.test(openHandler)) {
    fail("termSock.onopen does not reset the terminal on a reconnect, so the daemon's full " +
      "scrollback replay lands under the pre-restart content as a second copy.");
  }
} else {
  fail("nothing tracks whether a terminal has already been replayed into, so a reconnect's " +
    "full-scrollback replay doubles the history. See termReplayed.");
}

// Rule: a room name in an inline handler is backslash-escaped before the quote, or a room named `\'` closes the
// handler's string. `?ui=` reads own keys only, or `?ui=constructor` reaches Object's function.
if (/(?:toggleTermEnded|termEndedMore\.add)\('\$\{esc\(room/.test(html) || !/jsRoom = esc\(room\.replace\(\/\\\\\/g/.test(html)) {
  fail("the ended group's room name reaches an onclick without its backslashes escaped first. See jsRoom.");
}
if (!/Object\.hasOwn\(UI_HOLD_STATES, name\)/.test(html)) {
  fail("?ui= looks a name up in UI_HOLD_STATES without hasOwn, so `constructor` or `__proto__` is called.");
}

if (bad) {
  console.error(`\n${bad} terminal invariant(s) broken. Each one is a bug somebody has ` +
    `already hit, not a style preference.`);
  process.exit(1);
}
console.log("the terminal invariants hold.");
