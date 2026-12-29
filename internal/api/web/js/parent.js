// A card's parent: the card that launched it, which is not always the one that drives it. The room makes the change
// (`POST /v1/tasks/{id}/parent`). See `ChangeParent` in internal/store/a2a.go.

// Sets the skin's variables on the card itself, so its chips, star, timer and edge all take the terminal's colours with
// no rule of their own. Every text colour is held to 4.5:1 (WCAG AA) against its surface, by moving it toward white or
// black.
function parentChoices(t) {
  return (typeof lastTasks === "undefined" ? [] : lastTasks)
    .filter(c => !sameCard(c.id, t.id) && c.wire_name)
    .map(c => {
      const here = roomOf(c.id) === roomOf(t.id);
      const handle = here ? c.wire_name : c.wire_name + "@" + roomOf(c.id);
      return { value: here ? bareId(c.id) : handle, label: (c.display_title || c.title || c.wire_name) + "  ·  " + handle };
    });
}

function parentMenuItem(t) {
  if (!t) return null;
  return {
    label: "change parent…", note: t.spawned_by && t.spawned_by !== "@human" ? t.spawned_by : "",
    help: "Nests this card under the card that drives it. Its reports, stop notices and owed-report counts go to " +
      "the new parent. A parent set when it was launched to report to a named card is replaced.",
    act: () => changeParent(t.id, t)
  };
}

async function changeParent(id, t) {
  const choices = [{ value: "", label: "(no parent)" }].concat(parentChoices(t));
  const pick = await askUser({
    title: "change parent",
    body: "Reports, stop notices and owed-report counts of this card go to the new parent. " +
      "A card cannot nest under one it launched.",
    value: "", size: 8, choices,
    buttons: [{ label: "cancel", value: null }, { label: "change it", value: true, style: "go" }]
  });
  if (pick === null) return;
  try {
    await api(`/v1/tasks/${encodeURIComponent(id)}/parent`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ parent: String(pick).trim() })
    });
  } catch (e) {
    toast("could not change the parent", e.message);
    return;
  }
  refresh();
}
