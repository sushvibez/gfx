//go:build !windows && (!linux || android)

package app

func systemRuns(string, string) bool { return false }

func openFile(string) error { return ErrNoBrowser }

func showFile(string) error { return ErrNoBrowser }
