package effects

import (
	"math"
	"testing"
)

func TestEval(t *testing.T) {
	keys := []*Keyframe{{Frame: 10, Value: 0}, {Frame: 20, Value: 10, Easing: "hold"}, {Frame: 30, Value: 20, Easing: "ease-in-out"}, {Frame: 40, Value: 0}}
	for frame, want := range map[float64]float64{-5: 0, 10: 0, 15: 5, 20: 10, 29: 10, 30: 20, 35: 10, 40: 0, 99: 0} {
		if got := Eval(keys, frame); math.Abs(got-want) > 1e-6 {
			t.Errorf("frame %v: %v, want %v", frame, got, want)
		}
	}
	// Flattened pieces follow the curve.
	p := Flatten(keys)
	for f := 0.0; f < 45; f += 0.25 {
		i := len(p) - 1
		for p[i].Frame > f {
			i--
		}
		got := p[i].Value
		if p[i].Slope != 0 {
			got += p[i].Slope * (f - p[i].Frame)
		}
		if d := math.Abs(got - Eval(keys, f)); d > 0.03 {
			t.Errorf("frame %v: flattened off by %v", f, d)
		}
	}
}

func TestEasingSyntax(t *testing.T) {
	s, _ := Lookup("transform")
	for e, ok := range map[string]bool{"": true, "ease-in": true, "cubic-bezier(0.3, -0.5, 0.7,1.5)": true, "cubic-bezier(2,0,1,1)": false, "cubic-bezier(1,1)": false, "cubic-bezier(NaN,0,1,1)": false, "bouncy": false} {
		err := s.CheckKeyframes(map[string][]*Keyframe{"x": {{Value: 1, Easing: e}}})
		if (err == nil) != ok {
			t.Errorf("%q: %v", e, err)
		}
	}
	if s.CheckKeyframes(map[string][]*Keyframe{"fit": {{}}}) == nil {
		t.Error("animated an enum")
	}
}
