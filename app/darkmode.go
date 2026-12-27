package app

import "sync/atomic"

// SystemDark reports whether the user has set the system to dark for its
// programs; known is false where the system doesn't say. On Linux it asks the
// desktop (freedesktop.org's settings portal) with a short-lived program, which
// can take a moment, so call it off the UI goroutine there.
func SystemDark() (dark, known bool) { return systemDark() }

var systemSettings atomic.Uint32

// SystemSettings changes when the system tells its windows that a setting has
// changed, which may be the one SystemDark reads. Only Windows tells; elsewhere
// ask again when the window comes to the front.
func SystemSettings() uint32 { return systemSettings.Load() }
