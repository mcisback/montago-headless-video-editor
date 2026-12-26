package engine

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
)

// column finds the first and last column of a row brighter than a threshold.
func span(f []byte, y int) (first, last int) {
	first = -1
	for x := range tw {
		if pixel(f, x, y)[0] > 128 {
			if first < 0 {
				first = x
			}
			last = x
		}
	}
	return
}

func (r *rig) key(clip, param string, frame int, value float64, easing string) {
	r.t.Helper()
	r.do("keyframe_add", KeyframeAddArgs{Clip: clip, Param: param, At: fmt.Sprintf("%df", frame), Value: value, Easing: easing})
}

// Every frame of an animated position and size must match the curve. The source
// runs at 24 fps so that repeated frames animate too.
func TestAnimatedGeometryIsFrameAccurate(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "color=c=white:s=40x40:r=24:d=4,format=gbrp", "-c:v", "ffv1", "box.mkv")
	r.do("media_import", MediaImportArgs{Paths: []string{"box.mkv"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "box.mkv", Track: "V1", Duration: "60f"})
	r.do("effect_add", EffectAddArgs{Clip: "clip_001", Type: "transform", Params: map[string]any{"fit": "none"}})
	r.key("clip_001", "x", 0, -100, "ease-in-out")
	r.key("clip_001", "x", 40, 100, "hold")
	r.key("clip_001", "x", 50, 0, "")
	r.key("clip_001", "scale", 10, 1, "")
	r.key("clip_001", "scale", 30, 2, "")
	spec, _ := effects.Lookup("transform")
	verify := func(what string, frames [][]byte, offset int) {
		t.Helper()
		p, _, _ := r.eng.Load("")
		v := spec.Values(nil).Animate(p.Sequences[0].Tracks[0].Clips[0].Effects[0].Keyframes)
		for i, f := range frames {
			at := v.At(float64(i + offset))
			w := int(math.Round(40 * at.Num("scale")))
			x := int(math.Round(float64(tw-w)/2 + at.Num("x")))
			if a, b := span(f, th/2); a != x || b != x+w-1 {
				t.Fatalf("%s: frame %d spans %d-%d, want %d-%d", what, i, a, b, x, x+w-1)
			}
		}
	}
	full := r.rgb(r.render("", ""))
	if len(full) != 60 {
		t.Fatalf("%d frames", len(full))
	}
	verify("full", full, 0)
	verify("range", r.rgb(r.render("17f", "45f")), 17)

	// Trimming the head keeps the animation on the content.
	r.do("clip_trim", ClipTrimArgs{Clip: "clip_001", In: "12f", Ripple: true})
	verify("trimmed", r.rgb(r.render("", "")), 0)
	for i, f := range r.rgb(r.render("", "")) {
		a, b := span(f, th/2)
		if c, d := span(full[i+12], th/2); a != c || b != d {
			t.Fatalf("frame %d moved after trimming", i)
		}
	}
}

