package tray

import "github.com/godbus/dbus/v5"

// notify shows a desktop notification through the freedesktop
// notification service, which every Linux desktop runs.
func notify(n notice) error {
	conn, err := dbus.SessionBus()
	if err != nil {
		return err
	}
	obj := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	return obj.Call("org.freedesktop.Notifications.Notify", 0,
		"transaver", uint32(0), "", n.Title, n.Body, []string{}, map[string]dbus.Variant{}, int32(-1)).Err
}
