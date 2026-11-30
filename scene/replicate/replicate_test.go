package replicate

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// session is a server and three clients over two simulated links.
type session struct {
	srv      *Server
	clients  []*Client
	up, down *Net
	moves    func(tick uint32, c int) (int8, int8)
}

func newSession(latency, jitter int, loss, dup float64, seed uint64) *session {
	s := &session{srv: NewServer(),
		up:   &Net{Latency: latency, Jitter: jitter, Loss: loss, Dup: dup, Seed: seed},
		down: &Net{Latency: latency, Jitter: jitter, Loss: loss, Dup: dup, Seed: seed ^ 0xabcdef}}
	for conn := 1; conn <= 3; conn++ {
		s.srv.Join(conn)
		s.clients = append(s.clients, NewClient(conn, uint32(2*(latency+jitter)+4), 8))
	}
	// Each client walks a fixed pattern of its own.
	s.moves = func(tick uint32, c int) (int8, int8) {
		ph := (tick/30 + uint32(c)) % 4
		return [4]int8{1, 0, -1, 0}[ph], [4]int8{0, 1, 0, -1}[ph]
	}
	return s
}

// tick runs one tick of everything; quiet clients send no movement.
func (s *session) tick(moving bool) {
	for _, p := range s.up.Step() {
		s.srv.Receive(p.To, p.Data)
	}
	for conn, b := range s.srv.Step() {
		s.down.Send(conn, b)
	}
	for _, p := range s.down.Step() {
		s.clients[p.To-1].Receive(p.Data)
	}
	for i, c := range s.clients {
		var dx, dy int8
		if moving {
			dx, dy = s.moves(s.srv.Tick(), i)
		}
		s.up.Send(c.Conn, c.Send(dx, dy))
	}
}

// TestReplicationConverges (roadmap G-17): over latency, jitter that
// reorders, loss and duplication, every client's view converges on the
// server's state — exactly, entity by entity — once input stops, and on
// the way each applied view is exactly the server's state at that tick.
func TestReplicationConverges(t *testing.T) {
	for _, n := range []struct {
		name      string
		lat, jit  int
		loss, dup float64
	}{
		{"perfect", 0, 0, 0, 0},
		{"lag", 6, 0, 0, 0},
		{"lag+jitter (reordering)", 4, 6, 0, 0},
		{"lag+jitter+20% loss+10% dup", 4, 6, 0.2, 0.1},
		{"50% loss", 3, 3, 0.5, 0},
	} {
		s := newSession(n.lat, n.jit, n.loss, n.dup, 42)
		mismatch := 0
		for i := 0; i < 600; i++ {
			s.tick(true)
			for _, c := range s.clients {
				if v := c.View(); v.Tick > 0 {
					if st, ok := s.srv.State(v.Tick); ok && !st.Equal(v) {
						mismatch++
					}
				}
			}
		}
		for i := 0; i < 120; i++ {
			s.tick(false)
		}
		if mismatch != 0 {
			t.Errorf("%s: %d views differed from the server's state at their tick", n.name, mismatch)
		}
		now, _ := s.srv.State(s.srv.Tick())
		for _, c := range s.clients {
			v := c.View()
			lag := s.srv.Tick() - v.Tick
			if st, _ := s.srv.State(v.Tick); !st.Equal(v) || lag > uint32(n.lat+n.jit+12) {
				t.Errorf("%s: client %d at tick %d (server %d) does not match", n.name, c.Conn, v.Tick, s.srv.Tick())
			}
			// With input stopped, the avatars are still: the view's avatars
			// are where the server has them now.
			for id, e := range now.Ents {
				if e.Kind == KindAvatar && v.Ents[id] != e {
					t.Errorf("%s: client %d sees avatar %d at %v, server %v", n.name, c.Conn, id, v.Ents[id], e)
				}
			}
		}
		if n.jit > 0 && s.down.Reordered == 0 {
			t.Errorf("%s: no packet was reordered: the case proves nothing", n.name)
		}
		if n.loss > 0 && (s.down.Lost == 0 || s.up.Lost == 0) {
			t.Errorf("%s: nothing was lost", n.name)
		}
		dropped := 0
		for _, c := range s.clients {
			dropped += c.Dropped
		}
		t.Logf("%-28s down: %d sent, %d lost, %d dup, %d reordered; snapshots dropped by clients %d",
			n.name, s.down.Sent, s.down.Lost, s.down.Duplicated, s.down.Reordered, dropped)
	}
}

