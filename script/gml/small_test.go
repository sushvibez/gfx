package gml

import (
	"runtime"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// TestValidatorPatternAllocs: a keystroke a pattern refuses compiles
// nothing, nor does making the validator again with the page.
func TestValidatorPatternAllocs(t *testing.T) {
	n, err := Parse("Item { TextField { validator: RegularExpressionValidator { regularExpression: /[0-9]{3}-[0-9]{4}/ } } }")
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnv()
	accept := validatorOf(n.children[0], env)
	if accept("12x") || !accept("123-4567") {
		t.Fatal("the pattern does not work")
	}
	if n := testing.AllocsPerRun(50, func() { accept("12x") }); n > 3 {
		t.Errorf("a refused keystroke allocates %v times", n)
	}
	if n := testing.AllocsPerRun(50, func() { validatorOf(n.children[0], env) }); n > 12 {
		t.Errorf("making the validator again allocates %v times", n)
	}
}

// TestScrollTokensGo: the token of a scroll state goes with the state, and a
// state that is kept keeps its token.
func TestScrollTokensGo(t *testing.T) {
	kept := &ui.ScrollState{}
	tok := scrollTok(kept)
	was := len(scrollToks)
	for i := 0; i < 100; i++ {
		scrollTok(&ui.ScrollState{})
	}
	runtime.GC()
	runtime.GC()
	stampScrollTokens()
	if n := len(scrollToks); n > was {
		t.Errorf("%d tokens, want at most the %d there were", n, was)
	}
	if scrollTok(kept) != tok {
		t.Error("a state on show lost its token")
	}
	rev := tok.Get()
	kept.Y = 12
	stampScrollTokens()
	if tok.Get() == rev {
		t.Error("a scroll does not reach the token")
	}
}
