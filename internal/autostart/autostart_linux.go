package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// desktopFile is the XDG autostart entry. Every desktop that has a tray
// (KDE, Cinnamon, XFCE, GNOME with an extension, COSMIC) reads it.
func desktopFile() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "autostart", Name+".desktop"), nil
}

// Enable writes the autostart entry, replacing an older one.
func Enable(e Entry) error {
	path, err := desktopFile()
	if err != nil {
		return err
	}
	exec := []string{quoteExec(e.Exe)}
	for _, a := range e.Args {
		exec = append(exec, quoteExec(a))
	}
	content := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=transaver\n" +
		"Comment=Keeps emulator saves in sync\n" +
		"Exec=" + strings.Join(exec, " ") + "\n" +
		"Terminal=false\n" +
		"X-GNOME-Autostart-enabled=true\n"
	return writeFile(path, content)
}

// Disable removes the entry. It's not an error if there is none.
func Disable() error {
	path, err := desktopFile()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Enabled reports whether the entry exists.
func Enabled() (bool, error) {
	path, err := desktopFile()
	if err != nil {
		return false, err
	}
	_, err = os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
