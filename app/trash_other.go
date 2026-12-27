//go:build !windows && (!linux || android)

package app

func hasTrash(string) bool { return false }

func trash(string) error { return ErrNoTrash }

func inUse(string) string { return "" }
