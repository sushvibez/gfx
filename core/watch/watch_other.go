//go:build !windows && !linux

package watch

type system struct{}

func (w *Watcher) start() error       { return ErrNone }
func (w *Watcher) set([]Folder) error { return ErrNone }
func (w *Watcher) stop()              {}
