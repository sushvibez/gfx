//go:build js

package main

import "fmt"

func screenshot(string, uint64, string) error { return fmt.Errorf("screenshots are native-only") }
