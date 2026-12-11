//go:build !linux

package rootfs

// inherit has nothing to do off Linux: the helper only runs on Android.
func inherit(p string, dir bool) error { return nil }
