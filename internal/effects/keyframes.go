package effects

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// Keyframe fixes a parameter's value at a frame counted from the clip's start.
// Frames outside the clip are allowed: trimming keeps animation attached to the
// content. Easing shapes the way to the next keyframe.
type Keyframe struct {
	Frame  int64   `json:"frame"`
	Value  float64 `json:"value"`
	Easing string  `json:"easing,omitempty"`
}

// Easings lists the named easings; cubic-bezier(x1,y1,x2,y2) is also accepted.
const Easings = "linear, hold, ease-in, ease-out, ease-in-out or cubic-bezier(x1,y1,x2,y2)"

var named = map[string][4]float64{
	"ease-in": {0.42, 0, 1, 1}, "ease-out": {0, 0, 0.58, 1}, "ease-in-out": {0.42, 0, 0.58, 1},
}

var bezierRE = regexp.MustCompile(`^cubic-bezier\(([^()]*)\)$`)

func bezier(easing string) (b [4]float64, ok bool) {
	if b, ok = named[easing]; ok {
		return b, true
	}
	m := bezierRE.FindStringSubmatch(easing)
	if m == nil {
		return b, false
	}
	parts := strings.Split(m[1], ",")
	if len(parts) != 4 {
		return b, false
	}
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.Abs(v) > 10 || math.IsNaN(v) || i%2 == 0 && (v < 0 || v > 1) {
			return b, false
		}
		b[i] = v
	}
	return b, true
}

// ease maps progress through a segment, both 0..1 (the result may overshoot).
func ease(easing string, x float64) float64 {
	switch easing {
	case "", "linear":
		return x
	case "hold":
		return 0
	}
	b, _ := bezier(easing)
	curve := func(p1, p2, t float64) float64 {
		u := 1 - t
		return 3*u*u*t*p1 + 3*u*t*t*p2 + t*t*t
	}
	// x(t) is monotonic because x1 and x2 are within 0..1.
	lo, hi := 0.0, 1.0
	for range 40 {
		if mid := (lo + hi) / 2; curve(b[0], b[2], mid) < x {
			lo = mid
		} else {
			hi = mid
		}
	}
	return curve(b[1], b[3], (lo+hi)/2)
}

// Eval returns the value at a clip-local frame. It holds the first value before
// the first keyframe and the last value after the last.
func Eval(keys []*Keyframe, frame float64) float64 {
	if frame <= float64(keys[0].Frame) {
		return keys[0].Value
	}
	for i, k := range keys[1:] {
		if a := keys[i]; frame < float64(k.Frame) {
			x := (frame - float64(a.Frame)) / float64(k.Frame-a.Frame)
			return a.Value + (k.Value-a.Value)*ease(a.Easing, x)
		}
	}
	return keys[len(keys)-1].Value
}

// Piece is a linear stretch of a flattened curve, ending where the next starts.
type Piece struct{ Frame, Value, Slope float64 }

// Flatten approximates a curve by linear pieces, exactly except for easings.
func Flatten(keys []*Keyframe) []Piece {
	out := []Piece{{Frame: math.Inf(-1), Value: keys[0].Value}}
	for i, k := range keys[1:] {
		a := keys[i]
		n := 1
		if a.Easing != "" && a.Easing != "linear" && a.Easing != "hold" {
			n = 32
		}
		span := float64(k.Frame - a.Frame)
		for j := range n {
			f0, f1 := float64(a.Frame)+span*float64(j)/float64(n), float64(a.Frame)+span*float64(j+1)/float64(n)
			v0, v1 := a.Value+(k.Value-a.Value)*ease(a.Easing, float64(j)/float64(n)), a.Value+(k.Value-a.Value)*ease(a.Easing, float64(j+1)/float64(n))
			out = append(out, Piece{f0, v0, (v1 - v0) / (f1 - f0)})
		}
	}
	last := keys[len(keys)-1]
	return append(out, Piece{Frame: float64(last.Frame), Value: last.Value})
}

// CheckKeyframes validates the animation of an effect.
func (s Spec) CheckKeyframes(tracks map[string][]*Keyframe) error {
	for name, keys := range tracks {
		p, ok := s.param(name)
		if !ok || !p.Animatable {
			var names []string
			for _, x := range s.Params {
				if x.Animatable {
					names = append(names, x.Name)
				}
			}
			e := errs.New(errs.Validation, "effect %s has no animatable parameter %q", s.Type, name)
			if len(names) > 0 {
				e.WithHint("animatable: %s", strings.Join(names, ", "))
			}
			return e
		}
		if len(keys) == 0 {
			return errs.New(errs.Validation, "effect %s, parameter %s: empty keyframe list", s.Type, name)
		}
		for i, k := range keys {
			if err := p.check(k.Value); err != nil {
				return errs.New(errs.Validation, "effect %s, parameter %s at frame %d: %s", s.Type, name, k.Frame, err)
			}
			if _, ok := bezier(k.Easing); !ok && k.Easing != "" && k.Easing != "linear" && k.Easing != "hold" {
				return errs.New(errs.Validation, "unknown easing %q", k.Easing).WithHint("use %s; x1 and x2 within 0..1", Easings)
			}
			if i > 0 && k.Frame <= keys[i-1].Frame {
				return errs.New(errs.Validation, "effect %s, parameter %s: keyframes are out of order or repeated at frame %d", s.Type, name, k.Frame)
			}
		}
	}
	return nil
}

func (s Spec) param(name string) (Param, bool) {
	for _, p := range s.Params {
		if p.Name == name {
			return p, true
		}
	}
	return Param{}, false
}

// Animate returns the values with keyframes applied; see At.
func (v Values) Animate(tracks map[string][]*Keyframe) Values {
	v.keys = tracks
	return v
}

// At returns the values at a clip-local frame.
func (v Values) At(frame float64) Values { v.frame = frame; return v }

// Animated reports whether any of the parameters has keyframes.
func (v Values) Animated(names ...string) bool {
	for _, n := range names {
		if len(v.keys[n]) > 0 {
			return true
		}
	}
	return false
}

// Keys returns the keyframes of a parameter.
func (v Values) Keys(name string) []*Keyframe { return v.keys[name] }

// AnimatableOwner finds the effect type of a kind that owns a parameter name, if
// exactly one unique effect does; it lets callers say just "opacity".
func AnimatableOwner(kind, param string) (Spec, bool) {
	var found Spec
	n := 0
	for _, s := range catalogue {
		if s.Type == "duck" {
			continue // written by an operation, not by hand
		}
		if p, ok := s.param(param); ok && p.Animatable && s.Kind == kind {
			found = s
			n++
		}
	}
	return found, n == 1
}
