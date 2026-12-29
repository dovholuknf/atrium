// Boot. Last in the file, because a `let` or `const` throws until its declaration has run. The skin goes first, in
// every window, because each is its own document.
bootSkin();

// Safe mode is the server leaving user.css out. The attribute is for the board's own rules, which user.css cannot reach.
if (new URLSearchParams(location.search).has("safe")) {
  document.documentElement.setAttribute("data-safe", "");
  const bar = document.createElement("div");
  bar.id = "safe-banner";
  bar.innerHTML = `safe mode is on: your custom styles (user.css) are not loaded. <a href="/">leave safe mode</a>`;
  document.body.appendChild(bar);
}

// The mark in the tab strip, in every window, because a popped-out terminal is its own document.
wearTheMark();

// The live badges stop moving when the tab is hidden. In every window, since a
// popped-out terminal has its own document and its own visibility.
stillWhenHidden();

// A repaint withheld because text was selected is taken up when the selection goes.
keepUpWithSelection();

// The brought themes, in every window, because each is its own document. Not awaited: a card wearing one repaints when
// this lands.
loadThemes().then(() => { if (termTask) previewTheme(termTask.theme || ""); });

// Whether this is a guest. Started and not awaited, because a lent terminal must claim its card and open its socket
// first. The board waits for the answer.
guestKnown = askIfGuest().then(word => { guestWord = word; return word; });

// How often the page asks again with no event: once a minute, only while the tab can be seen. See `startResync` and
// `want` in js/settings-spine.js.

// Which room, before anything else is asked for, because on a hub it decides the event stream and whether every request
// carries a room. A plain daemon answers with one 404. See `js/rooms.js`.
cardUrlScope();
startRooms().then(() => {
  if (termOnly()) {
    // The same stream and interval as the board, but `refresh` goes to `soloRefresh` here. The claim heartbeat starts
    // before `bootTerminalOnly` resolves, because `soloFetchCard` can wait through a hub restart for longer than
    // `soloClaimFor`. It does nothing until `soloID` is set. See `soloClaimBeat`.
    setInterval(soloClaimBeat, soloBeatMs);
    bootTerminalOnly().then(() => {
      connect();
      // The safety resync, through the single-flight guard, so it cannot start a
      // second solo fan-out over one already running. See `startResync`.
      startResync();
    });
  } else {
    bootBoard();
  }
});

// The board, once it is known to be a board. A lent session serves this same file at `/`, where everything the board
// polls is refused, so that is settled first.
async function bootBoard() {
  if (await guestKnown) { showGuestPage(); return; }
  const walkLink = walkLinkOf(location.href);
  routeBoot();
  if (viewOff(document.querySelector(".tab.on").dataset.view)) switchView("terms");
  connect();
  // The runner list, read once now so the launch dialog opens with its options already in place. Not awaited: nothing
  // here needs it, and it is re-read in the background when opened.
  loadHarnesses();
  // The roll call goes first and the board waits for the answers, because the first poll decides what to alert about
  // and the restore decides what to attach to. Windows that are gone do not answer, and the board rings for their
  // cards. Half a second, once at load.
  if (soloBus) soloBus.postMessage({ type: "solo-who" });
  const openedOn = document.querySelector(".tab.on").dataset.view;
  setTimeout(() => {
    runRefresh();
    // A board opened by clicking a desktop notification lands where the click
    // meant, after the restore has put it back where it was.
    restoreWhereYouWere(openedOn).finally(() => landFromURL(walkLink));
    // The cover comes off here, after the line above has put the board back on the view it was on. See `pickRoom`.
    if (typeof doneSwitching === "function") doneSwitching();
    // Where this visit started, recorded once, or the first `navPush` would replace the entry and back would step over
    // it. After the restore, which decides where the page landed. Not over the documents panel's entry, which a panel
    // opened before this timer has pushed.
    if (!termOnly() && !(history.state && (history.state.atrium || history.state.mdocs))) {
      history.replaceState(navState(), "");
    }
  }, soloRollCall);
  startResync();
  // Every other way this page goes away. `pagehide` and not `unload`, which a browser may skip.
  addEventListener("pagehide", rememberWhereYouAre);
}

// The A in the tab, as a PNG data URL from `atriumMarkURL`. 64 pixels, because a browser draws it at 16 or 32. A canvas
// that refuses a context costs only the icon.
function wearTheMark() {
  const link = document.getElementById("favicon");
  if (!link) return;
  try {
    link.href = atriumMarkURL(64);
  } catch (e) {}
}

// What a lent session says at its bare address: the daemon's sentence, and that the `#term=<card>` fragment is missing,
// which only this page can know. Nothing is polled or connected after this.
function showGuestPage() {
  document.title = "atrium: one terminal";
  document.body.classList.add("guestonly");
  const box = document.getElementById("guestonly");
  const word = document.getElementById("guest-word");
  if (word) word.textContent = guestWord;
  if (box) box.hidden = false;
}

// Placeholders ship as the mac/linux example; a Windows browser gets the drive form.
if (/^Win/.test(navigator.platform || "")) {
  document.querySelectorAll('[placeholder^="~/src"]').forEach(el =>
    el.placeholder = el.placeholder.replace("~/src", "C:/src"));
}
