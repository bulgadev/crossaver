// Command crossaver-root is the Android app's root helper. The app runs it
// with su and makes file calls over its stdin and stdout, to reach emulator
// folders in other apps' private storage. See internal/rootfs.
package main

import (
	"os"

	"github.com/bulgadev/crossaver/internal/rootfs"
)

type stdio struct{}

func (stdio) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (stdio) Write(p []byte) (int, error) { return os.Stdout.Write(p) }
func (stdio) Close() error                { return os.Stdin.Close() }

func main() {
	// su may start the helper in the app's mount namespace, where Android
	// hides other apps' /data/data folders. Init's root shows all of them.
	base := ""
	if _, err := os.Stat("/proc/1/root/data"); err == nil {
		base = "/proc/1/root"
	}
	rootfs.Serve(stdio{}, base)
}
