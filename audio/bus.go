package audio

import (
	"math"
	"sync/atomic"
	"time"
)

// Bus is a group of voices mixed together before the master, as Godot's
// audio buses and Unreal's submixes are: its own volume and mute, and
// ducking under another bus (the ambience dips while the weapons play).
// Voices reach one with Sound.PlayOn, Sound.LoopOn or Voice.SetBus; the
// rest play straight into the master.
//
// Its settings are atomics the mixer reads once a block, and its gain is
// ramped across the block, so changing them never clicks and never waits
// on the mix.
type Bus struct {
	dev  *Device
	name string
	vol  atomicF32
	mute atomic.Bool
	duck atomic.Pointer[duckSpec]

	// Mixer-owned.
	buf      []float32 // this block's mix
	level    float32   // its peak, held and let go (the ducking's trigger)
	gain     float32   // the gain of the last block, for the ramp
	duckGain float32   // 1, or less while ducked
	mixed    bool
}

// duckSpec is a bus's ducking: under which bus, how deep, and how fast it
// goes down and comes back (per-block smoothing factors).
type duckSpec struct {
	by              *Bus
	depth           float32
	attack, release float32
}

// duckThreshold is the trigger bus's level past which it ducks the other
// (-40 dBFS): anything audible.
const duckThreshold = 0.01

// levelRelease is how fast a bus's held peak falls: by about two thirds
// in 50 ms, so ducking does not flutter between a burst's shots.
var levelRelease = float32(math.Exp(-float64(blockTime) / float64(50*time.Millisecond)))

// NewBus makes a bus on the device, at full volume, playing into the
// master.
func (d *Device) NewBus(name string) *Bus {
	b := &Bus{dev: d, name: name, gain: 1, duckGain: 1, buf: make([]float32, blockFrames*2)}
	b.vol.Store(1)
	d.busMu.Lock()
	var list []*Bus
	if p := d.buses.Load(); p != nil {
		list = append(list, *p...)
	}
	list = append(list, b)
	d.buses.Store(&list)
	d.busMu.Unlock()
	return b
}

// Name is the name the bus was made with.
func (b *Bus) Name() string { return b.name }

// SetVolume scales everything on the bus (0..1).
func (b *Bus) SetVolume(v float32) { b.vol.Store(clamp01(v)) }

// Volume is the bus's volume.
func (b *Bus) Volume() float32 { return b.vol.Load() }

// SetMute silences the bus, its volume kept.
func (b *Bus) SetMute(on bool) { b.mute.Store(on) }

// DuckUnder makes the bus dip by depth (0..1: 0.5 is half volume) while
// by is playing anything audible, going down over attack and coming back
// over release once by falls quiet. A nil by, or a depth of 0, ends it;
// so does a bus of another device, whose mix this one cannot hear.
func (b *Bus) DuckUnder(by *Bus, depth float32, attack, release time.Duration) {
	if by == nil || depth <= 0 || by == b || by.dev != b.dev {
		b.duck.Store(nil)
		return
	}
	b.duck.Store(&duckSpec{by: by, depth: clamp01(depth), attack: smoothing(attack), release: smoothing(release)})
}

// smoothing is the per-block factor that moves a value about two thirds
// of the way to its target in d (1: at once).
func smoothing(d time.Duration) float32 {
	if d <= 0 {
		return 1
	}
	return float32(1 - math.Exp(-float64(blockTime)/float64(d)))
}

// mixBuses measures every bus, works out the ducking, and adds each bus,
// at its ramped gain, into the master.
func mixBuses(buses []*Bus, master []float32) {
	for _, b := range buses {
		peak := float32(0)
		for _, s := range b.buf {
			peak = max(peak, abs32(s))
		}
		b.level = max(peak, b.level*levelRelease)
	}
	for _, b := range buses {
		target := float32(1)
		if s := b.duck.Load(); s != nil {
			k := s.release
			if s.by.level > duckThreshold {
				target, k = 1-s.depth, s.attack
			}
			b.duckGain += (target - b.duckGain) * k
		} else {
			b.duckGain = 1
		}
		g1 := b.vol.Load() * b.duckGain
		if b.mute.Load() {
			g1 = 0
		}
		g0 := b.gain
		if !b.mixed {
			g0 = g1
		}
		b.gain, b.mixed = g1, true
		if g0 == 0 && g1 == 0 {
			continue
		}
		n := len(master) / 2
		for i := 0; i < n; i++ {
			g := g0 + (g1-g0)*float32(i+1)/float32(n)
			master[i*2] += b.buf[i*2] * g
			master[i*2+1] += b.buf[i*2+1] * g
		}
	}
}
