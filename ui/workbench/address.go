package workbench

import (
	"net/url"
	"strings"
)

// MaxAddress is how long a link's address may be.
const MaxAddress = 2000

// WebAddress is what may be given to the browser of a link in a file, "" for
// anything but a page or a mail address.
func WebAddress(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > MaxAddress || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f || strings.ContainsRune("\"<>`", r) }) {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" || u.User != nil {
			return ""
		}
	case "mailto":
		if u.Opaque == "" {
			return ""
		}
	default:
		return ""
	}
	return u.String()
}
