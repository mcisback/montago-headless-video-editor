package engine

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/color"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// grade renders one frame of a flat color through effects and returns 0..1 RGB.
func (r *rig) grade(rgb [3]float64) [3]float64 {
	r.t.Helper()
	raw := r.ffmpeg("-i", r.render("", ""), "-frames:v", "1", "-pix_fmt", "rgb48le", "-f", "rawvideo", "-")
	var out [3]float64
	i := (th/2*tw + tw/2) * 6
	for ch := range out {
		out[ch] = float64(int(raw[i+2*ch])|int(raw[i+2*ch+1])<<8) / 65535
	}
	return out
}

func (r *rig) flat(name string, rgb [3]float64) {
	v := func(i int) string { return fmt.Sprintf("'%.0f'", rgb[i]*65535) }
	r.ffmpeg("-f", "lavfi", "-i", fmt.Sprintf("nullsrc=s=%dx%d:r=30:d=1,format=rgb48le,geq=r=%s:g=%s:b=%s", tw, th, v(0), v(1), v(2)), "-c:v", "ffv1", name)
}

func TestGradingMatchesItsMath(t *testing.T) {
	t.Parallel()
	in := [3]float64{0.3, 0.5, 0.7}
	cube := "LUT_3D_SIZE 2\n1 1 1\n0 1 1\n1 0 1\n0 0 1\n1 1 0\n0 1 0\n1 0 0\n0 0 0\n" // inverts
	s, _ := color.ParseCurve("0,0 0.5,0.8 1,1")
	red, _ := color.ParseCurve("0,0.2 1,1")
	r1, g1, b1 := color.Balance(60, -30)
	for name, c := range map[string]struct {
		params map[string]any
		want   [3]float64
	}{
		"white-balance": {map[string]any{"temperature": 60, "tint": -30}, [3]float64{in[0] * r1, in[1] * g1, in[2] * b1}},
		"color-wheels": {map[string]any{"liftRed": 0.1, "gammaGreen": 1.5, "gainBlue": 0.5},
			[3]float64{0.3 + 0.1*0.7, math.Pow(0.5, 1/1.5), 0.35}},
		"curves": {map[string]any{"master": "0,0 0.5,0.8 1,1", "red": "0,0.2 1,1"}, [3]float64{red(s(0.3)), 0.8, s(0.7)}},
		"lut":    {map[string]any{"file": "grades/invert.cube", "strength": 0.5}, [3]float64{0.5, 0.5, 0.5}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, "30")
			os.Mkdir(filepath.Join(r.dir, "grades"), 0o755)
			os.WriteFile(filepath.Join(r.dir, "grades", "invert.cube"), []byte(cube), 0o644)
			r.flat("in.mkv", in)
			r.do("media_import", MediaImportArgs{Paths: []string{"in.mkv"}})
			r.do("track_add", TrackAddArgs{Type: "video"})
			r.do("clip_add", ClipAddArgs{Asset: "in.mkv", Track: "V1", Duration: "1f"})
			r.do("effect_add", EffectAddArgs{Clip: "clip_001", Type: name, Params: c.params})
			got := r.grade(in)
			for ch := range got {
				near(t, fmt.Sprintf("channel %d", ch), got[ch], c.want[ch], 0.0005)
			}
		})
	}
}

func TestAnimatedGrading(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.color("grey.mkv", "0x808080", 1)
	r.do("media_import", MediaImportArgs{Paths: []string{"grey.mkv"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "grey.mkv", Track: "V1", Duration: "20f"})
	r.key("clip_001", "gainRed", 0, 0, "")
	r.key("clip_001", "gainRed", 10, 1, "")
	r.key("clip_001", "temperature", 10, 0, "")
	r.key("clip_001", "temperature", 19, 100, "")
	for i, f := range r.rgb(r.render("", "")) {
		rg, _, b := color.Balance(100*math.Max(0, float64(i-10))/9, 0)
		p := pixel(f, 100, 100)
		near(t, fmt.Sprintf("red, frame %d", i), float64(p[0]), 128*math.Min(1, float64(i)/10)*rg, 1.5)
		near(t, fmt.Sprintf("blue, frame %d", i), float64(p[2]), 128*b, 1.5)
	}
}

// A lookup table must obey the same rules as other files.
func TestLUTFileErrors(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.color("grey.mkv", "0x808080", 1)
	r.do("media_import", MediaImportArgs{Paths: []string{"grey.mkv"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "grey.mkv", Track: "V1"})
	os.WriteFile(filepath.Join(r.dir, "bad.cube"), []byte("LUT_3D_SIZE 2\n0 0 0\n"), 0o644)
	for params, code := range map[string]errs.Code{"": errs.Validation, "none.cube": errs.NotFound, "bad.cube": errs.Media} {
		a := EffectAddArgs{Clip: "clip_001", Type: "lut", Params: map[string]any{}}
		if params != "" {
			a.Params["file"] = params
		}
		c, _ := NewCall("effect_add", a)
		if _, err := r.eng.Apply(context.Background(), "", []Call{c}, false); err == nil || errs.From(err).Code != code {
			t.Errorf("%q: %v, want %s", params, err, code)
		}
	}
	ws, err := NewConfined(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := NewCall("effect_add", EffectAddArgs{Clip: "clip_001", Type: "lut", Params: map[string]any{"file": "../../x.cube"}})
	if _, err := ws.Apply(context.Background(), "", []Call{c}, false); err == nil || errs.From(err).Code != errs.Forbidden {
		t.Errorf("outside the workspace: %v", err)
	}
}

func TestHDRIsConverted(t *testing.T) {
	t.Parallel()
	for _, transfer := range []string{color.PQ, color.HLG} {
		r := newRig(t, "30")
		in := [3]float64{0.55, 0.45, 0.4}
		r.flat("rgb.mkv", in)
		r.ffmpeg("-i", "rgb.mkv", "-vf", "scale=out_color_matrix=bt2020:out_range=tv,format=yuv444p10le,setparams=colorspace=bt2020nc:color_primaries=bt2020:color_trc="+transfer+":range=tv",
			"-c:v", "libx264", "-qp", "0", "-colorspace", "bt2020nc", "-color_primaries", "bt2020", "-color_trc", transfer, "hdr.mkv")
		r.do("media_import", MediaImportArgs{Paths: []string{"hdr.mkv"}})
		r.do("track_add", TrackAddArgs{Type: "video"})
		r.do("clip_add", ClipAddArgs{Asset: "hdr.mkv", Track: "V1", Duration: "1f"})
		want := color.ToSDR(transfer, "bt2020")(in)
		got := r.grade(in)
		for ch := range got {
			near(t, fmt.Sprintf("%s channel %d", transfer, ch), got[ch], want[ch], 0.006)
		}
	}
}
