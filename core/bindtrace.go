package core

import (
	"fmt"
	"runtime"
	"time"
)

// Binding tracing (roadmap UI-29): with a hook set, every binding
// evaluation is reported with where the binding was made and how long it
// took. Bindings made while the hook is set carry their site (file:line of
// the Bind call); others report "". With no hook nothing is recorded and a
// binding costs one nil check more.

var bindTrace func(site string, d time.Duration)

// SetBindingTrace installs the hook (nil turns tracing off).
func SetBindingTrace(fn func(site string, d time.Duration)) { bindTrace = fn }

// bindSite is the caller of Bind, while tracing.
func bindSite(skip int) string {
	if bindTrace == nil {
		return ""
	}
	_, file, line, ok := runtime.Caller(skip)
	if !ok {
		return ""
	}
	for i := len(file) - 1; i >= 0; i-- { // the last two path elements
		if file[i] == '/' {
			for j := i - 1; j >= 0; j-- {
				if file[j] == '/' {
					file = file[j+1:]
					break
				}
			}
			break
		}
	}
	return fmt.Sprintf("%s:%d", file, line)
}
