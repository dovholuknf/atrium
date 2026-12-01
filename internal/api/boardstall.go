package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// boardStall takes one report from the board's stall recorder (js/stalls.js), sent only while its stalls switch is on,
// and puts it in the room log as one `[stall]` line.
func (s *Server) boardStall(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind     string          `json:"kind"`
		GapMs    float64         `json:"gap_ms"`
		Src      string          `json:"src"`
		Line     int             `json:"line"`
		Col      int             `json:"col"`
		Fn       string          `json:"fn"`
		Invoker  string          `json:"invoker"`
		ScriptMs float64         `json:"script_ms"`
		FrameMs  float64         `json:"frame_ms"`
		Recent   json.RawMessage `json:"recent"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<17))
	if err != nil || json.Unmarshal(raw, &in) != nil || !stallKind.MatchString(in.Kind) {
		writeErr(w, http.StatusBadRequest, errBoardStall)
		return
	}
	var recent bytes.Buffer
	if len(in.Recent) == 0 || json.Compact(&recent, in.Recent) != nil {
		recent.Reset()
		recent.WriteString("[]")
	}
	log.Printf("[stall] kind=%s gap=%.0fms at=%s fn=%q invoker=%q script=%.0fms frame=%.0fms recent=%s",
		in.Kind, in.GapMs, stallAt(in.Src, in.Line, in.Col), in.Fn, in.Invoker, in.ScriptMs, in.FrameMs, recent.String())
	w.WriteHeader(http.StatusNoContent)
}

// stallAt is the script as path:line:col, the host dropped and nothing in it that would split the line.
func stallAt(src string, line, col int) string {
	if u, err := url.Parse(src); err == nil && u.Path != "" {
		src = u.Path
	}
	src = strings.Map(func(r rune) rune {
		if r <= ' ' || r == '"' {
			return '_'
		}
		return r
	}, src)
	if src == "" {
		return "?"
	}
	if line <= 0 {
		return src
	}
	return fmt.Sprintf("%s:%d:%d", src, line, col)
}

var (
	stallKind     = regexp.MustCompile(`^[a-z]{1,16}$`)
	errBoardStall = errors.New("body must be one stall report under 128 KB")
)
