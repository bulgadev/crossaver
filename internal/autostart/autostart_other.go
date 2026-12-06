//go:build !linux && !darwin && !windows

package autostart

import "errors"

var errUnsupported = errors.New("autostart: not supported on this system")

func Enable(Entry) error     { return errUnsupported }
func Disable() error         { return errUnsupported }
func Enabled() (bool, error) { return false, errUnsupported }
