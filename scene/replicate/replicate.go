// Package replicate is a prototype of authoritative multiplayer (roadmap
// G-17): a server that owns the game state and runs with no window or GPU
// (this package imports neither), clients that send it input and receive
// snapshots, and a simulated network between them. Prediction and
// reconciliation on the client are follow-up work: a client here shows
// the server's state as of the last snapshot it applied.
//
// The rules:
//
//   - The server is the only authority. It steps the game at fixed ticks;
//     a client's input moves only that client's avatar (the server knows
//     the sender by its connection, never by what the message says).
//   - Entities carry stable IDs: assigned by the server once, never
//     reused, the same in every snapshot and on every client, so a client
//     can follow an entity across snapshots and learns of its removal by
//     ID.
//   - Each tick the server sends every client a snapshot: the changes from
//     the last state that client acknowledged (or the whole state when it
//     has acknowledged none the server still keeps). A client applies a
//     snapshot only if it is newer than the last one it applied and it
//     holds the snapshot's base; older (reordered), duplicate and
//     baseless snapshots are dropped, and acknowledgements make the server
//     resend from what did arrive.
//   - A client stamps each input with the tick it is for, Lead ticks ahead
//     of the newest snapshot it has (covering the round trip: the snapshot
//     is a trip old, and the input has a trip to make), and
//     repeats its last Redundancy inputs in every message, so a lost
//     message loses no input. The server applies the input stamped for
//     each tick, or holds the previous one when none arrived in time.
//   - Messages cross the network as bytes (JSON), so what converges is
//     what was serialised, not shared memory.
package replicate

import (
	"encoding/json"
	"maps"
	"slices"
)

// EntityID is an entity's stable identity.
type EntityID uint64

// Entity kinds.
const (
	KindAvatar uint8 = iota + 1
	KindPickup
)

// Entity is one replicated entity.
type Entity struct {
	ID    EntityID `json:"id"`
	Kind  uint8    `json:"k"`
	Owner int      `json:"o,omitempty"` // an avatar's client
	X, Y  float32
}

// State is the game state at a tick.
type State struct {
	Tick uint32
	Ents map[EntityID]Entity
}

func (s State) clone() State { return State{Tick: s.Tick, Ents: maps.Clone(s.Ents)} }

// Equal reports whether two states hold the same entities (ticks aside).
func (s State) Equal(o State) bool { return maps.Equal(s.Ents, o.Ents) }

// Snapshot is the change from the state at Base (0: from nothing) to the
// state at Tick.
type Snapshot struct {
	Tick    uint32     `json:"t"`
	Base    uint32     `json:"b"`
	Set     []Entity   `json:"set,omitempty"`
	Removed []EntityID `json:"rm,omitempty"`
}

// diff is the snapshot from base to cur, in ID order.
func diff(base, cur State) Snapshot {
	s := Snapshot{Tick: cur.Tick, Base: base.Tick}
	for _, id := range slices.Sorted(maps.Keys(cur.Ents)) {
		if e, ok := base.Ents[id]; !ok || e != cur.Ents[id] {
			s.Set = append(s.Set, cur.Ents[id])
		}
	}
	for _, id := range slices.Sorted(maps.Keys(base.Ents)) {
		if _, ok := cur.Ents[id]; !ok {
			s.Removed = append(s.Removed, id)
		}
	}
	return s
}

// apply is base changed by the snapshot.
func apply(base State, s Snapshot) State {
	out := base.clone()
	out.Tick = s.Tick
	if out.Ents == nil {
		out.Ents = map[EntityID]Entity{}
	}
	for _, e := range s.Set {
		out.Ents[e.ID] = e
	}
	for _, id := range s.Removed {
		delete(out.Ents, id)
	}
	return out
}

// Input is a client's input for one tick.
type Input struct {
	Tick   uint32 `json:"t"`
	DX, DY int8
}

// ClientMsg is what a client sends: the newest snapshot tick it applied
// and its recent inputs.
type ClientMsg struct {
	Client int     `json:"c"` // what the client claims; the server ignores it
	Ack    uint32  `json:"a"`
	Inputs []Input `json:"in"`
}

// history is the number of ticks of state kept as snapshot bases.
const history = 64

// Server is the authoritative game.
type Server struct {
	state   State
	nextID  EntityID
	clients map[int]*serverClient
	past    map[uint32]State // the last history ticks' states
	order   []int            // clients in join order
	born    map[EntityID]uint32
}

type serverClient struct {
	avatar  EntityID
	ack     uint32
	inputs  map[uint32]Input
	held    Input
	applied map[uint32]Input // the inputs that arrived in time, by tick
}

// NewServer starts an empty game at tick 0.
func NewServer() *Server {
	s := &Server{state: State{Ents: map[EntityID]Entity{}}, nextID: 1, clients: map[int]*serverClient{}, past: map[uint32]State{}, born: map[EntityID]uint32{}}
	s.past[0] = s.state.clone()
	return s
}

