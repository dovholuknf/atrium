// One door for "another window of this browser changed a setting", for the board and the phone page. A script reads
// localStorage once at load, and the browser fires `storage` in every other document, never in the one that wrote.
const prefLiveList = [];

function prefLiveMatches(match, key) {
  return [].concat(match).some(m => m.endsWith("*") ? key.startsWith(m.slice(0, -1)) : key === m);
}

function prefLive(match, apply) {
  prefLiveList.push({ match, apply });
}

addEventListener("storage", e => {
  try { if (e.storageArea && e.storageArea !== localStorage) return; } catch (err) { return; }
  for (const p of prefLiveList) {
    if (e.key !== null && !prefLiveMatches(p.match, e.key)) continue;
    try { p.apply(e.key); } catch (err) { console.error("[atrium prefs] " + String(p.match) + ": " + err); }
  }
});
