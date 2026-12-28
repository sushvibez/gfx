//go:build windows || linux

package procs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"testing"
	"time"
)

const actEnv = "PROCS_TEST_ACT"

func TestMain(m *testing.M) {
	if os.Getenv(actEnv) != "" {
		act()
		return
	}
	os.Exit(m.Run())
}

const holds = 160 << 20 // what the other program takes

var kept []byte

// act is a program of known use: it holds memory, keeps one thread busy and
// has started one more. It ends with its input, and by itself after a while.
func act() {
	time.AfterFunc(40*time.Second, func() { os.Exit(3) })
	if os.Getenv(actEnv) == "2" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	kept = make([]byte, holds)
	for i := 0; i < len(kept); i += 512 {
		kept[i] = byte(i)
	}
	cmd := exec.Command(os.Args[0], "second")
	cmd.Env = append(os.Environ(), actEnv+"=2")
	in, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		fmt.Println("error", err)
		return
	}
	defer in.Close()
	fmt.Println("ready", cmd.Process.Pid)
	go func() {
		for x := 1.0; ; x = math.Sqrt(x + 1) {
			if x < 0 {
				fmt.Println(x)
			}
		}
	}()
	_, _ = io.Copy(io.Discard, os.Stdin)
	runtime.KeepAlive(kept)
}

// other starts the program of known use.
func other(t *testing.T, args ...string) (cmd *exec.Cmd, second int) {
	t.Helper()
	cmd = exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), actEnv+"=1", "GOMAXPROCS=2")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Sscanf(line, "ready %d", &second); err != nil {
		t.Fatal(line)
	}
	return cmd, second
}

func near(a, b, part float64) bool { return math.Abs(a-b) <= part*math.Max(math.Abs(a), math.Abs(b)) }

// The figures are the system's own, asked for that one process in another way.
func TestKnownUse(t *testing.T) {
	cmd, second := other(t)
	var m Meter
	if _, err := m.Read(); err != nil {
		t.Fatal(err)
	}
	was := systemsOwn(t, cmd.Process.Pid)
	begun := time.Now()
	time.Sleep(2 * time.Second)
	r, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	is, span := systemsOwn(t, cmd.Process.Pid), time.Since(begun)
	p, ok := r.Get(cmd.Process.Pid)
	if !ok {
		t.Fatal("the program is not in the list")
	}
	const mb = 1 << 20
	t.Logf("reading %d processes took %v", len(r.List), r.Took)
	t.Logf("memory %.1f MB, the system says %.1f; committed %.1f, the system says %.1f", float64(p.Memory)/mb, float64(is.memory)/mb, float64(p.Committed)/mb, float64(is.committed)/mb)
	if p.Memory < holds || !near(float64(p.Memory), float64(is.memory), 0.03) || !near(float64(p.Committed), float64(is.committed), 0.03) {
		t.Error("the memory does not agree")
	}
	own := Share(is.cpu-was.cpu, span)
	t.Logf("processors %.2f %%, the system says %.2f %%; one of %d is %.2f %%", 100*r.Share(p.Pid), 100*own, runtime.NumCPU(), 100/float64(runtime.NumCPU()))
	if own <= 0 || !near(r.Share(p.Pid), own, 0.05) {
		t.Error("the processor time does not agree")
	}
	if q, ok := r.Get(os.Getpid()); !ok || q.Started.After(time.Now()) || time.Since(q.Started) > time.Hour {
		t.Errorf("this process: %+v", q)
	}
	var under []int
	me, _ := r.Get(os.Getpid())
	for _, q := range r.Under(me) {
		under = append(under, q.Pid)
	}
	if !slices.Contains(under, cmd.Process.Pid) || !slices.Contains(under, second) || under[0] != os.Getpid() {
		t.Errorf("under this process %v, want %d and %d too", under, cmd.Process.Pid, second)
	}
	if c, err := Computer(); err != nil || c.Memory < 1<<30 || c.Free == 0 || c.Free > c.Memory || c.Processors < 1 {
		t.Errorf("the computer: %+v, %v", c, err)
	}
}