// Tick is the server's current tick.
func (s *Server) Tick() uint32 { return s.state.Tick }

// State is the server's state at a tick it still keeps.
func (s *Server) State(tick uint32) (State, bool) {
	st, ok := s.past[tick]
	return st, ok
}

func (s *Server) spawn(e Entity) EntityID {
	e.ID = s.nextID
	s.nextID++
	s.state.Ents[e.ID] = e
	s.born[e.ID] = s.state.Tick
	return e.ID
}

// Join adds a client (connection conn) with an avatar.
func (s *Server) Join(conn int) {
	id := s.spawn(Entity{Kind: KindAvatar, Owner: conn, X: float32(2 * conn)})
	s.clients[conn] = &serverClient{avatar: id, inputs: map[uint32]Input{}, applied: map[uint32]Input{}}
	s.order = append(s.order, conn)
}

// Receive takes a message that arrived on connection conn.
func (s *Server) Receive(conn int, b []byte) {
	c := s.clients[conn]
	var m ClientMsg
	if c == nil || json.Unmarshal(b, &m) != nil {
		return
	}
	if m.Ack > c.ack {
		c.ack = m.Ack
	}
	for _, in := range m.Inputs {
		if in.Tick > s.state.Tick { // a tick still to come
			c.inputs[in.Tick] = in
		}
	}
}

// Step runs one tick and returns each client's snapshot, encoded, by
// connection.
func (s *Server) Step() map[int][]byte {
	t := s.state.Tick + 1
	s.state.Tick = t
	for _, conn := range s.order {
		c := s.clients[conn]
		if in, ok := c.inputs[t]; ok {
			c.held = in
			c.applied[t] = in
			delete(c.inputs, t)
		}
		a := s.state.Ents[c.avatar]
		a.X += 0.1 * float32(c.held.DX)
		a.Y += 0.1 * float32(c.held.DY)
		s.state.Ents[c.avatar] = a
	}
	// Pickups: one appears every 20 ticks, each lasts 50.
	if t%20 == 0 {
		s.spawn(Entity{Kind: KindPickup, X: float32(t%97) / 10, Y: float32(t%53) / 10})
	}
	for id, e := range s.state.Ents {
		if e.Kind == KindPickup && t >= s.born[id]+50 {
			delete(s.state.Ents, id)
			delete(s.born, id)
		}
	}
	s.past[t] = s.state.clone()
	delete(s.past, t-history)
	out := map[int][]byte{}
	for _, conn := range s.order {
		c := s.clients[conn]
		base, ok := s.past[c.ack]
		if !ok || c.ack == 0 {
			base = State{}
		}
		b, _ := json.Marshal(diff(base, s.state))
		out[conn] = b
	}
	return out
}

// Client is one player's end.
type Client struct {
	Conn       int
	Lead       uint32 // ticks ahead of the newest snapshot its input is stamped for
	Redundancy int    // inputs repeated in each message

	view    State
	have    map[uint32]State // applied states, the bases a snapshot may name
	pending []Input
	sent    map[uint32]Input // every input stamped, by tick (tests)
	Dropped int              // snapshots dropped (old, duplicate or baseless)
}

// NewClient returns a client for a connection.
func NewClient(conn int, lead uint32, redundancy int) *Client {
	return &Client{Conn: conn, Lead: lead, Redundancy: redundancy, have: map[uint32]State{0: {Ents: map[EntityID]Entity{}}}, sent: map[uint32]Input{}}
}

// View is the state as of the last applied snapshot.
func (c *Client) View() State { return c.view }

// Receive takes an encoded snapshot.
func (c *Client) Receive(b []byte) {
	var s Snapshot
	if json.Unmarshal(b, &s) != nil {
		return
	}
	base, ok := c.have[s.Base]
	if s.Tick <= c.view.Tick || !ok {
		c.Dropped++
		return
	}
	c.view = apply(base, s)
	c.have[s.Tick] = c.view
	for t := range c.have {
		if t+history < s.Tick && t != 0 {
			delete(c.have, t)
		}
	}
}

// Send stamps the input for the tick Lead ahead of the newest snapshot and
// returns the encoded message carrying it and the recent ones.
func (c *Client) Send(dx, dy int8) []byte {
	in := Input{Tick: c.view.Tick + c.Lead, DX: dx, DY: dy}
	if n := len(c.pending); n > 0 && c.pending[n-1].Tick >= in.Tick {
		in.Tick = c.pending[n-1].Tick + 1 // never two inputs for a tick
	}
	c.pending = append(c.pending, in)
	c.sent[in.Tick] = in
	if len(c.pending) > c.Redundancy {
		c.pending = c.pending[len(c.pending)-c.Redundancy:]
	}
	b, _ := json.Marshal(ClientMsg{Client: c.Conn, Ack: c.view.Tick, Inputs: c.pending})
	return b
}
