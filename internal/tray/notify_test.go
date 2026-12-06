package tray

import (
	"os"
	"testing"
)

// Shows a real notification. Run by hand on a desktop:
// TRANSAVER_NOTIFY_TEST=1 go test ./internal/tray -run Notify
func TestNotifyOnDesktop(t *testing.T) {
	if os.Getenv("TRANSAVER_NOTIFY_TEST") == "" {
		t.Skip("set TRANSAVER_NOTIFY_TEST=1 on a desktop to see a notification")
	}
	if err := notify(notice{"transaver test", "This is a test notification from transaver's tray."}); err != nil {
		t.Fatal(err)
	}
}