func TestArgsAndEnd(t *testing.T) {
	cmd, second := other(t, "a word", `with "quotes" and \`, "", "grüße")
	r, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := r.Get(cmd.Process.Pid)
	if !ok {
		t.Fatal("the program is not in the list")
	}
	got, err := Args(p)
	if err != nil || len(got) != 5 || !slices.Equal(got[1:], cmd.Args[1:]) {
		t.Errorf("its words are %q, %v", got, err)
	}
	// The same number at another time is another process.
	wrong := p
	wrong.Started = p.Started.Add(-time.Second)
	if err := End(wrong); !errors.Is(err, ErrGone) {
		t.Errorf("another process with its number: %v", err)
	}
	if _, err := Args(wrong); !errors.Is(err, ErrGone) {
		t.Errorf("the words of another process with its number: %v", err)
	}
	if err := End(Process{Pid: p.Pid}); !errors.Is(err, ErrGone) {
		t.Errorf("a process without its start: %v", err)
	}
	if r, _ = Read(); r != nil {
		if q, ok := r.Get(p.Pid); !ok || !q.Is(p) {
			t.Fatal("the program has ended without having been meant")
		}
	}
	if err := End(p); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the program goes on")
	}
	if err := End(p); !errors.Is(err, ErrGone) {
		t.Errorf("a process that has ended: %v", err)
	}
	// What it started lost its input, and ends by itself.
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if r, err = Read(); err != nil {
			t.Fatal(err)
		}
		if _, ok := r.Get(second); !ok {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the second program goes on")
		}
	}
}

// A number that the system has given out again leads to nobody else's.
func TestChildrenAreYounger(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	p := func(pid, parent, sec int) Process {
		return Process{Pid: pid, Parent: parent, Started: at.Add(time.Duration(sec) * time.Second)}
	}
	r := newReading(at, []Process{p(10, 1, 5), p(11, 10, 6), p(12, 10, 2), p(13, 11, 7), p(14, 13, 8), p(20, 20, 1), p(13+2, 14, 9)})
	var got []int
	root, _ := r.Get(10)
	for _, q := range r.Under(root) {
		got = append(got, q.Pid)
	}
	if want := []int{10, 11, 13, 14, 15}; !slices.Equal(got, want) {
		t.Errorf("under 10: %v, want %v", got, want)
	}
	own, _ := r.Get(20)
	if n := len(r.Under(own)); n != 1 {
		t.Errorf("a process that is its own parent has %d under it", n)
	}
}

func TestShares(t *testing.T) {
	at, n := time.Unix(1_800_000_000, 0), time.Duration(runtime.NumCPU())
	old := at.Add(-time.Hour)
	a := newReading(at, []Process{{Pid: 1, Started: old, CPU: time.Second}, {Pid: 2, Started: old, CPU: time.Second}, {Pid: 4, Started: old, CPU: 9 * time.Second}})
	b := newReading(at.Add(2*time.Second), []Process{
		{Pid: 1, Started: old, CPU: time.Second + n*time.Second},         // half of all
		{Pid: 2, Started: at.Add(time.Second), CPU: n * time.Second / 2}, // another process with its number
		{Pid: 3, Started: at.Add(1900 * time.Millisecond), CPU: 0},       // new
		{Pid: 4, Started: old, CPU: 8 * time.Second},                     // less than before
		{Pid: 5, Started: old, CPU: time.Hour},                           // could not be seen before
	})
	b.compare(a)
	for pid, want := range map[int]float64{1: 0.5, 2: 0.25, 3: 0, 4: 0, 5: 0, 6: 0} {
		if got := b.Share(pid); math.Abs(got-want) > 1e-9 {
			t.Errorf("process %d has %v of the processors, want %v", pid, got, want)
		}
	}
}

func BenchmarkRead(b *testing.B) {
	for b.Loop() {
		if _, err := Read(); err != nil {
			b.Fatal(err)
		}
	}
}
