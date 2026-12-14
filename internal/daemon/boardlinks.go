package daemon

import (
	"net/url"
	"regexp"
	"strings"
)

// A board link in a say, a brief or a prompt to a card (f-045).
//
// A board link is the address a human's browser reaches the hub on, and a card's machine often cannot reach it. A
// worker once blocked on a hub document it could not open, and its launcher sent the file as base64 in three says.
// So a say or launch that carries a link to a file gets the fetch the card can run, `atrium drop get '<link>'`, which
// the hub answers over the room link and writes into the card. The link stays as written, since a human may read the
// same text on the board. Annotated and not refused: the link is right for the human and the fetch is right for the
// card, and a refusal would cost the sender a round trip to say the same thing.

// fetchLine is what every session on the room is told at its start about a file handed to it as a board link.
const fetchLine = "A file another card hands you as a board link (`/d/<slug>`, `/_hub/files/<name>/raw`, " +
	"`/room/<room>/<card>/files/<path>`, on any host) does not open from your machine. Fetch it into your card with " +
	"`atrium drop get '<link>'`. To hand a file to a card on any room, `atrium drop put <path>` and say the name, " +
	"or push a branch to the hub. Never paste a file into a say, encoded or not."

var boardURL = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `)\]]+`)

// boardFileLink is whether a URL's path is one of the board's file shapes.
func boardFileLink(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	switch {
	case len(parts) >= 2 && parts[0] == "d" && parts[1] != "":
		return true
	case len(parts) == 4 && parts[0] == "_hub" && (parts[1] == "docs" || parts[1] == "files") && parts[3] == "raw":
		return true
	case len(parts) >= 5 && parts[0] == "room" && parts[3] == "files" && parts[4] != "":
		return true
	}
	return false
}

// withBoardLinkHints adds the fetch for each board file link in text, once each.
func withBoardLinkHints(text string) string {
	var hints []string
	seen := map[string]bool{}
	for _, l := range boardURL.FindAllString(text, -1) {
		l = strings.TrimRight(l, ".,;:!?")
		fetch := "atrium drop get '" + l + "'"
		if seen[l] || !boardFileLink(l) || strings.Contains(text, fetch) {
			continue
		}
		seen[l] = true
		hints = append(hints, "  "+fetch)
	}
	if len(hints) == 0 {
		return text
	}
	return strings.TrimRight(text, "\n") + "\n\n[atrium] A board link above does not open from your machine. " +
		"Fetch it into your card with:\n" + strings.Join(hints, "\n")
}

// withFetchLine appends fetchLine to a brief or prompt, once.
func withFetchLine(text string) string {
	if strings.Contains(text, fetchLine) {
		return text
	}
	return strings.TrimRight(text, "\n") + "\n\n" + fetchLine
}
