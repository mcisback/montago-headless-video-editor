package engine

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

type AnimationAddArgs struct {
	Clip     string   `json:"clip" jsonschema:"clip id of a video, picture or title"`
	Preset   string   `json:"preset" jsonschema:"to enter or leave: fade, slide, zoom, pop, bounce or spin; to draw attention: shake or pulse"`
	When     string   `json:"when,omitempty" jsonschema:"in (default), out or both, for presets that enter or leave"`
	At       string   `json:"at,omitempty" jsonschema:"for shake and pulse: time from the clip's start; default 0"`
	Duration string   `json:"duration,omitempty" jsonschema:"length of each movement; default 500ms, for bounce 1s"`
	Side     string   `json:"side,omitempty" jsonschema:"left, right, top or bottom: where slide (default left) and bounce (default top) come from and leave to"`
	Distance *float64 `json:"distance,omitempty" jsonschema:"pixels to move; default the picture's width or height for slide and bounce, 2% of the width for shake"`
	Replace  bool     `json:"replace,omitempty" jsonschema:"first remove all keyframes of the parameters that the preset animates"`
}

// step is a point of a movement: a fraction of its length, a value as seen from the
// value at rest, and the easing toward the next step.
type step struct {
	at     float64
	value  float64
	easing string
}

// motion moves one parameter. Values are added to the value at rest, or multiply it.
type motion struct {
	param string
	times bool
	steps []step
}

const (
	easeIn  = "ease-in"
	easeOut = "ease-out"
	easeIO  = "ease-in-out"
)

var animations = map[string]struct {
	emphasis bool
	side     string // the default, for presets that have one
	duration string
	motions  func(axis string, far float64) []motion
}{
	"fade": {duration: "500ms", motions: func(string, float64) []motion { return []motion{appear(1)} }},
	"slide": {duration: "500ms", side: "left", motions: func(axis string, far float64) []motion {
		return []motion{{axis, false, []step{{0, far, easeOut}, {1, 0, ""}}}}
	}},
	"zoom": {duration: "500ms", motions: func(string, float64) []motion {
		return []motion{{"scale", true, []step{{0, 0.6, easeOut}, {1, 1, ""}}}, appear(0.6)}
	}},
	"pop": {duration: "500ms", motions: func(string, float64) []motion {
		return []motion{{"scale", true, []step{{0, 0.05, easeOut}, {0.55, 1.15, easeIO}, {0.8, 0.95, easeIO}, {1, 1, ""}}}, appear(0.2)}
	}},
	"bounce": {duration: "1s", side: "top", motions: func(axis string, far float64) []motion {
		return []motion{{axis, false, []step{{0, far, easeIn}, {0.4, 0, easeOut}, {0.58, far * 0.12, easeIn}, {0.76, 0, easeOut}, {0.88, far * 0.03, easeIn}, {1, 0, ""}}}}
	}},
	"spin": {duration: "500ms", motions: func(string, float64) []motion {
		return []motion{{"rotation", false, []step{{0, -180, easeOut}, {1, 0, ""}}}, {"scale", true, []step{{0, 0.05, easeOut}, {1, 1, ""}}}}
	}},
	"shake": {emphasis: true, duration: "500ms", motions: func(_ string, far float64) []motion {
		s := []step{{0, 0, easeIO}}
		for i, v := range []float64{-1, 1, -0.7, 0.7, -0.35} {
			s = append(s, step{(float64(i) + 0.7) / 5.6, v * far, easeIO})
		}
		return []motion{{"x", false, append(s, step{1, 0, ""})}}
	}},
	"pulse": {emphasis: true, duration: "500ms", motions: func(string, float64) []motion {
		return []motion{{"scale", true, []step{{0, 1, easeIO}, {0.4, 1.12, easeIO}, {1, 1, ""}}}}
	}},
}

func appear(by float64) motion {
	return motion{"opacity", true, []step{{0, 0, ""}, {by, 1, ""}}}
}

// backwards turns an entrance into an exit.
func backwards(steps []step) []step {
	turned := map[string]string{easeIn: easeOut, easeOut: easeIn}
	var out []step
	for i := len(steps) - 1; i >= 0; i-- {
		s := step{at: 1 - steps[i].at, value: steps[i].value}
		if i > 0 {
			s.easing = steps[i-1].easing
			if t, ok := turned[s.easing]; ok {
				s.easing = t
			}
		}
		out = append(out, s)
	}
	return out
}