// Animation with constant values must look exactly like no animation.
func TestConstantAnimationEqualsStatic(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=1,format=gbrp", "-c:v", "ffv1", "s.mkv")
	r.do("media_import", MediaImportArgs{Paths: []string{"s.mkv"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "s.mkv", Track: "V1", Duration: "5f"})
	r.do("effect_add", EffectAddArgs{Clip: "clip_001", Type: "color-correction", ID: "cc", Params: map[string]any{"exposure": 0.4, "gamma": 1.3, "saturation": 0.6}})
	r.do("effect_add", EffectAddArgs{Clip: "clip_001", Type: "blur", ID: "blur", Params: map[string]any{"radius": 2}})
	r.do("effect_add", EffectAddArgs{Clip: "clip_001", Type: "transform", Params: map[string]any{"scale": 0.7, "x": 30, "y": -90, "opacity": 0.5}})
	want := r.rgb(r.render("", ""))
	for p, v := range map[string]float64{"exposure": 0.4, "gamma": 1.3, "saturation": 0.6, "radius": 2, "scale": 0.7, "x": 30, "y": -90, "opacity": 0.5} {
		r.key("clip_001", p, 0, v, "")
	}
	for i, f := range r.rgb(r.render("", "")) {
		for j := range f {
			if d := int(f[j]) - int(want[i][j]); d > 1 || d < -1 {
				t.Fatalf("frame %d, byte %d: %d, want %d", i, j, f[j], want[i][j])
			}
		}
	}
}

func TestAnimatedColorOpacityRotation(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.color("grey.mkv", "0x808080", 2)
	r.do("media_import", MediaImportArgs{Paths: []string{"grey.mkv"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "grey.mkv", Track: "V1", Duration: "30f"})
	r.key("clip_001", "opacity", 0, 0, "")
	r.key("clip_001", "opacity", 20, 1, "")
	r.key("clip_001", "brightness", 20, 0, "hold")
	r.key("clip_001", "brightness", 25, 0.2, "")
	for i, f := range r.rgb(r.render("", "")) {
		want := 128 * math.Min(1, float64(i)/20)
		if i >= 25 {
			want = 179
		}
		near(t, fmt.Sprintf("level at frame %d", i), float64(pixel(f, 160, 90)[0]), want, 2)
	}
	r.key("clip_001", "opacity", 0, 1, "")
	r.do("effect_add", EffectAddArgs{Clip: "clip_001", Type: "crop", Params: map[string]any{"top": 0.45, "bottom": 0.45}})
	r.key("clip_001", "rotation", 0, 0, "")
	r.key("clip_001", "rotation", 18, 90, "")
	f := r.rgb(r.render("", ""))
	if pixel(f[0], 20, 90)[0] < 100 || pixel(f[0], 160, 20)[0] > 5 {
		t.Error("frame 0 should be a horizontal bar")
	}
	if pixel(f[18], 20, 90)[0] > 5 || pixel(f[18], 160, 20)[0] < 100 {
		t.Error("frame 18 should be a vertical bar")
	}
	if pixel(f[9], 160+50, 90+50)[0] < 100 || pixel(f[9], 160-50, 90+50)[0] > 5 {
		t.Error("frame 9 should lean clockwise")
	}
}

func TestAnimatedGain(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.5':s=48000:d=5", "-c:a", "pcm_f32le", "dc.wav")
	r.do("media_import", MediaImportArgs{Paths: []string{"dc.wav"}})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "dc.wav", Track: "A1", In: "1s", Duration: "3s", At: "10f"})
	r.key("clip_001", "db", 0, -40, "")
	r.key("clip_001", "db", 30, 0, "hold")
	r.key("clip_001", "db", 60, -20, "ease-out")
	r.key("clip_001", "db", 90, -6, "")
	p, _, _ := r.eng.Load("")
	keys := p.Sequences[0].Tracks[0].Clips[0].Effects[0].Keyframes["db"]
	s := r.samples(r.render("", ""))
	if len(s) != 160000 {
		t.Fatalf("%d samples", len(s))
	}
	for i := 16000; i < len(s); i += 777 {
		frame := float64(i-16000) / 1600
		if math.Abs(frame-60) < 0.1 {
			continue // the step lasts up to one 32 sample block
		}
		want := 0.5 * math.Pow(10, effects.Eval(keys, frame)/20)
		if got := float64(s[i][0]); math.Abs(20*math.Log10(got/want)) > 0.1 {
			t.Fatalf("sample %d: %.5f, want %.5f", i, got, want)
		}
	}
}

