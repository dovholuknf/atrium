package cli

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTellPrintsOneLine(t *testing.T) {
	cases := []struct {
		name, body, want string
		fails            bool
	}{
		{"delivered", `{"delivered":"terminal","to":"aws@sg4-control","note":"typed into the terminal and sent."}`,
			"sent to aws@sg4-control\n", false},
		{"rerouted", `{"delivered":"terminal","to":"aws@sg4-control","note":"\"aws\" is not on this room. it went on."}`,
			"sent to aws@sg4-control\n", false},
		{"local bare name", `{"typed":true,"to":"aws","room":"sg4-control","note":"typed into the terminal and sent."}`,
			"sent to aws@sg4-control\n", false},
		{"local queued", `{"queued":true,"to":"aws","room":"sg4-control","when":"done","note":"x"}`,
			"queued for aws@sg4-control: waits for the end of its turn\n", false},
		{"queued", `{"delivered":"queued","queued":true,"to":"aws@sg4-control","note":"queued. long text."}`,
			"queued for aws@sg4-control: typed when its terminal is free\n", false},
		{"parked", `{"delivered":"parked","note":"not sent: this card is parked,\nsend again with wake=true"}`,
			"failed to send to aws@sg4-control: not sent: this card is parked, send again with wake=true\n", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			var out bytes.Buffer
			err := tellPeer(&out, srv.URL, "me", "aws@sg4-control", "hi", "", "", false)
			if out.String() != c.want {
				t.Fatalf("printed %q, want %q", out.String(), c.want)
			}
			if strings.Count(out.String(), "\n") != 1 {
				t.Fatalf("not one line: %q", out.String())
			}
			if c.fails != (err != nil) || (err != nil && !errors.Is(err, errAlreadySaid)) && c.fails {
				t.Fatalf("err = %v, fails want %v", err, c.fails)
			}
		})
	}
}