// animate writes a motion on a clip from a frame on, for n frames.
func (e *edit) animate(c *project.Clip, m motion, from, n int64, exit bool) error {
	_, fx, err := e.animated(c.ID, m.param, "", true)
	if err != nil {
		return err
	}
	steps := m.steps
	if exit {
		steps = backwards(steps)
	}
	frame := func(s step) int64 { return from + int64(math.Round(s.at*float64(n))) }
	first, last := frame(steps[0]), frame(steps[len(steps)-1])
	spec, _ := effects.Lookup(fx.Type)
	at := func(f int64) float64 {
		return spec.Values(fx.Params).Animate(fx.Keyframes).At(float64(f)).Num(m.param)
	}
	rest := at(last)
	if exit {
		rest = at(first)
	}
	old := fx.Keyframes[m.param]
	if at(first) != at(last) || slices.ContainsFunc(old, func(k *effects.Keyframe) bool { return k.Frame > first && k.Frame < last }) {
		return errs.New(errs.Conflict, "clip %s already animates %s between frames %d and %d", c.ID, m.param, first, last).
			WithHint("choose another time, remove the keyframes with keyframe_remove, or set replace")
	}
	var keys []*effects.Keyframe
	for i, s := range steps {
		k := &effects.Keyframe{Frame: frame(s), Value: rest + s.value, Easing: s.easing}
		if m.times {
			k.Value = rest * s.value
		}
		if i > 0 && k.Frame <= keys[i-1].Frame {
			return errs.New(errs.Validation, "%d frames are too few for this animation", n).WithHint("use a longer duration")
		}
		keys = append(keys, k)
	}
	for _, k := range old {
		if k.Frame < first || k.Frame > last {
			keys = append(keys, k)
		} else if k.Frame == last {
			keys[len(steps)-1].Easing = k.Easing
		}
	}
	slices.SortFunc(keys, func(x, y *effects.Keyframe) int { return int(x.Frame - y.Frame) })
	if fx.Keyframes == nil {
		fx.Keyframes = map[string][]*effects.Keyframe{}
	}
	fx.Keyframes[m.param] = keys
	return spec.CheckKeyframes(fx.Keyframes)
}

func init() {
	define("animation_add", "Animate how a clip enters, leaves or draws attention, by a preset. It writes ordinary keyframes around the clip's present position, scale, rotation and opacity.", func(e *edit, a AnimationAddArgs) (EffectResult, error) {
		t, c, err := e.unlockedClip(a.Clip)
		if err != nil {
			return EffectResult{}, err
		}
		if t.Type != project.Video {
			return EffectResult{}, errs.New(errs.Validation, "clip %s has no picture to animate", c.ID).WithHint("use audio-fade for sound")
		}
		p, ok := animations[a.Preset]
		if !ok {
			var names []string
			for n := range animations {
				names = append(names, n)
			}
			slices.Sort(names)
			return EffectResult{}, errs.New(errs.Usage, "unknown animation %q", a.Preset).WithHint("use %s", strings.Join(names, ", "))
		}
		in, out := a.When == "" || a.When == "in" || a.When == "both", a.When == "out" || a.When == "both"
		switch {
		case !in && !out:
			return EffectResult{}, errs.New(errs.Usage, "when must be in, out or both")
		case p.emphasis && a.When != "":
			return EffectResult{}, errs.New(errs.Usage, "%s neither enters nor leaves", a.Preset).WithHint("set its time with at")
		case !p.emphasis && a.At != "":
			return EffectResult{}, errs.New(errs.Usage, "%s happens at the clip's start or end", a.Preset).WithHint("choose with when; at is for shake and pulse")
		case p.side == "" && a.Side != "":
			return EffectResult{}, errs.New(errs.Usage, "%s has no side", a.Preset)
		case p.side == "" && a.Preset != "shake" && a.Distance != nil:
			return EffectResult{}, errs.New(errs.Usage, "%s has no distance", a.Preset)
		case a.Distance != nil && *a.Distance <= 0:
			return EffectResult{}, errs.New(errs.Usage, "the distance must be positive")
		}
		if a.Duration == "" {
			a.Duration = p.duration
		}
		n, err := e.frames(a.Duration)
		if err != nil {
			return EffectResult{}, err
		}
		var at int64
		if a.At != "" {
			if at, err = e.frames(a.At); err != nil {
				return EffectResult{}, err
			}
		}
		need := n
		if a.When == "both" {
			need = 2 * n
		}
		if n < 1 || at < 0 || at+need > c.DurationFrames {
			return EffectResult{}, errs.New(errs.Validation, "the animation needs %d frames from frame %d, but clip %s has %d", need, at, c.ID, c.DurationFrames).
				WithHint("use a shorter duration")
		}
		// A picture that is inside the canvas is outside after moving by its size.
		if a.Side == "" {
			a.Side = p.side
		}
		axis, far := "x", float64(e.P.Settings.Width)
		switch a.Side {
		case "", "left", "right":
		case "top", "bottom":
			axis, far = "y", float64(e.P.Settings.Height)
		default:
			return EffectResult{}, errs.New(errs.Usage, "side must be left, right, top or bottom")
		}
		if a.Preset == "shake" {
			far *= 0.02
		}
		if a.Distance != nil {
			far = *a.Distance
		}
		if a.Side == "left" || a.Side == "top" {
			far = -far
		}
		motions := p.motions(axis, far)
		if a.Replace {
			for _, m := range motions {
				if _, fx, err := e.animated(c.ID, m.param, "", true); err != nil {
					return EffectResult{}, err
				} else if fx.Keyframes != nil {
					delete(fx.Keyframes, m.param)
				}
			}
		}
		for _, m := range motions {
			if in {
				if err := e.animate(c, m, at, n, false); err != nil {
					return EffectResult{}, err
				}
			}
			if out {
				if err := e.animate(c, m, c.DurationFrames-n, n, true); err != nil {
					return EffectResult{}, err
				}
			}
		}
		_, fx, err := e.animated(c.ID, motions[0].param, "", false)
		if err != nil {
			return EffectResult{}, fmt.Errorf("animation: %w", err)
		}
		return EffectResult{Clip: c.ID, Effect: fx}, nil
	})
}
