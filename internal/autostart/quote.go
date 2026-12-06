package autostart

import "strings"

// quoteExec quotes an argument for a desktop entry's Exec key, as the
// Desktop Entry Specification describes: double quotes around anything
// with a reserved character, and backslashes before ", `, $ and \.
// Percent signs start field codes there, so they're doubled.
func quoteExec(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	if s != "" && !strings.ContainsAny(s, " \t\n\"'\\><~|&;$*?#()`") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	return `"` + r.Replace(s) + `"`
}

// quoteWindows quotes an argument the way CommandLineToArgvW reads it:
// backslashes are literal unless they come before a quote, where each
// pair is one backslash and an odd one escapes the quote.
func quoteWindows(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for _, c := range s {
		switch c {
		case '\\':
			slashes++
			continue
		case '"':
			b.WriteString(strings.Repeat(`\`, 2*slashes+1))
		default:
			b.WriteString(strings.Repeat(`\`, slashes))
		}
		slashes = 0
		b.WriteRune(c)
	}
	// Before the closing quote, backslashes have to be doubled.
	b.WriteString(strings.Repeat(`\`, 2*slashes))
	b.WriteByte('"')
	return b.String()
}
