//go:build !windows && !linux

package files

func exchange(from, path, aside string) error { return errNoExchange }

func keepMore(path, to string) error { return nil }
