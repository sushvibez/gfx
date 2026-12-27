//go:build !windows && !js && (!linux || android)

package app

func systemDark() (dark, known bool) { return false, false }
