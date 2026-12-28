//go:build !windows

package app

func shellThread() func() { return func() {} }
