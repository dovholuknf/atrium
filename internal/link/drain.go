package link

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

// DrainApprovedHeader is the human's yes to one new card on a draining room. The board sends it after its confirm.
const DrainApprovedHeader = "X-Atrium-Drain-Approved"

func drainApproved(r *http.Request) bool { return r.Header.Get(DrainApprovedHeader) == "yes" }

// ontoCard reports whether a launch starts a runner onto a card that already exists, which a drain lets through. The
// body is put back for the room.
func ontoCard(r *http.Request) bool {
	if r.URL.Path != "/v1/launch" || r.Body == nil {
		return false
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(raw), r.Body))
	var in struct {
		TaskID string `json:"task_id"`
	}
	return json.Unmarshal(raw, &in) == nil && in.TaskID != ""
}
