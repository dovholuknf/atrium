// Holds the cursor until the runner's output settles, for a runner whose profile asks for it. On Windows ConPTY splits
// one of codex's frames into two writes, and painting between them makes the cursor jump.

// What the runner last asked for, and the pending reveal.
let cursorWanted = true;
let cursorTimer = 0;

// cursorSettleMs is this socket's settle time, 0 when the runner writes its
// cursor where it means it.
function cursorSettleMs() {
  const n = +(termCaps && termCaps.cursor_settle_ms);
  return n > 0 ? n : 0;
}

// cursorReset forgets the last socket's state. Called when a socket opens.
function cursorReset() {
  cursorWanted = true;
  clearTimeout(cursorTimer);
  cursorTimer = 0;
}

// lastCursorMode scans a chunk for the last DECTCEM, `ESC [ ? 25 h` or `l`, and answers true, false, or null when it
// has neither. A sequence split across chunks is missed, and the next frame corrects it.
function lastCursorMode(bytes) {
  for (let i = bytes.length - 6; i >= 0; i--) {
    if (bytes[i] === 0x1b && bytes[i + 1] === 0x5b && bytes[i + 2] === 0x3f &&
        bytes[i + 3] === 0x32 && bytes[i + 4] === 0x35) {
      if (bytes[i + 5] === 0x68) return true;
      if (bytes[i + 5] === 0x6c) return false;
    }
  }
  return null;
}

// writeRunnerOutput writes one chunk of runner output, holding the cursor for
// a runner that needs it. `done` is the write callback, as `term.write` takes.
function writeRunnerOutput(t, data, done) {
  const settle = cursorSettleMs();
  if (!settle) {
    t.write(data, done);
    return;
  }
  const bytes = typeof data === "string" ? null : data;
  const mode = bytes ? lastCursorMode(bytes) : null;
  if (mode !== null) cursorWanted = mode;
  // In the same write queue as the chunk, so no frame is painted between the
  // runner's show and this hide.
  t.write(data);
  t.write("\x1b[?25l", done);
  clearTimeout(cursorTimer);
  // Its own id only: a hidden terminal's timer fires with the showing terminal's globals, and must not lose its id.
  const mine = setTimeout(() => {
    if (cursorTimer === mine) cursorTimer = 0;
    if (cursorWanted && t === term) t.write("\x1b[?25h");
  }, settle);
  cursorTimer = mine;
}
