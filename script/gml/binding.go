package gml

import "fmt"

// Qt.binding (roadmap UI-18): `prop = Qt.binding(function() { ... })` in a
// handler installs a new binding on a declared property in place of the
// one an imperative assignment broke (or the declared one). The function
// is the binding from then on: it re-evaluates when what it read changes,
// like a declared default, until the next plain assignment breaks it.

// bindingValue is what Qt.binding returns: a function to bind.
type bindingValue struct{ fn any }

func init() {
	qtBindingFunc = func(a []any) (any, error) {
		if len(a) != 1 {
			return nil, fmt.Errorf("Qt.binding takes one function")
		}
		switch a[0].(type) {
		case *userFunc, jsFunc:
			return bindingValue{fn: a[0]}, nil
		}
		return nil, fmt.Errorf("Qt.binding wants a function, got %T", a[0])
	}
}

// qtBindingFunc is installed into the Qt namespace (enums.go).
var qtBindingFunc jsFunc

func (b bindingValue) eval() (any, error) {
	switch f := b.fn.(type) {
	case *userFunc:
		return callUserFunc(f, nil)
	case jsFunc:
		return f(nil)
	}
	return nil, fmt.Errorf("not a function")
}

// installBinding makes b the binding of the declared property key: it is
// live again (not assigned) and evaluates now.
func (doc *docState) installBinding(key string, raw Ref, b bindingValue) error {
	if doc.rebound == nil {
		doc.rebound = map[string]bindingValue{}
	}
	doc.rebound[key] = b
	delete(doc.assigned, key)
	delete(doc.propReads, key)
	v, err := b.eval()
	if err != nil {
		return err
	}
	if !sameValue(raw.get(), v) {
		return raw.set(v)
	}
	return nil
}

// bindingEval evaluates a declared property's live binding: the one
// Qt.binding installed, else its declared default.
func (doc *docState) bindingEval(key string, d propDecl, env *Env) (any, error) {
	if b, ok := doc.rebound[key]; ok {
		return b.eval()
	}
	return d.def.eval(env)
}
