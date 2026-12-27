//go:build !windows && !linux && !darwin

package app

import "os"

func mapFile(*os.File, int) []byte { return nil }
