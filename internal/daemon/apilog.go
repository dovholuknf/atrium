package daemon

import "github.com/dovholuknf/atrium/internal/base/apilog"

// apiRec is the one recorder both of this room's listeners share, made on first use.
func (d *Daemon) apiRec() *apilog.Recorder {
	d.apiLogOnce.Do(func() { d.apiLog = apilog.New("room", StateDir(), "room-api.log", 0, d.RoomName) })
	return d.apiLog
}
