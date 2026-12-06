package mail

import (
	"strings"
	"testing"
)

func TestNewSMTP(t *testing.T) {
	for _, tc := range []struct {
		url, addr string
		implicit  bool
	}{
		{"smtp://mail.example.com", "mail.example.com:587", false},
		{"smtp://u:p@mail.example.com:2525", "mail.example.com:2525", false},
		{"smtps://u:p%40x@mail.example.com", "mail.example.com:465", true},
	} {
		s, err := NewSMTP(tc.url, "transaver <noreply@example.com>")
		if err != nil {
			t.Fatalf("%s: %v", tc.url, err)
		}
		if s.addr != tc.addr || s.implicit != tc.implicit {
			t.Errorf("%s: addr %s implicit %v", tc.url, s.addr, s.implicit)
		}
	}
	for _, bad := range []string{"http://x", "smtp://", "mail.example.com"} {
		if _, err := NewSMTP(bad, "noreply@example.com"); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := NewSMTP("smtp://x.com", "not an address"); err == nil {
		t.Error("bad From accepted")
	}
}

func TestMessage(t *testing.T) {
	s, _ := NewSMTP("smtp://mail.example.com", "transaver <noreply@example.com>")
	msg, err := s.message("ana@example.com", "Sign in to transaver", "line one\nline two\n")
	if err != nil {
		t.Fatal(err)
	}
	m := string(msg)
	for _, want := range []string{
		"From: \"transaver\" <noreply@example.com>\r\n",
		"To: ana@example.com\r\n",
		"Subject: Sign in to transaver\r\n",
		"@example.com>\r\n",
		"\r\n\r\nline one\r\nline two\r\n",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("message lacks %q:\n%s", want, m)
		}
	}
	if _, err := s.message("a@b.co", "bad\r\nBcc: x@y.z", ""); err == nil {
		t.Error("header injection through the subject")
	}
}
