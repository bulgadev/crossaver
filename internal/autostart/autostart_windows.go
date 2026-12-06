package autostart

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// runKey lists the current user's programs to start at login.
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// Enable adds the program to the Run key, replacing an older value.
func Enable(e Entry) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	parts := []string{quoteWindows(e.Exe)}
	for _, a := range e.Args {
		parts = append(parts, quoteWindows(a))
	}
	return k.SetStringValue(Name, strings.Join(parts, " "))
}

// Disable removes the value. It's not an error if there is none.
func Disable() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(Name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// Enabled reports whether the value exists.
func Enabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	_, _, err = k.GetStringValue(Name)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
