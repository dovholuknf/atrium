package cli

import (
	"log"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// priorityEnv turns the raise off. Set to "normal" to keep the default class.
const priorityEnv = "ATRIUM_PRIORITY"

// raisePriority moves the hub or the room to ABOVE_NORMAL_PRIORITY_CLASS. A keystroke crosses both, and on a busy
// Windows machine a Normal process wakes 15 to 200ms late. ATRIUM_PRIORITY=normal turns it off.
func raisePriority() {
	if strings.EqualFold(strings.TrimSpace(os.Getenv(priorityEnv)), "normal") {
		return
	}
	if err := windows.SetPriorityClass(windows.CurrentProcess(), windows.ABOVE_NORMAL_PRIORITY_CLASS); err != nil {
		log.Printf("[atrium] could not raise the process priority, keystrokes may lag under load: %v", err)
	}
}