func TestTitlesAndCaptions(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30000/1001")
	r.color("blue.mkv", "0x0000ff", 4)
	r.do("media_import", MediaImportArgs{Paths: []string{"blue.mkv"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "blue.mkv", Track: "V1", Duration: "90f"})
	bright := func(f []byte, y0, y1 int) (n int) {
		for y := y0; y < y1; y++ {
			for x := range tw {
				if pixel(f, x, y)[0] > 200 {
					n++
				}
			}
		}
		return
	}
	size, y := 40.0, -50.0
	r.do("title_add", TitleAddArgs{Text: "Olá, Мир", Track: "V2", At: "10f", Duration: "20f", Y: &y, ID: "t", StyleArgs: StyleArgs{Size: &size}})
	f := r.rgb(r.render("", ""))
	if bright(f[9], 0, th) != 0 || bright(f[10], 0, 90) < 500 || bright(f[29], 0, 90) < 500 || bright(f[30], 0, th) != 0 {
		t.Errorf("title pixels: %d %d %d %d", bright(f[9], 0, th), bright(f[10], 0, 90), bright(f[29], 0, 90), bright(f[30], 0, th))
	}
	if bright(f[10], 90, th) != 0 {
		t.Error("the title is not in the upper half")
	}

	os.WriteFile(filepath.Join(r.dir, "s.srt"), []byte("1\n00:00:00,500 --> 00:00:01,000\nFirst\n\n2\n00:00:01,000 --> 00:00:02,000\nSecond line\n\n3\n00:00:01,500 --> 00:00:01,800\nOverlap\n"), 0o644)
	r.do("clip_remove", ClipRemoveArgs{Clip: "t"})
	r.do("caption_import", CaptionImportArgs{Path: "s.srt", Language: "eng"})
	size = 24
	r.do("caption_style", CaptionStyleArgs{Track: "caption_001", StyleArgs: StyleArgs{Size: &size}})
	f = r.rgb(r.render("", ""))
	visible := func(f []byte) bool { return bright(f, 90, th) > 50 }
	for i := range f {
		if want := i >= 15 && i < 60; visible(f[i]) != want {
			t.Errorf("frame %d: caption visible %v, want %v", i, !want, want)
		}
	}
	if bytes.Equal(f[29], f[30]) || !bytes.Equal(f[30], f[44]) || bytes.Equal(f[44], f[45]) || !bytes.Equal(f[54], f[59]) {
		t.Error("caption changes are not on their frames")
	}
	for i, g := range r.rgb(r.render("20f", "50f")) {
		if !bytes.Equal(g, f[20+i]) {
			t.Fatalf("range frame %d differs", i)
		}
	}

	mode := "embed"
	r.do("caption_style", CaptionStyleArgs{Track: "caption_001", Mode: &mode})
	for _, ext := range []string{"mp4", "mkv"} {
		res, err := r.eng.Render(context.Background(), RenderRequest{From: "20f", Output: render.Output{Path: "sub." + ext}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", "s", "-show_entries", "stream=codec_name:stream_tags=language", "-of", "csv=p=0", res.Path).Output()
		srt := string(r.ffmpeg("-i", res.Path, "-map", "0:s", "-f", "srt", "-"))
		if !strings.Contains(string(out), "eng") || !strings.Contains(srt, "00:00:00,334 --> 00:00:00,834\nSecond line\n") || !strings.Contains(srt, "00:00:01,134 --> 00:00:01,335\nSecond line\n") {
			t.Errorf("%s: %s %s", ext, out, srt)
		}
	}
	for _, bad := range []string{"שלום", "漢字"} {
		c, _ := NewCall("title_add", TitleAddArgs{Text: bad, Track: "V2"})
		if _, err := r.eng.Apply(context.Background(), "", []Call{c}, false); err == nil {
			t.Errorf("%s was accepted but cannot be drawn", bad)
		}
	}
}

func TestStillsExtendAtTheHead(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "color=white:s=32x32", "-frames:v", "1", "i.png")
	r.do("media_import", MediaImportArgs{Paths: []string{"i.png"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "i.png", Track: "V1", At: "20f", Duration: "20f"})
	v := r.do("clip_trim", ClipTrimArgs{Clip: "clip_001", In: "-10f"}).(ClipsResult).Clips[0]
	if v.Start != 10 || v.End != 40 {
		t.Errorf("%+v", v)
	}
}
