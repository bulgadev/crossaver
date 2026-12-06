package server

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestTimeWords(t *testing.T) {
	saoPaulo, _ := time.LoadLocation("America/Sao_Paulo")
	// 6 Dec 2026, 01:30 UTC is still 5 Dec, 22:30 in São Paulo.
	defer func(f func() time.Time) { now = f }(now)
	now = func() time.Time { return time.Date(2026, 12, 6, 1, 30, 0, 0, time.UTC) }

	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Cookie", tzCookie+"=America%2FSao_Paulo")
	ctx := withLocation(r).Context()
	if got := location(ctx); got.String() != saoPaulo.String() {
		t.Fatalf("location from cookie: %v", got)
	}

	for _, tc := range []struct {
		t    time.Time
		want string
	}{
		{time.Date(2026, 12, 6, 0, 10, 0, 0, time.UTC), "today 21:10"}, // 5 Dec there
		{time.Date(2026, 12, 4, 23, 0, 0, 0, time.UTC), "yesterday 20:00"},
		{time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC), "28 Nov"},
		{time.Date(2025, 11, 28, 12, 0, 0, 0, time.UTC), "28 Nov 2025"},
	} {
		if got := when(ctx, tc.t); got != tc.want {
			t.Errorf("when(%v) = %q, want %q", tc.t, got, tc.want)
		}
	}
	if got := exact(ctx, time.Date(2026, 12, 6, 0, 10, 0, 0, time.UTC)); got != "Sat 5 Dec 2026, 21:10" {
		t.Errorf("exact: %q", got)
	}
	if got := ago(now().Add(-5 * time.Minute)); got != "5 minutes ago" {
		t.Errorf("ago: %q", got)
	}

	// A cookie that isn't a zone name is ignored.
	for _, bad := range []string{"..%2F..%2Fetc%2Fpasswd", "Not%2FA_Zone", "%2Fabs"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Cookie", tzCookie+"="+bad)
		if loc := location(withLocation(r).Context()); loc != time.Local {
			t.Errorf("%s gave %v", bad, loc)
		}
	}
}
