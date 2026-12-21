package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// hashCardLink is a board link that names a card by its fragment, `http(s)://<host>/#card=<...>`.
var hashCardLink = regexp.MustCompile(`https?://[^\s/]+/?#card=[^\s)>\]"'` + "`" + `]*`)

// cardLinkGuard refuses a reply that hands the human a bare `#card=<id>` link, which reads as nothing, and names the
// readable link to send instead. A review link keeps its `#card=`. Any failure lets the reply through.
func cardLinkGuard(in turnInput) (out string) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(os.Stderr, "atrium: the card link check failed (%v), so the turn ends\n", p)
			out = keepGoing
		}
	}()
	if in.StopHookActive || strings.TrimSpace(in.LastAssistantMessage) == "" {
		return keepGoing
	}
	var bad, cards []string
	for _, l := range hashCardLink.FindAllString(in.LastAssistantMessage, 8) {
		frag, err := url.ParseQuery(l[strings.Index(l, "#")+1:])
		if err != nil || frag.Has("walk") {
			continue
		}
		bad = append(bad, l)
		if c := strings.TrimSpace(frag.Get("card")); c != "" {
			cards = append(cards, `"`+c+`"`)
		}
	}
	if len(bad) == 0 {
		return keepGoing
	}
	why := "Your reply links a card as " + strings.Join(bad, ", ") + ", an id the human cannot read. Call atrium_link " +
		"with card set to the card (its id or handle@room"
	if len(cards) > 0 {
		why += ", here " + strings.Join(cards, ", ")
	}
	why += ") and send the url it answers, the readable <board>/<room>/terminal/<handle>, in place of each. " +
		"A review link (#card=...&walk=...) is fine as it is."
	b, err := json.Marshal(map[string]string{"decision": "block", "reason": why})
	if err != nil {
		return keepGoing
	}
	return string(b)
}
