package hublink

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/small"
)

// A connection to the hub, dialled by the room for a command on this machine.
//
// THE ROOM HOLDS THE ONLY LADDER. A command that dialled the hub itself would load the ziti identity and build a
// context of its own, one per run, and every one of those keeps its refresh loop until the process ends. So the CLI
// posts here and the room dials with the dialer it already has. The agent listener is loopback, never the board.

// HubDialer is the room's way to the hub, as far as this door goes.
type HubDialer interface {
	Dial(ctx context.Context) (net.Conn, error)
}

// hubDialUpgrade is the Upgrade token, mirrored in internal/cli.
const HubDialUpgrade = "atrium-hubdial"

type HubDialHolder struct {
	Mu sync.Mutex
	D  HubDialer
	// Token is made at first use and only ever written to the room's own 0600 address file.
	Token string
}

// HubDialToken is what a command on this machine must send to use the door, read from the room's private address file.
func (d *Service) HubDialToken() string {
	d.HubDial.Mu.Lock()
	defer d.HubDial.Mu.Unlock()
	if d.HubDial.Token == "" {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		d.HubDial.Token = hex.EncodeToString(b)
	}
	return d.HubDial.Token
}

// SetHubDialer wires the room's ladder up for commands on this machine. Called once the link is built.
func (d *Service) SetHubDialer(h HubDialer) {
	d.HubDial.Mu.Lock()
	d.HubDial.D = h
	d.HubDial.Mu.Unlock()
}

func (d *Service) HubDialer() HubDialer {
	d.HubDial.Mu.Lock()
	defer d.HubDial.Mu.Unlock()
	return d.HubDial.D
}

// handleHubDial is `POST /hubdial`, upgraded to the raw connection the room's ladder dialled to the hub.
func (d *Service) HandleHubDial(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, msg string) {
		small.WriteJSONErr(w, status, errors.New(msg))
	}
	if !LoopbackPeer(r) {
		refuse(http.StatusForbidden, "the hub is dialled from this machine only")
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Atrium-Token")), []byte(d.HubDialToken())) != 1 {
		refuse(http.StatusForbidden, "the hub is dialled with the token in this user's room address file")
		return
	}
	if r.Method != http.MethodPost || !strings.EqualFold(r.Header.Get("Upgrade"), HubDialUpgrade) ||
		!strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") {
		refuse(http.StatusBadRequest, "that is not a hub dial request")
		return
	}
	h := d.HubDialer()
	if h == nil {
		refuse(http.StatusServiceUnavailable, "this room is not attached to a hub right now")
		return
	}
	up, err := h.Dial(r.Context())
	if err != nil {
		refuse(http.StatusBadGateway, err.Error())
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = up.Close()
		refuse(http.StatusInternalServerError, "this connection cannot be taken over")
		return
	}
	c, rw, err := hj.Hijack()
	if err != nil {
		_ = up.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	if _, err := io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: "+HubDialUpgrade+"\r\n\r\n"); err != nil {
		_ = c.Close()
		_ = up.Close()
		return
	}
	JoinStreams(&ReaderConn{Conn: c, Br: rw.Reader}, up)
}
