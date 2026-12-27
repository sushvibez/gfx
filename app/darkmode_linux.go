//go:build linux && !android

package app

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

func systemDark() (dark, known bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "dbus-send", "--session", "--print-reply=literal", "--reply-timeout=2000",
		"--dest=org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop", "org.freedesktop.portal.Settings.Read",
		"string:org.freedesktop.appearance", "string:color-scheme").Output()
	if err != nil {
		return false, false
	}
	return colorScheme(string(out))
}

// colorScheme reads the portal's answer, "variant variant uint32 1": 1 is dark,
// 2 light, 0 no preference.
func colorScheme(reply string) (dark, known bool) {
	f := strings.Fields(reply)
	if len(f) == 0 {
		return false, false
	}
	n := f[len(f)-1]
	return n == "1", n == "1" || n == "2"
}
