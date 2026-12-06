package tray

import (
	"os/exec"
	"strconv"
)

// notify shows a notification through AppleScript, which needs no
// entitlement or bundle setup.
func notify(n notice) error {
	script := "display notification " + strconv.Quote(n.Body) + " with title " + strconv.Quote(n.Title)
	return exec.Command("osascript", "-e", script).Run()
}
