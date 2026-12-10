// THE PANE'S CHAT TOGGLE, behind the `panechat` switch in experimental features (off by default).
//
// A chat|terminal pair in a terminal pane's header, drawn as the agent|shell pair beside it is. It flips the attached card's
// pane between its terminal and its conversation, the phone page in a frame as the chat tab uses (`/m/?chat=1`). The terminal
// is only covered, never hidden from layout, so its size and its pty are left alone. The choice is kept per card.
const PANE_CHAT_KEY = "atrium.paneChat";

function paneChatRead() {
  try { return JSON.parse(localStorage.getItem(PANE_CHAT_KEY) || "{}") || {}; } catch (e) { return {}; }
}

function paneChatIs(id) {
  return flagOn("panechat") && !!id && paneChatRead()[id] === true;
}

function paneChatSet(on) {
  if (!termTask) return;
  const all = paneChatRead();
  if (on) all[termTask.id] = true; else delete all[termTask.id];
  try { localStorage.setItem(PANE_CHAT_KEY, JSON.stringify(all)); } catch (e) {}
  paneChatPaint();
  if (!on && typeof onTermResize === "function") onTermResize();
}

function paneChatPaint() {
  const wrap = document.getElementById("t-paneview");
  const host = document.getElementById("t-chat");
  if (!wrap || !host) return;
  const id = termTask ? termTask.id : "";
  const can = flagOn("panechat") && !!id;
  const chat = can && paneChatIs(id);
  wrap.hidden = !can;
  document.getElementById("t-paneview-chat").classList.toggle("on", chat);
  document.getElementById("t-paneview-term").classList.toggle("on", can && !chat);
  host.hidden = !chat;
  let f = host.querySelector("iframe");
  if (f && (!chat || f.dataset.card !== id)) { f.remove(); f = null; }
  if (chat && !f) {
    f = document.createElement("iframe");
    f.setAttribute("aria-label", "conversation");
    f.dataset.card = id;
    f.addEventListener("load", () => {
      if (typeof chatDress === "function") chatDress(f, chatWearOf(chatCard(f.dataset.card)));
    });
    f.src = "/m/?chat=1#term=" + encodeURIComponent(id);
    host.append(f);
  }
}
window.addEventListener("emerging", paneChatPaint);
