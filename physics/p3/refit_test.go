package p3

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// forceRebuild throws the tree away and builds it from the bodies.
func forceRebuild(w *World) {
	w.dirty = true
	w.refresh()
}

// freshTree is the world with a newly built tree of its own over the same
// bodies; w keeps the tree it has.
func freshTree(w *World) *World {
	w.refresh()
	fresh := *w
	fresh.bvh = worldBVH{}
	fresh.moved, fresh.near = nil, nil
	forceRebuild(&fresh)
	return &fresh
}

// sameBits fails unless two worlds' bodies are the same to the last bit.
func sameBits(t *testing.T, what string, a, b *World) {
	t.Helper()
	if len(a.bodies) != len(b.bodies) {
		t.Fatalf("%s: %d bodies and %d", what, len(a.bodies), len(b.bodies))
	}
	for i := range a.bodies {
		p, q := &a.bodies[i], &b.bodies[i]
		if p.live != q.live || p.pos != q.pos || p.rot != q.rot || p.bmin != q.bmin || p.bmax != q.bmax {
			t.Fatalf("%s: body %d at %v %v, and at %v %v", what, i, p.pos, p.rot, q.pos, q.rot)
		}
		if p.dyn != nil && *p.dyn != *q.dyn {
			t.Fatalf("%s: body %d moves as %+v, and as %+v", what, i, *p.dyn, *q.dyn)
		}
	}
}

// A simulation does not depend on the state of the tree: a long run of a
// mixed scene ends with the same bits whether the tree is refitted, built
// afresh for every step, or refitted at other times by queries in between.
func TestStepDoesNotDependOnTheTree(t *testing.T) {
	refitted, rebuilt, queried := newMixedScene(), newMixedScene(), newMixedScene()
	rng := rand.New(rand.NewSource(5))
	for i := range 1600 {
		refitted.tick(i)
		rebuilt.w.dirty = true
		rebuilt.tick(i)
		for range i % 3 {
			queried.w.RayCast(core.V3(rng.Float32()*20, 9, 0), core.V3(0, -1, 0), 20, LayerAll)
		}
		queried.tick(i)
		sameBits(t, fmt.Sprintf("step %d, refitted and rebuilt", i), refitted.w, rebuilt.w)
		sameBits(t, fmt.Sprintf("step %d, with queries", i), refitted.w, queried.w)
	}
	if refitted.w.Swept == 0 || refitted.w.bvh.builds >= rebuilt.w.bvh.builds/2 {
		t.Fatalf("%d sweeps, %d builds against %d: the test proves nothing", refitted.w.Swept, refitted.w.bvh.builds, rebuilt.w.bvh.builds)
	}
}

// driftWorld is n bodies of every shape over a 100 m square, and move takes
// the share of them given by every a step further: by a random walk, to
// anywhere at all, or towards one corner where they mix.
func driftWorld(n int) (*World, []BodyID) {
	w := NewWorld()
	rng := rand.New(rand.NewSource(3))
	hull := NewConvexHull(boxCorners(core.V3(0.5, 0.3, 0.4)))
	shapes := []Shape{Sphere(0.5), Box(core.V3(0.5, 0.2, 0.8)), Capsule(0.3, 0.5), Hull(hull)}
	w.AddBody(Box(core.V3(60, 0.5, 60)), core.V3(0, -0.5, 0), core.QuatIdentity(), 1)
	var ids []BodyID
	for i := range n {
		at := core.V3((rng.Float32()-0.5)*100, rng.Float32()*4, (rng.Float32()-0.5)*100)
		ids = append(ids, w.AddBody(shapes[i%4], at, core.QuatAxisAngle(core.V3(0, 1, 0), rng.Float32()*3), 1))
	}
	return w, ids
}

type drift func(rng *rand.Rand, p core.Vec3) core.Vec3

var drifts = []struct {
	name  string
	every int // one body in this many moves
	move  drift
}{
	{"walk 5%", 20, func(rng *rand.Rand, p core.Vec3) core.Vec3 {
		return p.Add(core.V3(rng.Float32()-0.5, 0, rng.Float32()-0.5))
	}},
	{"walk all", 1, func(rng *rand.Rand, p core.Vec3) core.Vec3 {
		return p.Add(core.V3(rng.Float32()-0.5, 0, rng.Float32()-0.5))
	}},
	{"jump 5%", 20, func(rng *rand.Rand, p core.Vec3) core.Vec3 {
		return core.V3((rng.Float32()-0.5)*100, p.Y, (rng.Float32()-0.5)*100)
	}},
	{"gather", 1, func(rng *rand.Rand, p core.Vec3) core.Vec3 {
		return core.V3(p.X*0.99, p.Y, p.Z*0.99).Add(core.V3(rng.Float32()-0.5, 0, rng.Float32()-0.5))
	}},
}

// pairVisits counts the tree nodes looked at to find every body's
// neighbours, and returns the pairs found.
func pairVisits(w *World) (visits int, pairs [][2]int32) {
	w.refresh()
	for i := range w.bodies {
		a := &w.bodies[i]
		w.walkBVH(func(bmin, bmax core.Vec3) bool {
			visits++
			return bmin.X <= a.bmax.X && bmax.X >= a.bmin.X && bmin.Y <= a.bmax.Y && bmax.Y >= a.bmin.Y &&
				bmin.Z <= a.bmax.Z && bmax.Z >= a.bmin.Z
		}, func(int32) {})
		for _, j := range w.overlapping(int32(i), 0) {
			pairs = append(pairs, [2]int32{int32(i), j})
		}
	}
	return visits, pairs
}

