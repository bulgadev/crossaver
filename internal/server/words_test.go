package server

import (
	"testing"

	"github.com/bulgadev/transaver/internal/store"
)

// Every way a version can be made has words in the panel, so no version
// shows an empty first line.
func TestSentFromCoversEveryOrigin(t *testing.T) {
	for _, origin := range []string{store.OriginChoice, store.OriginRestore, store.OriginUpload, store.OriginAPI} {
		if sentFrom(store.Snapshot{Origin: origin}) == "" {
			t.Errorf("no words for origin %q", origin)
		}
	}
	if got := sentFrom(store.Snapshot{Origin: store.OriginSync, DeviceName: "Switch", ProfileLabel: "Ana"}); got != "Switch · Ana" {
		t.Errorf("sync: %q", got)
	}
}
