package server

// Times on the panel, as docs/design.md sets out:
//
//   - in history lists, absolute: "today 18:42", "yesterday 21:10",
//     "28 Nov", "28 Nov 2025";
//   - for one recency fact, relative: "5 minutes ago";
//   - always in a <time> whose title has the exact moment.
//
// Absolute times need the viewer's timezone, which only the browser knows.
// static/panel.js keeps it in a cookie; until that's set, the server's own
// zone is used.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sync"
	"time"
	_ "time/tzdata" // the distroless image has no zoneinfo of its own
)

const tzCookie = "transaver_tz"

var (
	zoneName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+\-/]{0,63}$`)
	zones    sync.Map // name → *time.Location
)

type locationKey struct{}

// withLocation puts the viewer's timezone in the request's context.
func withLocation(r *http.Request) *http.Request {
	c, err := r.Cookie(tzCookie)
	if err != nil {
		return r
	}
	name, err := url.QueryUnescape(c.Value)
	if err != nil || !zoneName.MatchString(name) {
		return r
	}
	loc, ok := zones.Load(name)
	if !ok {
		l, err := time.LoadLocation(name)
		if err != nil {
			return r
		}
		loc, _ = zones.LoadOrStore(name, l)
	}
	return r.WithContext(context.WithValue(r.Context(), locationKey{}, loc.(*time.Location)))
}

func location(ctx context.Context) *time.Location {
	if loc, ok := ctx.Value(locationKey{}).(*time.Location); ok {
		return loc
	}
	return time.Local
}

// now is the clock the time words are computed against; tests move it.
var now = time.Now

// when is the absolute form, for history lists.
func when(ctx context.Context, t time.Time) string {
	loc := location(ctx)
	t, today := t.In(loc), now().In(loc)
	day := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, loc) }
	switch days := int(day(today).Sub(day(t)).Hours()/24 + 0.5); {
	case days == 0:
		return "today " + t.Format("15:04")
	case days == 1:
		return "yesterday " + t.Format("15:04")
	case t.Year() == today.Year():
		return t.Format("2 Jan")
	default:
		return t.Format("2 Jan 2006")
	}
}

// ago is the relative form, for "last seen" and the like.
func ago(t time.Time) string {
	d := now().Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute", "minutes") + " ago"
	case d < 48*time.Hour:
		return plural(int(d.Hours()), "hour", "hours") + " ago"
	case d < 60*24*time.Hour:
		return plural(int(d.Hours()/24), "day", "days") + " ago"
	default:
		return t.Format("2 Jan 2006")
	}
}

// exact is the hover text: "Sat 6 Dec 2026, 18:42".
func exact(ctx context.Context, t time.Time) string {
	return t.In(location(ctx)).Format("Mon 2 Jan 2006, 15:04")
}

func machineTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
