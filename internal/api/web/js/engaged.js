// The card you are on, remembered for a moment. The pane is rebuilt at a reattach or a switch, and an alert raised in
// that instant would ring although you are typing in the card. See `readySilenced`.
const ENGAGED_MS = 20000;
let engagedCard = "", engagedAt = 0;

function noteEngaged(id, now) {
  if (!id) return;
  engagedCard = bareId(id);
  engagedAt = now == null ? Date.now() : now;
}

function engagedWith(id, now) {
  if (!id || !engagedCard || bareId(id) !== engagedCard) return false;
  if ((now == null ? Date.now() : now) - engagedAt > ENGAGED_MS) return false;
  // Another card's terminal on screen means the operator moved on, whatever they typed a second ago.
  try { if (term && termTask && !sameCard(termTask.id, id)) return false; } catch (e) {}
  return true;
}
