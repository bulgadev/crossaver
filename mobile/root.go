package mobile

import (
	"errors"
	"path"
	"sync"

	"github.com/bulgadev/crossaver/internal/rootfs"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// rootPrefix marks a folder read with root, as in
// "root:/data/data/org.mupen64plusae.v3.fzurita/files".
const rootPrefix = "root:"

// rootMount is where the root helper's view of "/" is mounted.
const rootMount = "/crossaver-root"

var (
	rootMu     sync.Mutex
	rootHelper string
	rootClient *rootfs.Client
	// newRootClient starts the helper with su; tests swap it.
	newRootClient = rootfs.NewClient
	// hasSU reports whether su is there; tests swap it.
	hasSU = func() bool { return rootfs.SU() != "" }
)

// SetRootHelper registers the root helper's path, the
// libcrossaverroot.so in the app's native library folder. Call it once at
// startup.
func SetRootHelper(path string) {
	rootMu.Lock()
	defer rootMu.Unlock()
	rootHelper = path
}

// RootAvailable reports whether the device is rooted and the helper is
// there. It doesn't run su, so the root manager doesn't ask yet.
func RootAvailable() bool {
	rootMu.Lock()
	defer rootMu.Unlock()
	return rootHelper != "" && hasSU()
}

func resolveRoot(p string) (string, error) {
	if !path.IsAbs(p) {
		return "", errors.New("a root folder must be an absolute path")
	}
	rootMu.Lock()
	defer rootMu.Unlock()
	if rootClient == nil {
		if rootHelper == "" {
			return "", errors.New("root access isn't set up in this build")
		}
		rootClient = newRootClient(rootHelper)
		vfs.Mount(rootMount, rootClient)
	}
	return rootMount + path.Clean(p), nil
}
