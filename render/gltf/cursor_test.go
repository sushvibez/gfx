package gltf

import (
	"math"
	"math/rand"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// SampleCursor must give the pose SampleInto gives, bit for bit, whatever
// order the times come in: SampleInto (the binary search) is the reference
// in every test here.

// cursorClip is a clip over nodes nodes with every shape of channel the
// sampler has a branch for: LINEAR and STEP, many keys and one and two,
// uneven spacing, repeated times (a zero span), a channel on a node the pose
// does not have, one with no keys, and with broken one whose times do not
// ascend and one with a NaN time.
func cursorClip(rng *rand.Rand, nodes int, broken bool) *Animation {
	a := &Animation{Name: "c"}
	add := func(node int, path AnimPath, times []float32, step bool) {
		c := AnimChannel{Node: node, Path: path, Times: times, Step: step}
		for range times {
			if path == PathRotation {
				c.Rot = append(c.Rot, core.Quat{X: rng.Float32() - 0.5, Y: rng.Float32() - 0.5, Z: rng.Float32() - 0.5, W: rng.Float32() - 0.5}.Normalize())
			} else {
				c.Vec = append(c.Vec, core.V3(rng.Float32()*4-2, rng.Float32()*4-2, rng.Float32()*4-2))
			}
		}
		if n := len(times); n > 0 && times[n-1] > a.Duration {
			a.Duration = times[n-1]
		}
		a.Channels = append(a.Channels, c)
	}
	keyTimes := func(n int) []float32 {
		ts := make([]float32, n)
		t := rng.Float32() * 0.2
		for i := range ts {
			ts[i] = t
			switch rng.Intn(6) {
			case 0: // a repeated time
			case 1:
				t += 0.5 * rng.Float32()
			default:
				t += 1.0 / 30
			}
		}
		return ts
	}
	for n := 0; n < nodes; n++ {
		for _, path := range []AnimPath{PathTranslation, PathRotation, PathScale} {
			keys := []int{1, 2, 3, 7, 40, 300}[rng.Intn(6)]
			add(n, path, keyTimes(keys), rng.Intn(3) == 0)
		}
	}
	add(nodes+3, PathTranslation, keyTimes(5), false) // no such node
	add(-1, PathRotation, keyTimes(5), false)
	add(0, PathScale, nil, false) // no keys
	if broken {
		ts := keyTimes(50)
		ts[20], ts[30] = ts[30], ts[20]
		ts[10] = ts[45]
		add(1, PathTranslation, ts, false)
		ts = keyTimes(50)
		ts[25] = float32(math.NaN())
		add(2, PathRotation, ts, false)
		ts = keyTimes(9)
		for i, j := 0, len(ts)-1; i < j; i, j = i+1, j-1 {
			ts[i], ts[j] = ts[j], ts[i]
		}
		add(3, PathScale, ts, true)
	}
	return a
}

func restPose(n int) Pose {
	nodes := make([]Node, n)
	for i := range nodes {
		nodes[i] = Node{T: core.V3(float32(i), 1, 2), R: core.QuatIdentity(), S: core.V3(1, 1, 1), HasTRS: true}
	}
	return NewPose(nodes)
}

// samePose fails unless a and b hold the same bits (NaN included).
func samePose(t *testing.T, what string, a, b Pose) {
	t.Helper()
	if a.Len() != b.Len() {
		t.Fatalf("%s: lengths %d and %d", what, a.Len(), b.Len())
	}
	bits := math.Float32bits
	for i := 0; i < a.Len(); i++ {
		p, q := a.T[i], b.T[i]
		if bits(p.X) != bits(q.X) || bits(p.Y) != bits(q.Y) || bits(p.Z) != bits(q.Z) {
			t.Fatalf("%s: node %d translation %v, want %v", what, i, p, q)
		}
		p, q = a.S[i], b.S[i]
		if bits(p.X) != bits(q.X) || bits(p.Y) != bits(q.Y) || bits(p.Z) != bits(q.Z) {
			t.Fatalf("%s: node %d scale %v, want %v", what, i, p, q)
		}
		r, s := a.R[i], b.R[i]
		if bits(r.X) != bits(s.X) || bits(r.Y) != bits(s.Y) || bits(r.Z) != bits(s.Z) || bits(r.W) != bits(s.W) {
			t.Fatalf("%s: node %d rotation %v, want %v", what, i, r, s)
		}
		if a.Touched[i] != b.Touched[i] {
			t.Fatalf("%s: node %d touched %v, want %v", what, i, a.Touched[i], b.Touched[i])
		}
	}
}

// cursorTimes is a long walk through a clip of length d the way players
// make one: forward at several rates with the loop wrapping, backwards,
// seeks, random times, times on the keys themselves, off both ends, and the
// values that are not times at all.
func cursorTimes(rng *rand.Rand, a *Animation) []float32 {
	d := a.Duration
	var ts []float32
	for _, dt := range []float32{1.0 / 60, 1.0 / 144, 1.0 / 30, 1.0 / 7, 0.9} {
		t := float32(0)
		for i := 0; i < 1500; i++ { // forward, wrapping
			if t += dt; t >= d {
				t -= d
			}
			ts = append(ts, t)
		}
		for i := 0; i < 1500; i++ { // backwards, wrapping
			if t -= dt; t < 0 {
				t += d
			}
			ts = append(ts, t)
		}
	}
	for i := 0; i < 3000; i++ { // seeks, then a few frames on from each
		t := rng.Float32() * d
		for k := 0; k < rng.Intn(4)+1; k++ {
			ts = append(ts, t+float32(k)/60)
		}
	}
	for i := range a.Channels { // the keys themselves and their neighbours
		for _, k := range a.Channels[i].Times {
			ts = append(ts, math32.Nextafter(k, -1), k, math32.Nextafter(k, 1e9))
		}
	}
	for i := 0; i < 500; i++ { // ping-pong around one place, and off the ends
		t := rng.Float32() * d
		ts = append(ts, t, t-0.05, t+0.05, -1, t, d+1, t, 0, d)
	}
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	return append(ts, nan, 0.3, inf, 0.3, -inf, 0.3, nan, nan, d/2)
}

func TestSampleCursorMatchesSearch(t *testing.T) {
	for seed := int64(1); seed <= 6; seed++ {
		rng := rand.New(rand.NewSource(seed))
		const nodes = 12
		a := cursorClip(rng, nodes, seed%2 == 0)
		rest := restPose(nodes)
		want, got := NewPose(make([]Node, nodes)), NewPose(make([]Node, nodes))
		var cur KeyCursor
		times := cursorTimes(rng, a)
		for i, at := range times {
			want.Reset(rest)
			a.SampleInto(at, want)
			got.Reset(rest)
			a.SampleCursor(at, got, &cur)
			samePose(t, "sample", got, want)
			if t.Failed() {
				t.Fatalf("seed %d, sample %d at t=%v", seed, i, at)
			}
		}
		t.Logf("seed %d: %d channels, %d times", seed, len(a.Channels), len(times))
	}
}

// The parsed fixture's LINEAR and STEP clips (a CUBICSPLINE sampler is
// reduced to its key values when parsed, so it is a LINEAR channel here).
func TestSampleCursorParsedClips(t *testing.T) {
	for _, interp := range []string{"LINEAR", "STEP"} {
		doc, err := Parse(animatedGLTF(t, interp), nil)
		if err != nil {
			t.Fatal(err)
		}
		a := &doc.Animations[0]
		rest := NewPose(doc.Nodes)
		want, got := NewPose(doc.Nodes), NewPose(doc.Nodes)
		var cur KeyCursor
		for _, at := range cursorTimes(rand.New(rand.NewSource(3)), a) {
			want.Reset(rest)
			a.SampleInto(at, want)
			got.Reset(rest)
			a.SampleCursor(at, got, &cur)
			samePose(t, interp, got, want)
		}
	}
}

// A crossfade: two clips, each with its cursor, mixed by BlendPose. And one
// cursor passed from clip to clip, which has to start over each time.
func TestSampleCursorBlendAndClipSwitch(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	const nodes = 10
	a, b := cursorClip(rng, nodes, false), cursorClip(rng, nodes, true)
	rest := restPose(nodes)
	mk := func() Pose { return NewPose(make([]Node, nodes)) }
	wa, wb, wo, ga, gb, gout := mk(), mk(), mk(), mk(), mk(), mk()
	var ca, cb, shared KeyCursor
	ta, tb := float32(0), float32(0)
	for i := 0; i < 4000; i++ {
		if ta += 1.0 / 60; ta >= a.Duration {
			ta -= a.Duration
		}
		if tb -= 1.0 / 45; tb < 0 { // the other clip runs backwards
			tb += b.Duration
		}
		w := float32(i%240) / 239
		wa.Reset(rest)
		a.SampleInto(ta, wa)
		wb.Reset(rest)
		b.SampleInto(tb, wb)
		BlendPose(wo, wa, wb, w)

		ga.Reset(rest)
		a.SampleCursor(ta, ga, &ca)
		gb.Reset(rest)
		b.SampleCursor(tb, gb, &cb)
		BlendPose(gout, ga, gb, w)
		samePose(t, "blend", gout, wo)

		ga.Reset(rest)
		a.SampleCursor(ta, ga, &shared)
		samePose(t, "shared cursor, first clip", ga, wa)
		gb.Reset(rest)
		b.SampleCursor(tb, gb, &shared)
		samePose(t, "shared cursor, second clip", gb, wb)
	}
}

// Played forward, the cursor is where the search would have landed without
// searching: the hint is right, or one behind, on every channel.
func TestSampleCursorFollowsPlayback(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	a := cursorClip(rng, 6, false)
	pose := restPose(6)
	var cur KeyCursor
	for at := float32(0); at < a.Duration; at += 1.0 / 60 {
		a.SampleCursor(at, pose, &cur)
		for i := range a.Channels {
			c := &a.Channels[i]
			if len(c.Times) < 2 || c.Node < 0 || c.Node >= pose.Len() || at <= c.Times[0] || at >= c.Times[len(c.Times)-1] {
				continue
			}
			if k, _ := c.segment(at); int(cur.k[i]) != k {
				t.Fatalf("channel %d at t=%v: cursor at key %d, search finds %d", i, at, cur.k[i], k)
			}
		}
	}
}

func TestSampleCursorNoAllocs(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	a := cursorClip(rng, 8, true)
	pose := restPose(8)
	var cur KeyCursor
	a.SampleCursor(0, pose, &cur)
	at := float32(0)
	if n := testing.AllocsPerRun(200, func() {
		if at += 1.0 / 60; at >= a.Duration {
			at -= a.Duration
		}
		a.SampleCursor(at, pose, &cur)
	}); n != 0 {
		t.Fatalf("SampleCursor allocates %v times a call", n)
	}
}
