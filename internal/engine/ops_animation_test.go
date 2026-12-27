package engine

import (
	"math"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// boxRig shows a white 40x40 square for 60 frames on 320x180, off centre.
func boxRig(t *testing.T) *rig {
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "color=white:s=40x40", "-frames:v", "1", "box.png")
	r.do("media_import", MediaImportArgs{Paths: []string{"box.png"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "box.png", Track: "V1", Duration: "60f", ID: "box"})
	r.do("effect_add", EffectAddArgs{Clip: "box", Type: "transform", Params: map[string]any{"fit": "none", "x": 50.0, "opacity": 0.8}})
	return r
}

func TestAnimationPresets(t *testing.T) {
	t.Parallel()
	// light sums a frame's brightness; the centre is where it is.
	look := func(frame []byte) (light, x, y float64) {
		for i := 0; i < len(frame); i += 3 {
			v := float64(frame[i])
			light += v
			x += v * float64(i/3%320)
			y += v * float64(i/3/320)
		}
		if light > 0 {
			x, y = x/light, y/light
		}
		return
	}
	for name, p := range animations {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := boxRig(t)
			still, sx, sy := look(r.rgb(r.render("", ""))[30])
			a := AnimationAddArgs{Clip: "box", Preset: name, Duration: "20f"}
			if p.emphasis {
				a.At = "20f"
			} else {
				a.When = "both"
			}
			r.do("animation_add", a)
			frames := r.rgb(r.render("", ""))
			if len(frames) != 60 {
				t.Fatalf("%d frames", len(frames))
			}
			// At rest the clip looks as before.
			rests := []int{20, 30, 40}
			if p.emphasis {
				rests = []int{0, 20, 40, 59}
			}
			for _, i := range rests {
				l, x, y := look(frames[i])
				if math.Abs(l-still) > still*0.02 || math.Abs(x-sx) > 1 || math.Abs(y-sy) > 1 {
					t.Errorf("frame %d at rest: light %.0f at %.1f,%.1f; want %.0f at %.1f,%.1f", i, l, x, y, still, sx, sy)
				}
			}
			if p.emphasis {
				moved := false
				for _, f := range frames[21:40] {
					l, x, _ := look(f)
					moved = moved || math.Abs(x-sx) > 3 || l > still*1.15
				}
				if !moved {
					t.Error("nothing moved")
				}
				return
			}
			if l, _, _ := look(frames[0]); l > still*0.02 {
				t.Errorf("visible before entering: %.0f of %.0f", l, still)
			}
			// The exit is the entrance backwards.
			for i := 1; i < 20; i++ {
				l, x, y := look(frames[i])
				m, u, v := look(frames[60-i])
				if math.Abs(l-m) > still*0.03 || l > still*0.1 && (math.Abs(x-u) > 1.5 || math.Abs(y-v) > 1.5) {
					t.Errorf("frame %d: %.0f at %.1f,%.1f; leaving %.0f at %.1f,%.1f", i, l, x, y, m, u, v)
				}
			}
		})
	}
}

func TestAnimationsCombine(t *testing.T) {
	t.Parallel()
	r := boxRig(t)
	keys := func(param string) []*effects.Keyframe {
		return r.do("effect_update", EffectUpdateArgs{Effect: "fx_001", Params: map[string]any{}}).(EffectResult).Effect.Keyframes[param]
	}
	r.do("animation_add", AnimationAddArgs{Clip: "box", Preset: "slide", Side: "right", Duration: "10f"})
	r.do("animation_add", AnimationAddArgs{Clip: "box", Preset: "shake", At: "20f", Duration: "20f"})
	r.do("animation_add", AnimationAddArgs{Clip: "box", Preset: "slide", When: "out", Side: "bottom", Duration: "10f"})
	r.do("animation_add", AnimationAddArgs{Clip: "box", Preset: "fade", When: "out", Duration: "10f"})
	x := keys("x")
	if x[0].Value != 370 || x[1].Value != 50 || x[len(x)-1].Value != 50 || len(x) != 9 {
		t.Errorf("x keyframes: %d, first %+v", len(x), *x[0])
	}
	if y := keys("y"); len(y) != 2 || y[0].Frame != 50 || y[1].Value != 180 {
		t.Errorf("y keyframes: %d", len(y))
	}
	r.fails(errs.Conflict, "animation_add", AnimationAddArgs{Clip: "box", Preset: "slide", Duration: "10f"})
	r.do("animation_add", AnimationAddArgs{Clip: "box", Preset: "slide", Duration: "12f", Replace: true})
	if x := keys("x"); len(x) != 2 || x[0].Value != -270 || x[1].Frame != 12 || x[1].Value != 50 {
		t.Errorf("after replacing: %d keyframes, first %+v", len(x), *x[0])
	}

	far := -3.0
	for _, a := range []AnimationAddArgs{
		{Preset: "nope"}, {Preset: "fade", When: "never"}, {Preset: "fade", At: "1s"}, {Preset: "fade", Side: "left"},
		{Preset: "shake", When: "in"}, {Preset: "slide", Side: "north"}, {Preset: "slide", Distance: &far},
	} {
		a.Clip = "box"
		r.fails(errs.Usage, "animation_add", a)
	}
	r.fails(errs.Validation, "animation_add", AnimationAddArgs{Clip: "box", Preset: "pop", When: "both", Duration: "31f"})
	r.fails(errs.Validation, "animation_add", AnimationAddArgs{Clip: "box", Preset: "pop", Duration: "2f"})
}
