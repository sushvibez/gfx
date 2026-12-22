package render

import "fmt"

// AnimStates is a small animation state machine on an AnimationPlayer
// (roadmap G3-04): named states, each a clip; transitions between them,
// each with a crossfade and a condition on the machine's parameters.
//
//	m, _ := render.NewAnimStates(player, "idle",
//		[]render.AnimState{{Name: "idle", Clip: "Idle", Loop: true}, {Name: "walk", Clip: "Walk", Loop: true}},
//		[]render.AnimTransition{
//			{From: "idle", To: "walk", Fade: 0.25, When: func(p render.AnimParams) bool { return p["speed"] > 0.2 }},
//			{From: "walk", To: "idle", Fade: 0.3, When: func(p render.AnimParams) bool { return p["speed"] < 0.1 }},
//		})
//	// each fixed tick:
//	m.Set("speed", v)
//	m.Step(dt)
//
// The rules:
//
//   - Step first takes the first transition, in declared order, whose
//     From is the current state (or "", any state) and whose condition
//     holds, playing its state's clip with its fade; then it advances the
//     player by dt. One transition a step.
//   - A transition taken while a crossfade is running interrupts it: the
//     player fades from the blended pose as it stood (no jump), and
//     AnimationPlayer.Weights shares the outgoing weight among the clips
//     that pose was made of.
//   - Clip events are the player's (SetClipEvents, OnEvent), fired in the
//     order the clips passed them; the machine adds none.
//   - Everything depends only on the parameters given and the dt steps,
//     so a replay of the same inputs reproduces the states, weights and
//     events exactly.
//
// A machine can also be the source of an animation layer
// (AnimLayer.NewStates, animlayers.go); the base player's Advance steps
// that one.
type AnimStates struct {
	Player      *AnimationPlayer
	states      map[string]AnimState
	transitions []AnimTransition
	params      AnimParams
	current     string
	// OnState, if set, hears each transition taken (from, to).
	OnState func(from, to string)
}

// AnimState is a state: the clip it plays.
type AnimState struct {
	Name, Clip string
	Loop       bool
	Speed      float32 // 0: 1
}

// AnimTransition moves From → To when When holds.
type AnimTransition struct {
	From, To string
	Fade     float32
	When     func(AnimParams) bool
}

// AnimParams are the machine's named inputs.
type AnimParams map[string]float32

// NewAnimStates builds a machine and starts its first state (no fade).
func NewAnimStates(p *AnimationPlayer, start string, states []AnimState, transitions []AnimTransition) (*AnimStates, error) {
	m := &AnimStates{Player: p, states: map[string]AnimState{}, params: AnimParams{}}
	clips := map[string]bool{}
	for _, c := range p.Clips() {
		clips[c] = true
	}
	for _, s := range states {
		if !clips[s.Clip] {
			return nil, fmt.Errorf("render: anim state %q plays clip %q, which the player does not have", s.Name, s.Clip)
		}
		if _, dup := m.states[s.Name]; dup {
			return nil, fmt.Errorf("render: anim state %q declared twice", s.Name)
		}
		m.states[s.Name] = s
	}
	for _, t := range transitions {
		if _, ok := m.states[t.To]; !ok {
			return nil, fmt.Errorf("render: transition to unknown state %q", t.To)
		}
		if _, ok := m.states[t.From]; !ok && t.From != "" {
			return nil, fmt.Errorf("render: transition from unknown state %q", t.From)
		}
		if t.When == nil {
			return nil, fmt.Errorf("render: transition %s → %s has no condition", t.From, t.To)
		}
	}
	m.transitions = append(m.transitions, transitions...)
	if _, ok := m.states[start]; !ok {
		return nil, fmt.Errorf("render: start state %q is not declared", start)
	}
	m.enter(start, 0)
	return m, nil
}

// State is the current state's name.
func (m *AnimStates) State() string { return m.current }

// Set sets a parameter.
func (m *AnimStates) Set(name string, v float32) { m.params[name] = v }

// Param reads a parameter (0 if unset).
func (m *AnimStates) Param(name string) float32 { return m.params[name] }

// Step takes at most one transition, then advances the player by dt.
func (m *AnimStates) Step(dt float32) {
	for _, t := range m.transitions {
		if (t.From == "" || t.From == m.current) && t.To != m.current && t.When(m.params) {
			from := m.current
			m.enter(t.To, t.Fade)
			if m.OnState != nil {
				m.OnState(from, t.To)
			}
			break
		}
	}
	m.Player.Advance(dt)
}

func (m *AnimStates) enter(name string, fade float32) {
	s := m.states[name]
	m.current = name
	m.Player.Play(s.Clip, PlayOpts{Loop: s.Loop, Fade: fade, Speed: s.Speed})
}
