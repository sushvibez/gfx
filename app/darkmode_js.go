package app

import "syscall/js"

func systemDark() (dark, known bool) {
	if js.Global().Get("matchMedia").Type() != js.TypeFunction {
		return false, false
	}
	return js.Global().Call("matchMedia", "(prefers-color-scheme: dark)").Get("matches").Bool(), true
}
