//go:build integration

package daemon

import (
	"testing"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/boardflags"
)

// The voice switch off leaves this room with no whisper-server to start, on gives it back.
func TestVoiceSwitchGatesTheRoomsWhisper(t *testing.T) {
	d := testDaemon(t)
	_ = d.st.SetSetting(api.SettingDictateServer, "/bin/whisper-server")
	_ = d.st.SetSetting(api.SettingDictateModel, "/m/ggml.bin")
	if !d.dictateLocal() {
		t.Fatal("voice is on by default")
	}
	_ = d.st.SetSetting(boardflags.Setting, `{"mic":false}`)
	if d.dictateLocal() {
		t.Fatal("voice off left the room a whisper-server to start")
	}
	_ = d.st.SetSetting(boardflags.Setting, `{"mic":true}`)
	if !d.dictateLocal() {
		t.Fatal("voice back on did not return the whisper-server")
	}
}