// TestReplicationInputsArrive: under loss and reordering, the redundant,
// lead-stamped inputs arrive in time: up to 30% loss every input a client
// stamped for a tick the server has run was applied at that tick,
// unchanged; at 50% loss all but a bounded few.
func TestReplicationInputsArrive(t *testing.T) {
	for _, loss := range []float64{0, 0.3, 0.5} {
		s := newSession(4, 5, loss, 0.1, 7)
		for i := 0; i < 400; i++ {
			s.tick(true)
		}
		total, missed := 0, 0
		for _, c := range s.clients {
			sc := s.srv.clients[c.Conn]
			for tk, in := range c.sent {
				if tk > s.srv.Tick() {
					continue // not run yet
				}
				total++
				if got, ok := sc.applied[tk]; !ok || got != in {
					missed++
				}
			}
		}
		t.Logf("loss %.0f%%: %d of %d stamped inputs missed", 100*loss, missed, total)
		// Eight copies of each input: none lost up to 30% loss; at 50% an
		// input is lost when all eight messages are (0.5⁸ ≈ 0.4%) or the
		// stale view stamps it late — the server then holds the previous
		// one. Bounded at 2%.
		limit := 0
		if loss >= 0.5 {
			limit = total / 50
		}
		if total < 1000 || missed > limit {
			t.Errorf("loss %.0f%%: %d of %d inputs missed (at most %d)", 100*loss, missed, total, limit)
		}
	}
}

// TestReplicationStableIDs: entity IDs are never reused, an entity keeps
// its ID in every snapshot, and a removed one disappears from the client
// by ID.
func TestReplicationStableIDs(t *testing.T) {
	s := newSession(2, 2, 0.1, 0, 3)
	seen := map[EntityID]uint8{}
	gone := map[EntityID]bool{}
	for i := 0; i < 300; i++ {
		before := s.srv.state.clone()
		s.tick(true)
		for id, e := range s.srv.state.Ents {
			if k, ok := seen[id]; ok && k != e.Kind {
				t.Fatalf("ID %d changed kind", id)
			}
			if gone[id] {
				t.Fatalf("ID %d reused after removal", id)
			}
			seen[id] = e.Kind
		}
		for id := range before.Ents {
			if _, ok := s.srv.state.Ents[id]; !ok {
				gone[id] = true
			}
		}
	}
	if len(gone) < 3 {
		t.Fatalf("only %d removals in the run", len(gone))
	}
	for i := 0; i < 60; i++ {
		s.tick(false)
	}
	for _, c := range s.clients {
		for id := range c.View().Ents {
			if gone[id] {
				if st, _ := s.srv.State(c.View().Tick); st.Ents[id].ID != id {
					t.Errorf("client %d still shows removed entity %d", c.Conn, id)
				}
			}
		}
	}
}

// TestReplicationAuthority: a message claiming another client's identity
// moves only the sender's avatar; malformed bytes are ignored.
func TestReplicationAuthority(t *testing.T) {
	srv := NewServer()
	srv.Join(1)
	srv.Join(2)
	forged, _ := json.Marshal(ClientMsg{Client: 2, Inputs: []Input{{Tick: 1, DX: 1}}})
	srv.Receive(1, forged)
	srv.Receive(1, []byte("not json"))
	srv.Step()
	st, _ := srv.State(1)
	for _, e := range st.Ents {
		if e.Kind != KindAvatar {
			continue
		}
		moved := e.X != float32(2*e.Owner)
		if moved != (e.Owner == 1) {
			t.Errorf("avatar of client %d moved %v", e.Owner, moved)
		}
	}
}

// TestServerNeedsNoWindowOrGPU: the server's package pulls in no window,
// GPU or renderer code.
func TestServerNeedsNoWindowOrGPU(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skip("go list unavailable:", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, bad := range []string{"/gfx/app", "/gfx/gpu", "/gfx/render", "/gfx/ffi", "/gfx/ui"} {
			if strings.Contains(dep, bad) {
				t.Errorf("the server depends on %s", dep)
			}
		}
	}
}