// A tree that has been refitted for a long run still finds exactly the
// pairs brute force finds, and not at much more cost than a fresh one.
func TestRefittedTreeStaysGood(t *testing.T) {
	const n, steps = 600, 1500
	for _, d := range drifts {
		w, ids := driftWorld(n)
		rng := rand.New(rand.NewSource(8))
		worst := 0.0
		for s := range steps {
			for k := s % d.every; k < n; k += d.every {
				p, r, _ := w.Pose(ids[k])
				w.SetPose(ids[k], d.move(rng, p), r)
			}
			w.refresh()
			if s%100 != 99 {
				continue
			}
			visits, pairs := pairVisits(w)
			var brute [][2]int32
			for i := range w.bodies {
				for j := range w.bodies {
					a, b := &w.bodies[i], &w.bodies[j]
					if i != j && a.bmin.X <= b.bmax.X && a.bmax.X >= b.bmin.X && a.bmin.Y <= b.bmax.Y &&
						a.bmax.Y >= b.bmin.Y && a.bmin.Z <= b.bmax.Z && a.bmax.Z >= b.bmin.Z {
						brute = append(brute, [2]int32{int32(i), int32(j)})
					}
				}
			}
			if !slices.Equal(pairs, brute) {
				t.Fatalf("%s, step %d: %d pairs, brute force finds %d", d.name, s, len(pairs), len(brute))
			}
			ideal, _ := pairVisits(freshTree(w))
			worst = max(worst, float64(visits)/float64(ideal))
		}
		t.Logf("%-8s %4d builds in %d steps, at worst %.2f times a fresh tree's visits", d.name, w.bvh.builds, steps, worst)
		if worst > 2 {
			t.Errorf("%s: a refitted tree cost %.2f times a fresh one", d.name, worst)
		}
		if w.bvh.builds > steps/10 && d.name != "jump 5%" { // a jump spoils the tree at once
			t.Errorf("%s: %d builds in %d steps", d.name, w.bvh.builds, steps)
		}
	}
}

// Every query answers the same from a refitted tree as from a fresh one.
func TestRefittedQueriesMatchRebuilt(t *testing.T) {
	const n = 300
	for _, d := range drifts {
		w, ids := driftWorld(n)
		// Twins in one place: equally near, so the tie rule decides.
		for k := 0; k+4 < n; k += 8 {
			w.bodies[ids[k+4].index].shape = w.bodies[ids[k].index].shape
		}
		rng := rand.New(rand.NewSource(9))
		rv := func(s float32) float32 { return (rng.Float32() - 0.5) * s }
		for s := range 200 {
			for k := s % d.every; k < n; k += d.every {
				p, r, _ := w.Pose(ids[k])
				w.SetPose(ids[k], d.move(rng, p), r)
			}
			for k := 0; k+4 < n; k += 8 {
				p, r, _ := w.Pose(ids[k])
				w.SetPose(ids[k+4], p, r)
			}
			o := core.V3(rv(100), rng.Float32()*6, rv(100))
			dir := core.V3(rv(2), rv(1), rv(2)).Normalize()
			ask := func(w *World) string {
				var out string
				say := func(h Hit, ok bool) { out += fmt.Sprintln(h, ok) }
				say(w.RayCast(o, dir, 80, LayerAll))
				say(w.ClosestPoint(o, 30, LayerAll))
				say(w.CastSphere(o, 0.3, dir, 40, LayerAll))
				say(w.CastCapsule(o, o.Add(core.V3(0, 1, 0)), 0.3, dir, 40, LayerAll))
				var near []string
				add := func(id BodyID, p core.Vec3) { near = append(near, fmt.Sprintln(id, p)) }
				w.OverlapSphere(o, 6, LayerAll, add)
				w.OverlapCapsule(o, o.Add(core.V3(0, 1, 0)), 6, LayerAll, add)
				slices.Sort(near)
				return out + fmt.Sprint(near)
			}
			got := ask(w)
			if want := ask(freshTree(w)); got != want {
				t.Fatalf("%s, step %d: refitted tree\n%s\nrebuilt tree\n%s", d.name, s, got, want)
			}
		}
	}
}

// A body that moves on its own costs the boxes above it, not the tree: the
// sweeps of many fast bodies in one step used to rebuild it once each.
func TestMovingDoesNotRebuild(t *testing.T) {
	w := NewWorld()
	w.SetGravity(core.Vec3{})
	var ids []BodyID
	for i := range 200 {
		ids = append(ids, w.AddDynamicBody(Sphere(0.1), core.V3(float32(i%20)*3, float32(i/20)*3, 0), core.QuatIdentity(), 1, DefaultMaterial, 1))
	}
	v := float32(100)
	for range 30 {
		for _, id := range ids {
			w.SetVelocity(id, core.V3(0, 0, v))
		}
		v = -v
		w.Step(dt)
	}
	if w.bvh.builds > 5 {
		t.Fatalf("%d builds in 30 steps of 200 fast bodies", w.bvh.builds)
	}
}

// BenchmarkRefit5k moves one body in twenty of 5000 and brings the tree up
// to date; BenchmarkRefitAll5k moves every one.
func benchRefit(b *testing.B, every int) {
	w, ids := driftWorld(5000)
	rng := rand.New(rand.NewSource(4))
	b.ReportAllocs()
	for b.Loop() {
		for k := 0; k < len(ids); k += every {
			p, r, _ := w.Pose(ids[k])
			w.SetPose(ids[k], drifts[0].move(rng, p), r)
		}
		w.refresh()
	}
}

func BenchmarkRefit5k(b *testing.B)    { benchRefit(b, 20) }
func BenchmarkRefitAll5k(b *testing.B) { benchRefit(b, 1) }
