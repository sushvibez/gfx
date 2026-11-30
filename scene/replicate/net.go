package replicate

import "sort"

// Net simulates one direction of a network, one step per tick: each
// packet arrives Latency ticks after it was sent plus up to Jitter more
// (so later packets can overtake earlier ones), unless lost (Loss), and is
// sometimes delivered twice (Dup). Every choice comes from Seed, so a run
// is reproducible.
type Net struct {
	Latency, Jitter int
	Loss, Dup       float64
	Seed            uint64

	now                               int
	seq                               int
	queue                             []packet
	Sent, Lost, Duplicated, Reordered int
	lastDelivered                     map[int]int // per receiver: the send order of the last packet delivered
}

// Packet is a delivered message.
type Packet struct {
	To   int
	Data []byte
}

type packet struct {
	Packet
	due, seq int
}

func (n *Net) rand() float64 {
	n.Seed += 0x9e3779b97f4a7c15
	z := n.Seed
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	return float64(z>>11) / float64(1<<53)
}

// Send queues a message for a receiver.
func (n *Net) Send(to int, data []byte) {
	n.Sent++
	n.seq++
	if n.rand() < n.Loss {
		n.Lost++
		return
	}
	copies := 1
	if n.rand() < n.Dup {
		copies, n.Duplicated = 2, n.Duplicated+1
	}
	for i := 0; i < copies; i++ {
		due := n.now + n.Latency + int(n.rand()*float64(n.Jitter+1))
		n.queue = append(n.queue, packet{Packet: Packet{To: to, Data: data}, due: due, seq: n.seq})
	}
}

// Step advances a tick and returns the packets that arrive in it.
func (n *Net) Step() []Packet {
	n.now++
	if n.lastDelivered == nil {
		n.lastDelivered = map[int]int{}
	}
	sort.SliceStable(n.queue, func(i, j int) bool { return n.queue[i].due < n.queue[j].due })
	var out []Packet
	k := 0
	for k < len(n.queue) && n.queue[k].due <= n.now {
		p := n.queue[k]
		if p.seq < n.lastDelivered[p.To] {
			n.Reordered++
		}
		n.lastDelivered[p.To] = max(n.lastDelivered[p.To], p.seq)
		out = append(out, p.Packet)
		k++
	}
	n.queue = n.queue[k:]
	return out
}

// Quiet reports whether nothing is in flight.
func (n *Net) Quiet() bool { return len(n.queue) == 0 }
