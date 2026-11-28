// hello is the package command's test game: it checks its package at
// launch, then reads its one asset and its runtime library.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/sushvibez/gfx/content"
)

func main() {
	dir, info, err := content.CheckLaunch()
	if err != nil {
		fmt.Fprintln(os.Stderr, "pre-launch:", err)
		os.Exit(3)
	}
	if info == nil {
		fmt.Fprintln(os.Stderr, "not running from a package")
		os.Exit(4)
	}
	p, err := content.OpenPack(filepath.Join(dir, info.Content))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	h, err := p.Acquire(content.PathID("greeting.bin"), "")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer h.Release()
	lib, err := os.ReadFile(filepath.Join(dir, info.Runtime[0]))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%s | %s | build %s\n", h.Data, lib, info.BuildID.String()[:12])
}
