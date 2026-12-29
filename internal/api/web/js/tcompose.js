// The board's phone terminal, typed into a real textarea. An Android keyboard composes swipe words and dictation in
// place, and xterm's hidden textarea turns each correction into keystrokes, so words arrive twice or garbled.
let tcomposeFor = "";

// Uploaded paths go into the box at its caret, and nothing reaches the pty until send. False when there is no composer,
// and the caller pastes into the terminal.
function tcomposeInsert(text) {
  if (!tcomposeFor || !window.mCompose) return false;
  return window.mCompose.insert(text);
}

// A batch of files for the composer: one upload, one chip each, paths at the caret. False when there is no
// composer, and the caller uploads into the terminal as before.
function tcomposeAttach(files) {
  if (!tcomposeFor || !window.mCompose) return false;
  window.mCompose.attach(files);
  return true;
}

function tcomposeSync() {
  const host = document.getElementById("t-compose");
  if (!host || !window.mCompose) return;
  const want = termPhone() && termTask ? termTask.id : "";
  if (!want) {
    if (tcomposeFor) { window.mCompose.unmount(); tcomposeFor = ""; }
    host.hidden = true;
    return;
  }
  host.hidden = false;
  if (tcomposeFor === want) return;
  tcomposeFor = want;
  window.mCompose.mount(host, want, {
    compact: true, maxLines: 4, follow: false, noteMs: 2500,
    canUpload: () => !isGuest(),
    upload: (files) => {
      const form = new FormData();
      for (const f of files) form.append("file", f, f.name);
      return api(`/v1/tasks/${want}/files`, { method: "POST", body: form });
    },
    canPaste: () => !!((term && term.modes && term.modes.bracketedPasteMode) || termCaps.bracketed_paste),
    send: async (text) => {
      if (!termSock || termSock.readyState !== WebSocket.OPEN) throw new Error("the terminal is not connected");
      sendPasteText(text);
      sendInput("\r");
      return { kind: "sent", text: "sent" };
    }
  });
}
