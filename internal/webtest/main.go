//go:build !js

// Command webtest runs one Go js/wasm program (usually a test binary from
// `GOOS=js GOARCH=wasm go test -c`) in a headless browser with WebGPU and
// exits with the program's exit status. scripts/web-test.sh is the front
// end that builds the test binary and calls this.
//
//	go run ./internal/webtest -wasm build/webtest/gpu.test.wasm -- -test.v -test.run TestWeb
//
// How it works: it serves a page, Go's wasm_exec.js and the wasm file on a
// free 127.0.0.1 port, starts the browser headless on that page with a
// fresh profile directory, and the page posts the program's output (what
// it writes to stdout and stderr) and its exit code back to this server.
// No DevTools protocol is involved. The run is bounded by -timeout; at the
// end only the browser this command started is stopped (by process id,
// with its children) and its profile directory is removed.
//
// Exit status: the program's own, or 124 on timeout, 125 when the browser
// could not be started or went away, 126 when the page has no WebGPU
// adapter (and -need-gpu is set, the default).
//
// The browser is -browser, else $GFX_WEB_BROWSER, else Chrome or Edge
// where they are usually installed. $GFX_WEB_BROWSER_FLAGS adds flags
// (space separated), e.g. "--enable-unsafe-swiftshader".
package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed page.html
var page []byte

func main() {
	wasm := flag.String("wasm", "", "the js/wasm program to run")
	timeout := flag.Duration("timeout", 2*time.Minute, "bound on the whole run")
	browser := flag.String("browser", os.Getenv("GFX_WEB_BROWSER"), "browser executable (Chrome or Edge)")
	profiles := flag.String("profiles", "", "directory to make the browser's profile directory in (default: beside the wasm file)")
	needGPU := flag.Bool("need-gpu", true, "fail with 126 when navigator.gpu has no adapter")
	flag.Parse()
	if *wasm == "" {
		fmt.Fprintln(os.Stderr, "webtest: -wasm is required")
		os.Exit(2)
	}
	os.Exit(run(*wasm, *browser, *profiles, *timeout, *needGPU, flag.Args()))
}

func run(wasm, browser, profiles string, timeout time.Duration, needGPU bool, args []string) int {
	wasmAbs, err := filepath.Abs(wasm)
	if err != nil {
		return fail(err)
	}
	if _, err := os.Stat(wasmAbs); err != nil {
		return fail(err)
	}
	wasmExec, err := findWasmExec()
	if err != nil {
		return fail(err)
	}
	if browser == "" {
		if browser = findBrowser(); browser == "" {
			return fail(fmt.Errorf("no browser found; set GFX_WEB_BROWSER"))
		}
	}
	if profiles == "" {
		profiles = filepath.Dir(wasmAbs)
	}
	profile, err := os.MkdirTemp(profiles, "browser-profile-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(profile)

	exit := make(chan int, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("/wasm_exec.js", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, wasmExec)
	})
	mux.HandleFunc("/main.wasm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/wasm")
		http.ServeFile(w, r, wasmAbs)
	})
	mux.HandleFunc("/config", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"argv":    append([]string{filepath.Base(wasmAbs)}, args...),
			"needGPU": needGPU,
		})
	})
	mux.HandleFunc("/out", func(w http.ResponseWriter, r *http.Request) {
		io.Copy(os.Stdout, r.Body)
	})
	mux.HandleFunc("/exit", func(w http.ResponseWriter, r *http.Request) {
		code, err := strconv.Atoi(r.URL.Query().Get("code"))
		if err != nil {
			code = 125
		}
		select {
		case exit <- code:
		default:
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fail(err)
	}
	defer ln.Close()
	go http.Serve(ln, mux)

	flags := []string{
		"--headless=new",
		"--user-data-dir=" + profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-background-networking",
		"--disable-sync",
		"--enable-unsafe-webgpu",
		"--enable-gpu",
	}
	flags = append(flags, strings.Fields(os.Getenv("GFX_WEB_BROWSER_FLAGS"))...)
	flags = append(flags, "http://"+ln.Addr().String()+"/")
	cmd := exec.Command(browser, flags...)
	if err := cmd.Start(); err != nil {
		return fail(fmt.Errorf("start %s: %w", browser, err))
	}
	gone := make(chan error, 1)
	go func() { gone <- cmd.Wait() }()
	defer stop(cmd, gone)

	select {
	case code := <-exit:
		return code
	case err := <-gone:
		gone <- err
		fmt.Fprintf(os.Stderr, "webtest: the browser exited before the program reported (%v)\n", err)
		return 125
	case <-time.After(timeout):
		fmt.Fprintf(os.Stderr, "webtest: no result after %v\n", timeout)
		return 124
	}
}

// stop ends the browser this command started, and the processes it
// started, and waits for it so its profile directory can be removed.
func stop(cmd *exec.Cmd, gone chan error) {
	if runtime.GOOS == "windows" {
		// Chrome's children outlive a plain kill of the parent for a while
		// and hold the profile open; /T takes the tree under this one id.
		exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	} else {
		cmd.Process.Kill()
	}
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
	}
	time.Sleep(300 * time.Millisecond) // let the children let go of the profile
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "webtest:", err)
	return 125
}

// findWasmExec returns the wasm_exec.js of the Go toolchain on PATH.
func findWasmExec() (string, error) {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return "", fmt.Errorf("go env GOROOT: %w", err)
	}
	root := strings.TrimSpace(string(out))
	for _, dir := range []string{"lib/wasm", "misc/wasm"} {
		p := filepath.Join(root, dir, "wasm_exec.js")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("no wasm_exec.js under %s", root)
}

func findBrowser() string {
	candidates := []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}
