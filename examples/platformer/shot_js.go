//go:build js

package main

import "fmt"

func screenshot(*route, uint64, string) error { return fmt.Errorf("screenshots are native-only") }

func traceRoute(*route, string) error { return fmt.Errorf("frame traces are native-only") }
