package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// openBrowser opens url in the default browser, without waiting for it.
// It fails on machines with no desktop, such as a server reached over SSH,
// and the caller then prints the link instead.
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no desktop session")
		}
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap it; xdg-open and friends exit once they hand off
	return nil
}
