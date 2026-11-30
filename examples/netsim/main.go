// Command netsim runs the authoritative-server prototype (roadmap G-17)
// headlessly: a server and three clients over a simulated network with
// latency, jitter, loss and duplication, then checks that every client's
// view converged on the server's state. No window, no GPU.
//
//	go run ./netsim -latency 4 -jitter 6 -loss 0.2 -dup 0.1
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/sushvibez/gfx/scene/replicate"
)

func main() {
	latency := flag.Int("latency", 4, "one-way latency, ticks")
	jitter := flag.Int("jitter", 6, "extra delay up to this many ticks (reorders)")
	loss := flag.Float64("loss", 0.2, "packet loss, 0..1")
	dup := flag.Float64("dup", 0.1, "packet duplication, 0..1")
	ticks := flag.Int("ticks", 600, "ticks of play before input stops")
	seed := flag.Uint64("seed", 42, "network seed")
	flag.Parse()

	srv := replicate.NewServer()
	up := &replicate.Net{Latency: *latency, Jitter: *jitter, Loss: *loss, Dup: *dup, Seed: *seed}
	down := &replicate.Net{Latency: *latency, Jitter: *jitter, Loss: *loss, Dup: *dup, Seed: *seed ^ 0xabcdef}
	var clients []*replicate.Client
	for conn := 1; conn <= 3; conn++ {
		srv.Join(conn)
		clients = append(clients, replicate.NewClient(conn, uint32(2*(*latency+*jitter)+4), 8))
	}
	for i := 0; i < *ticks+120; i++ {
		for _, p := range up.Step() {
			srv.Receive(p.To, p.Data)
		}
		for conn, b := range srv.Step() {
			down.Send(conn, b)
		}
		for _, p := range down.Step() {
			clients[p.To-1].Receive(p.Data)
		}
		for k, c := range clients {
			var dx, dy int8
			if i < *ticks {
				ph := (srv.Tick()/30 + uint32(k)) % 4
				dx, dy = [4]int8{1, 0, -1, 0}[ph], [4]int8{0, 1, 0, -1}[ph]
			}
			up.Send(c.Conn, c.Send(dx, dy))
		}
	}
	fmt.Printf("server tick %d; down: %d sent, %d lost, %d duplicated, %d reordered\n", srv.Tick(), down.Sent, down.Lost, down.Duplicated, down.Reordered)
	ok := true
	for _, c := range clients {
		v := c.View()
		st, kept := srv.State(v.Tick)
		match := kept && st.Equal(v)
		ok = ok && match
		fmt.Printf("client %d: view at tick %d (%d behind), %d entities, matches the server: %v\n", c.Conn, v.Tick, srv.Tick()-v.Tick, len(v.Ents), match)
	}
	if !ok {
		fmt.Println("not converged")
		os.Exit(1)
	}
	fmt.Println("converged")
}
