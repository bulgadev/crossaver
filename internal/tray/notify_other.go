//go:build !linux && !darwin

package tray

import "errors"

// notify isn't there yet on Windows: a toast needs an app identity that
// an installer registers. The tray's status line still says what's wrong.
func notify(notice) error { return errors.New("tray: notifications aren't supported here yet") }
