// Package effects is the backend-neutral catalogue of effects and transitions.
package effects

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/color"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

const (
	Video = "video"
	Audio = "audio"
)

// Param describes one parameter. Type is number, integer, boolean, color, enum,
// curve ("x,y x,y ...") or file (a path relative to the project file).
type Param struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Default     any      `json:"default"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Values      []string `json:"values,omitempty"`
	Description string   `json:"description"`
	// Animatable parameters accept keyframes.
	Animatable bool `json:"animatable,omitempty"`
	Required   bool `json:"required,omitempty"`
}

// Spec describes an effect or a transition.
type Spec struct {
	Type        string  `json:"type"`
	Kind        string  `json:"kind"`
	Description string  `json:"description"`
	Params      []Param `json:"params"`
	// Unique effects may appear once per clip.
	Unique bool `json:"unique,omitempty"`
	// Clip effects depend on the time in a clip and cannot process a bus.
	Clip bool `json:"clipOnly,omitempty"`
}

func num(name string, def, lo, hi float64, desc string) Param {
	return Param{Name: name, Type: "number", Default: def, Min: &lo, Max: &hi, Description: desc}
}

// anim is num for a parameter that accepts keyframes.
func anim(name string, def, lo, hi float64, desc string) Param {
	p := num(name, def, lo, hi, desc)
	p.Animatable = true
	return p
}
func integer(name string, def, lo, hi float64, desc string) Param {
	p := num(name, def, lo, hi, desc)
	p.Type = "integer"
	return p
}
func boolean(name string, desc string) Param {
	return Param{Name: name, Type: "boolean", Default: false, Description: desc}
}
func curve(name, desc string) Param {
	return Param{Name: name, Type: "curve", Default: "", Description: desc + `, as "0,0 0.5,0.6 1,1"`}
}
func enum(name, def, desc string, values ...string) Param {
	return Param{Name: name, Type: "enum", Default: def, Values: values, Description: desc}
}

const maxFrames = 1e7

var catalogue = []Spec{
	{Type: "transform", Kind: Video, Unique: true, Description: "Fit, scale, rotate, position and fade the picture. Always applied after the other effects.", Params: []Param{
		enum("fit", "contain", "How the source fills the canvas before scale", "contain", "cover", "stretch", "none"),
		anim("scale", 1, 0.01, 20, "Uniform scale after fitting"),
		anim("x", 0, -20000, 20000, "Offset of the picture centre from the canvas centre, project pixels, right is positive"),
		anim("y", 0, -20000, 20000, "Offset of the picture centre from the canvas centre, project pixels, down is positive"),
		anim("rotation", 0, -360, 360, "Clockwise rotation in degrees about the centre"),
		anim("opacity", 1, 0, 1, "Opacity"),
	}},
	{Type: "crop", Kind: Video, Description: "Remove a fraction of the picture from each edge.", Params: []Param{
		num("left", 0, 0, 0.95, "Fraction of width"), num("right", 0, 0, 0.95, "Fraction of width"),
		num("top", 0, 0, 0.95, "Fraction of height"), num("bottom", 0, 0, 0.95, "Fraction of height"),
	}},
	{Type: "flip", Kind: Video, Description: "Mirror the picture.", Params: []Param{
		boolean("horizontal", "Mirror left-right"), boolean("vertical", "Mirror top-bottom"),
	}},
	{Type: "color-correction", Kind: Video, Description: "Primary correction on gamma-encoded RGB: exposure, contrast around mid-grey, brightness, gamma, then saturation.", Params: []Param{
		anim("exposure", 0, -4, 4, "Stops; multiplies encoded values by 2^exposure"),
		anim("contrast", 1, 0, 4, "Contrast around 0.5"),
		anim("brightness", 0, -1, 1, "Added to every channel"),
		anim("gamma", 1, 0.1, 10, "Above 1 lifts midtones"),
		anim("saturation", 1, 0, 2, "0 is greyscale"),
	}},
	{Type: "white-balance", Kind: Video, Description: "Warm or cool the picture, keeping its brightness.", Params: []Param{
		anim("temperature", 0, -100, 100, "Positive is warmer"),
		anim("tint", 0, -100, 100, "Positive is towards magenta, negative towards green"),
	}},
	{Type: "color-wheels", Kind: Video, Description: "Lift, gamma and gain per channel, for shadows, midtones and highlights.", Params: []Param{
		anim("liftRed", 0, -0.5, 0.5, "Moves black, keeps white; red channel"), anim("liftGreen", 0, -0.5, 0.5, "Moves black, keeps white; green channel"), anim("liftBlue", 0, -0.5, 0.5, "Moves black, keeps white; blue channel"),
		anim("gammaRed", 1, 0.1, 10, "Above 1 lifts midtones; red channel"), anim("gammaGreen", 1, 0.1, 10, "Above 1 lifts midtones; green channel"), anim("gammaBlue", 1, 0.1, 10, "Above 1 lifts midtones; blue channel"),
		anim("gainRed", 1, 0, 4, "Scales, keeps black; red channel"), anim("gainGreen", 1, 0, 4, "Scales, keeps black; green channel"), anim("gainBlue", 1, 0, 4, "Scales, keeps black; blue channel"),
	}},
	{Type: "curves", Kind: Video, Description: "Smooth tone curves through points; master applies before the channels.", Params: []Param{
		curve("master", "All channels"), curve("red", "Red channel"), curve("green", "Green channel"), curve("blue", "Blue channel"),
	}},
	{Type: "lut", Kind: Video, Description: "Apply a 1D or 3D lookup table from a .cube file. Expects display-encoded Rec. 709 input.", Params: []Param{
		{Name: "file", Type: "file", Default: "", Required: true, Description: ".cube file"},
		num("strength", 1, 0, 1, "Blend with the picture before the table"),
	}},
	{Type: "blur", Kind: Video, Description: "Gaussian blur.", Params: []Param{anim("radius", 5, 0.1, 200, "Standard deviation in source pixels")}},
	{Type: "sharpen", Kind: Video, Description: "3x3 sharpening.", Params: []Param{num("amount", 0.5, 0, 3, "Strength")}},
	{Type: "chroma-key", Kind: Video, Description: "Make a colour transparent.", Params: []Param{
		{Name: "color", Type: "color", Default: "#00ff00", Description: "Key colour, #rrggbb"},
		num("similarity", 0.15, 0.01, 1, "How far from the key colour is still removed"),
		num("blend", 0.05, 0, 1, "Edge softness"),
	}},
	{Type: "fade", Kind: Video, Unique: true, Description: "Fade opacity at the clip's start and end.", Params: []Param{
		integer("inFrames", 0, 0, maxFrames, "Fade-in length"), integer("outFrames", 0, 0, maxFrames, "Fade-out length"),
	}},
	{Type: "gain", Kind: Audio, Description: "Change level.", Params: []Param{anim("db", 0, -96, 36, "Decibels")}},
	{Type: "duck", Kind: Audio, Unique: true, Clip: true, Description: "Change level under a voice. Written by audio_duck, which replaces it.", Params: []Param{anim("db", 0, -96, 36, "Decibels, added to those of gain")}},
	{Type: "channels", Kind: Audio, Description: "Use one side of a stereo sound for both, or exchange or mix the sides.", Params: []Param{
		enum("use", "left", "left or right puts that side on both; swap exchanges them; mono mixes them", "left", "right", "swap", "mono"),
	}},
	{Type: "pan", Kind: Audio, Description: "Stereo balance.", Params: []Param{num("position", 0, -1, 1, "-1 left, 1 right")}},
	{Type: "audio-fade", Kind: Audio, Unique: true, Clip: true, Description: "Fade level at the clip's start and end.", Params: []Param{
		integer("inFrames", 0, 0, maxFrames, "Fade-in length"), integer("outFrames", 0, 0, maxFrames, "Fade-out length"),
	}},
	{Type: "highpass", Kind: Audio, Description: "Remove low frequencies.", Params: []Param{num("frequency", 80, 10, 20000, "Hz")}},
	{Type: "lowpass", Kind: Audio, Description: "Remove high frequencies.", Params: []Param{num("frequency", 12000, 10, 20000, "Hz")}},
	{Type: "equalizer", Kind: Audio, Description: "One peaking band; stack several for a full EQ.", Params: []Param{
		num("frequency", 1000, 10, 20000, "Hz"), num("gainDb", 0, -36, 36, "Decibels"), num("q", 1, 0.1, 20, "Quality factor"),
	}},
	{Type: "compressor", Kind: Audio, Description: "Downward compression.", Params: []Param{
		num("thresholdDb", -18, -60, 0, "Threshold"), num("ratio", 3, 1, 20, "Ratio"),
		num("attackMs", 10, 0.01, 2000, "Attack"), num("releaseMs", 200, 0.01, 9000, "Release"), num("makeupDb", 0, 0, 36, "Make-up gain"),
	}},
	{Type: "denoise", Kind: Audio, Description: "Reduce broadband noise.", Params: []Param{num("reductionDb", 12, 0.01, 97, "Reduction")}},
}

var transitions = func() []Spec {
	out := []Spec{
		{Type: "dissolve", Kind: Video, Description: "Cross dissolve"},
		{Type: "fade-black", Kind: Video, Description: "Dip to black"},
		{Type: "fade-white", Kind: Video, Description: "Dip to white"},
		{Type: "zoom-in", Kind: Video, Description: "Zoom into the outgoing clip"},
		{Type: "circle-open", Kind: Video, Description: "Iris reveal"},
	}
	for _, d := range []string{"left", "right", "up", "down"} {
		out = append(out, Spec{Type: "wipe-" + d, Kind: Video, Description: "Wipe moving " + d},
			Spec{Type: "slide-" + d, Kind: Video, Description: "Push moving " + d})
	}
	out = append(out, Spec{Type: "crossfade", Kind: Audio, Description: "Equal-power audio crossfade"},
		Spec{Type: "crossfade-linear", Kind: Audio, Description: "Linear audio crossfade, for correlated material"})
	for i := range out {
		out[i].Params = []Param{}
	}
	return out
}()

func List() []Spec        { return slices.Clone(catalogue) }
func Transitions() []Spec { return slices.Clone(transitions) }

func Lookup(typ string) (Spec, bool)           { return find(catalogue, typ) }
func LookupTransition(typ string) (Spec, bool) { return find(transitions, typ) }

func find(list []Spec, typ string) (Spec, bool) {
	for _, s := range list {
		if s.Type == typ {
			return s, true
		}
	}
	return Spec{}, false
}

// Names lists the types available for a kind, for error hints.
func Names(list []Spec, kind string) string {
	var n []string
	for _, s := range list {
		if s.Kind == kind {
			n = append(n, s.Type)
		}
	}
	sort.Strings(n)
	return strings.Join(n, ", ")
}

var colorRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// CheckParams validates params against the spec of an effect.
func (s Spec) CheckParams(params map[string]any) error {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		i := slices.IndexFunc(s.Params, func(p Param) bool { return p.Name == k })
		if i < 0 {
			var names []string
			for _, p := range s.Params {
				names = append(names, p.Name)
			}
			return errs.New(errs.Validation, "effect %s has no parameter %q", s.Type, k).WithHint("parameters: %s", strings.Join(names, ", "))
		}
		if err := s.Params[i].check(params[k]); err != nil {
			return errs.New(errs.Validation, "effect %s, parameter %s: %s", s.Type, k, err)
		}
	}
	for _, p := range s.Params {
		if _, ok := params[p.Name]; p.Required && !ok {
			return errs.New(errs.Validation, "effect %s needs the parameter %s", s.Type, p.Name)
		}
	}
	return nil
}

func (p Param) check(v any) error {
	switch p.Type {
	case "number", "integer":
		f, ok := toFloat(v)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("expected a number, got %v", v)
		}
		if p.Type == "integer" && f != math.Trunc(f) {
			return fmt.Errorf("expected an integer, got %v", v)
		}
		if f < *p.Min || f > *p.Max {
			return fmt.Errorf("%v is outside %v..%v", f, *p.Min, *p.Max)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("expected true or false, got %v", v)
		}
	case "color":
		if s, ok := v.(string); !ok || !colorRE.MatchString(s) {
			return fmt.Errorf("expected #rrggbb, got %v", v)
		}
	case "curve":
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("expected points as text, got %v", v)
		}
		if _, err := color.ParseCurve(s); err != nil {
			return err
		}
	case "file":
		if s, ok := v.(string); !ok || s == "" || strings.ContainsRune(s, 0) {
			return fmt.Errorf("expected a path, got %v", v)
		}
	case "enum":
		if s, ok := v.(string); !ok || !slices.Contains(p.Values, s) {
			return fmt.Errorf("expected one of %s, got %v", strings.Join(p.Values, ", "), v)
		}
	}
	return nil
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// Values reads validated parameters, falling back to defaults.
type Values struct {
	spec   Spec
	params map[string]any
	keys   map[string][]*Keyframe
	frame  float64
}

func (s Spec) Values(params map[string]any) Values { return Values{spec: s, params: params} }

func (v Values) get(name string) any {
	if k := v.keys[name]; len(k) > 0 {
		x := Eval(k, v.frame)
		if p, ok := v.spec.param(name); ok { // easings may overshoot
			x = min(*p.Max, max(*p.Min, x))
		}
		return x
	}
	if x, ok := v.params[name]; ok {
		return x
	}
	for _, p := range v.spec.Params {
		if p.Name == name {
			return p.Default
		}
	}
	panic("effects: " + v.spec.Type + " has no parameter " + name)
}
func (v Values) Num(name string) float64 { f, _ := toFloat(v.get(name)); return f }
func (v Values) Str(name string) string  { s, _ := v.get(name).(string); return s }
func (v Values) Bool(name string) bool   { b, _ := v.get(name).(bool); return b }
