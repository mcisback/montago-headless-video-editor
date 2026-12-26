package engine

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
)

// These tests decode real output. Coded sources carry their frame number as ten
// vertical bars, so each output frame identifies the source frame it shows.

const tw, th = 320, 180

type rig struct {
	t   *testing.T
	eng *Engine
	dir string
}

func newRig(t *testing.T, fps string) *rig {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	eng, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := rational.Parse(fps)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := eng.Create(CreateOptions{Name: "test", Width: tw, Height: th, FrameRate: r}); err != nil {
		t.Fatal(err)
	}
	return &rig{t, eng, dir}
}

func (r *rig) ffmpeg(args ...string) []byte {
	r.t.Helper()
	cmd := exec.Command("ffmpeg", append([]string{"-v", "error", "-nostdin", "-y"}, args...)...)
	cmd.Dir = r.dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		r.t.Fatalf("ffmpeg %v: %v\n%s", args, err, errb.String())
	}
	return out.Bytes()
}

func (r *rig) coded(name, fps string, frames int, enc ...string) {
	src := fmt.Sprintf("nullsrc=s=%dx%d:r=%s,format=yuv420p,geq=lum='if(mod(floor(N/pow(2\\,floor(X/32)))\\,2)\\,235\\,16)':cb=128:cr=128", tw, th, fps)
	r.ffmpeg(append([]string{"-f", "lavfi", "-i", src, "-frames:v", fmt.Sprint(frames)}, append(enc, name)...)...)
}

func (r *rig) color(name, rgb string, seconds int) {
	r.ffmpeg("-f", "lavfi", "-i", fmt.Sprintf("color=c=%s:s=%dx%d:r=30:d=%d,format=gbrp", rgb, tw, th, seconds), "-c:v", "ffv1", name)
}

func (r *rig) do(op string, args any) any {
	r.t.Helper()
	c, err := NewCall(op, args)
	if err != nil {
		r.t.Fatal(err)
	}
	res, err := r.eng.Apply(context.Background(), "", []Call{c}, false)
	if err != nil {
		r.t.Fatalf("%s: %v", op, err)
	}
	return res.Results[0]
}

func (r *rig) render(from, to string) string {
	r.t.Helper()
	out := filepath.Join(r.dir, "out.mkv")
	res, err := r.eng.Render(context.Background(), RenderRequest{From: from, To: to, Output: render.Output{Path: out, Preset: "lossless", Overwrite: true}}, nil)
	if err != nil {
		r.t.Fatalf("render: %v %v", err, err)
	}
	_ = res
	return out
}

// rgb decodes a file to packed RGB frames.
func (r *rig) rgb(path string) [][]byte {
	raw := r.ffmpeg("-i", path, "-an", "-fps_mode", "passthrough", "-pix_fmt", "rgb24", "-f", "rawvideo", "-")
	var out [][]byte
	for n := tw * th * 3; len(raw) >= n; raw = raw[n:] {
		out = append(out, raw[:n])
	}
	return out
}

func pixel(f []byte, x, y int) [3]int {
	i := (y*tw + x) * 3
	return [3]int{int(f[i]), int(f[i+1]), int(f[i+2])}
}

// numbers reads the coded frame number of each frame; -1 is a black frame with
// no code (frame 0 is also black, so tests avoid relying on source frame 0).
func numbers(frames [][]byte) []int {
	var out []int
	for _, f := range frames {
		n := 0
		for b := 0; b < 10; b++ {
			if pixel(f, b*32+16, th/2)[0] > 128 {
				n |= 1 << b
			}
		}
		out = append(out, n)
	}
	return out
}

func (r *rig) samples(path string) [][2]float32 {
	raw := r.ffmpeg("-i", path, "-vn", "-ac", "2", "-f", "f32le", "-")
	out := make([][2]float32, len(raw)/8)
	binary.Read(bytes.NewReader(raw), binary.LittleEndian, out)
	return out
}

func seq(from, n int, step float64) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = from + int(math.Floor(float64(i)*step+1e-6))
	}
	return out
}

func equal(t *testing.T, what string, got, want []int) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s:\n got %v\nwant %v", what, got, want)
	}
}

var h264 = []string{"-c:v", "libx264", "-g", "50", "-bf", "3", "-crf", "12"}

func TestFrameAccuracy(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, project, source, file, speed string
		enc                                []string
		step                               float64
	}{
		{"same rate", "30", "30", "s.mp4", "", h264, 1},
		{"ntsc", "30000/1001", "30000/1001", "s.mp4", "", h264, 1},
		{"ntsc in matroska", "30000/1001", "30000/1001", "s.mkv", "", h264, 1},
		{"mpegts with start offset", "25", "25", "s.ts", "", h264, 1},
		{"60 to 30", "30", "60", "s.mp4", "", h264, 2},
		{"24 to 30", "30", "24", "s.mp4", "", h264, 0.8},
		{"double speed", "30", "30", "s.mp4", "2", h264, 2},
		{"half speed", "30", "30", "s.mp4", "0.5", h264, 0.5},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, c.project)
			r.coded(c.file, c.source, 300, c.enc...)
			r.do("media_import", MediaImportArgs{Paths: []string{c.file}})
			r.do("track_add", TrackAddArgs{Type: "video"})
			// 65 is not a keyframe and lies beyond the one second pre-roll.
			r.do("clip_add", ClipAddArgs{Asset: c.file, Track: "V1", In: "65f", Duration: "40f", At: "0"})
			want := 40
			if c.speed != "" {
				v := r.do("clip_speed", ClipSpeedArgs{Clip: "clip_001", Speed: c.speed}).(ClipsResult)
				want = int(v.Clips[0].Duration)
			}
			first := 65
			if c.source == "60" {
				first = 130
			} else if c.source == "24" {
				first = 52
			}
			equal(t, "frames", numbers(r.rgb(r.render("", ""))), seq(first, want, c.step))
		})
	}
}

func TestEditedTimelineContent(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.coded("s.mp4", "30", 300, h264...)
	r.do("media_import", MediaImportArgs{Paths: []string{"s.mp4"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "s.mp4", Track: "V1", In: "100f", Duration: "30f"})
	r.do("clip_split", ClipSplitArgs{Clip: "clip_001", At: "10f"})
	r.do("clip_split", ClipSplitArgs{Clip: "clip_002", At: "20f"})
	r.do("clip_remove", ClipRemoveArgs{Clip: "clip_002", Ripple: true})
	equal(t, "ripple delete", numbers(r.rgb(r.render("", ""))), append(seq(100, 10, 1), seq(120, 10, 1)...))

	r.do("clip_add", ClipAddArgs{Asset: "s.mp4", Track: "V1", In: "200f", Duration: "5f", At: "5f", Mode: "insert"})
	want := slices.Concat(seq(100, 5, 1), seq(200, 5, 1), seq(105, 5, 1), seq(120, 10, 1))
	equal(t, "insert", numbers(r.rgb(r.render("", ""))), want)
	// A range must be identical to the same frames of the full render.
	equal(t, "range", numbers(r.rgb(r.render("3f", "17f"))), want[3:17])

	r.do("clip_move", ClipMoveArgs{Clip: "clip_001", At: "3f", Ripple: true})
	equal(t, "gap is black", numbers(r.rgb(r.render("", ""))), append([]int{0, 0, 0}, want...))
}

func TestTransitionKeepsTimingAndBlends(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.coded("s.mp4", "30", 300, h264...)
	r.color("red.mkv", "red", 4)
	r.color("blue.mkv", "blue", 4)
	r.do("media_import", MediaImportArgs{Paths: []string{"s.mp4", "red.mkv", "blue.mkv"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "red.mkv", Track: "V1", In: "1s", Duration: "30f"})
	r.do("clip_add", ClipAddArgs{Asset: "blue.mkv", Track: "V1", In: "1s", Duration: "30f"})
	r.do("clip_add", ClipAddArgs{Asset: "s.mp4", Track: "V1", In: "100f", Duration: "30f"})
	r.do("transition_add", TransitionAddArgs{From: "clip_001", To: "clip_002", Type: "dissolve", Duration: "10f"})
	r.do("transition_add", TransitionAddArgs{From: "clip_002", To: "clip_003", Type: "wipe-left", Duration: "10f"})
	f := r.rgb(r.render("", ""))
	if len(f) != 90 {
		t.Fatalf("%d frames, want 90", len(f))
	}
	for n, want := range map[int][3]int{24: {255, 0, 0}, 30: {127, 0, 127}, 35: {0, 0, 255}, 54: {0, 0, 255}} {
		got := pixel(f[n], 100, 90)
		for i := range got {
			if d := got[i] - want[i]; d > 4 || d < -4 {
				t.Errorf("frame %d: %v, want %v", n, got, want)
			}
		}
	}
	// After the transition the incoming clip shows exactly its own frames.
	equal(t, "incoming clip", numbers(f[65:]), seq(105, 25, 1))
	g := r.rgb(r.render("28f", "62f"))
	for i := range g {
		if !bytes.Equal(g[i], f[28+i]) {
			t.Fatalf("range frame %d differs from full render", i)
		}
	}
}

func TestCompositingAndEffects(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.color("red.mkv", "red", 1)
	r.color("grey.mkv", "0x808080", 1)
	r.color("green.mkv", "0x00ff00", 1)
	r.ffmpeg("-f", "lavfi", "-i", "color=c=white@0.5:s=100x100,format=rgba", "-frames:v", "1", "logo.png")
	r.do("media_import", MediaImportArgs{Paths: []string{"red.mkv", "grey.mkv", "green.mkv", "logo.png"}})
	for range 2 {
		r.do("track_add", TrackAddArgs{Type: "video"})
	}
	r.do("clip_add", ClipAddArgs{Asset: "red.mkv", Track: "V1", Duration: "10f"})
	r.do("clip_add", ClipAddArgs{Asset: "logo.png", Track: "V2", At: "0", Duration: "10f"})
	r.do("effect_add", EffectAddArgs{Clip: "clip_002", Type: "transform", Params: map[string]any{"fit": "none", "x": -110.0, "y": -40.0}})
	check := func(what string, x, y int, want [3]int) {
		t.Helper()
		f := r.rgb(r.render("", ""))
		got := pixel(f[5], x, y)
		for i := range got {
			if d := got[i] - want[i]; d > 3 || d < -3 {
				t.Errorf("%s at %d,%d: %v, want %v", what, x, y, got, want)
				return
			}
		}
	}
	check("half white logo", 5, 5, [3]int{255, 127, 127})
	check("logo edge inside", 99, 99, [3]int{255, 127, 127})
	check("logo edge outside", 100, 99, [3]int{255, 0, 0})
	r.do("effect_update", EffectUpdateArgs{Effect: "fx_001", Params: map[string]any{"opacity": 0.5}})
	check("quarter opacity", 5, 5, [3]int{255, 64, 64})
	r.do("effect_update", EffectUpdateArgs{Effect: "fx_001", Params: map[string]any{"x": 5000.0}})
	check("off canvas", 5, 5, [3]int{255, 0, 0})
	r.do("clip_remove", ClipRemoveArgs{Clip: "clip_002"})

	r.do("clip_add", ClipAddArgs{Asset: "green.mkv", Track: "V2", At: "0", Duration: "10f", ID: "key"})
	check("above", 100, 90, [3]int{0, 255, 0})
	r.do("effect_add", EffectAddArgs{Clip: "key", Type: "chroma-key"})
	check("keyed out", 100, 90, [3]int{255, 0, 0})
	r.do("clip_remove", ClipRemoveArgs{Clip: "key"})

	r.do("clip_add", ClipAddArgs{Asset: "grey.mkv", Track: "V2", At: "0", Duration: "10f", ID: "g"})
	r.do("effect_add", EffectAddArgs{Clip: "g", Type: "color-correction", ID: "cc", Params: map[string]any{"exposure": 0.5}})
	check("exposure", 100, 90, [3]int{181, 181, 181})
	r.do("effect_update", EffectUpdateArgs{Effect: "cc", Params: map[string]any{"exposure": nil, "brightness": 0.1}})
	check("brightness", 100, 90, [3]int{153, 153, 153})
	r.do("effect_remove", EffectArgs{Effect: "cc"})
	r.do("effect_add", EffectAddArgs{Clip: "g", Type: "fade", Params: map[string]any{"inFrames": 10}})
	check("half way through fade", 100, 90, [3]int{191, 64, 64})
}

// Every catalogue entry must have a working lowering.
func TestWholeCatalogueRenders(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=3", "-f", "lavfi", "-i", "sine=d=3", "-c:v", "libx264", "-pix_fmt", "yuv420p", "s.mp4")
	r.do("media_import", MediaImportArgs{Paths: []string{"s.mp4"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	os.WriteFile(filepath.Join(r.dir, "l.cube"), []byte("LUT_1D_SIZE 2\n0 0 0\n1 1 0.5\n"), 0o644)
	for i, id := range []string{"a", "b"} {
		r.do("clip_add", ClipAddArgs{Asset: "s.mp4", Track: "V1", AudioTrack: "A1", In: "1s", Duration: "10f", ID: id})
		for _, s := range effects.List() {
			params := map[string]any{}
			for _, p := range s.Params {
				if p.Type == "file" {
					params[p.Name] = "l.cube"
				}
			}
			if i == 1 { // every numeric parameter off its default
				for _, p := range s.Params {
					switch p.Type {
					case "number":
						params[p.Name] = (*p.Max-*p.Min)*0.1 + *p.Min
					case "integer":
						params[p.Name] = 3
					case "boolean":
						params[p.Name] = true
					case "curve":
						params[p.Name] = "0,0.1 0.5,0.4 1,1"
					}
				}
			}
			clip := id
			if s.Kind == effects.Audio {
				clip = fmt.Sprintf("clip_%03d", i+1)
			}
			r.do("effect_add", EffectAddArgs{Clip: clip, Type: s.Type, Params: params})
		}
	}
	for _, x := range effects.Transitions() {
		from, to := "a", "b"
		if x.Kind == effects.Audio {
			from, to = "clip_001", "clip_002"
		}
		r.do("transition_add", TransitionAddArgs{From: from, To: to, Type: x.Type, Duration: "6f", ID: "x"})
		out := r.render("", "")
		if n := len(r.rgb(out)); n != 20 {
			t.Errorf("%s: %d frames, want 20", x.Type, n)
		}
		if n := len(r.samples(out)); n != 32000 {
			t.Errorf("%s: %d samples, want 32000", x.Type, n)
		}
		r.do("transition_remove", TransitionArgs{"x"})
	}
}

func rms(s [][2]float32, ch int) float64 {
	var sum float64
	for _, v := range s {
		sum += float64(v[ch]) * float64(v[ch])
	}
	return math.Sqrt(sum / float64(len(s)))
}

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s: %.4f, want %.4f", what, got, want)
	}
}

func TestAudioSampleAccuracy(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30000/1001")
	// One full-scale sample at the start of every second.
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='if(eq(mod(n\\,48000)\\,0)\\,0.9\\,0)':s=48000:d=10", "-c:a", "pcm_s16le", "click.wav")
	r.do("media_import", MediaImportArgs{Paths: []string{"click.wav"}})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "click.wav", Track: "A1", In: "100f", Duration: "60f", At: "31f"})
	s := r.samples(r.render("", ""))
	fps := rational.Rational{Num: 30000, Den: 1001}
	if want := rational.Samples(91, fps, 48000); int64(len(s)) != want {
		t.Fatalf("%d samples, want %d", len(s), want)
	}
	var got []int
	for i, v := range s {
		if v[0] > 0.4 {
			got = append(got, i)
			near(t, "mono level is kept", float64(v[0]), 0.9, 0.01)
		}
	}
	base := int(rational.Samples(31, fps, 48000) - rational.Samples(100, fps, 48000))
	equal(t, "clicks", got, []int{4*48000 + base, 5*48000 + base})
}

func TestAudioMixAndLoudness(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.1*sin(2*PI*1000*t)|0.1*sin(2*PI*1000*t)':s=48000:d=10", "-c:a", "pcm_f32le", "tone.wav")
	r.do("media_import", MediaImportArgs{Paths: []string{"tone.wav"}})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "tone.wav", Track: "A1", In: "1s", Duration: "3s"})
	r.do("clip_add", ClipAddArgs{Asset: "tone.wav", Track: "A1", In: "1s", Duration: "3s"})
	const tone = 0.0707107
	r.do("transition_add", TransitionAddArgs{From: "clip_001", To: "clip_002", Type: "crossfade-linear", Duration: "1s"})
	s := r.samples(r.render("", ""))
	near(t, "steady", rms(s[48000:96000], 0), tone, 0.001)
	// The sources are in phase at the cut, so a linear crossfade is transparent.
	near(t, "crossfade", rms(s[120000:168000], 0), tone, 0.001)

	r.do("effect_add", EffectAddArgs{Clip: "clip_001", Type: "gain", Params: map[string]any{"db": 6.0}})
	r.do("effect_add", EffectAddArgs{Clip: "clip_001", Type: "pan", Params: map[string]any{"position": -1.0}})
	s = r.samples(r.render("", ""))
	near(t, "gain left", rms(s[48000:96000], 0), tone*1.9953, 0.002)
	near(t, "pan right", rms(s[48000:96000], 1), 0, 0.0001)

	target := -16.0
	r.do("audio_normalize", AudioNormalizeArgs{TargetLufs: &target})
	out := r.render("", "")
	a, err := r.eng.Analyze(context.Background(), "", out, media.AnalyzeOptions{Kinds: []string{"loudness"}})
	if err != nil {
		t.Fatal(err)
	}
	near(t, "integrated loudness", *a.Loudness.IntegratedLufs, target, 0.5)
}

func TestLinkedAudioStaysInSync(t *testing.T) {
	t.Parallel()
	r := newRig(t, "25")
	// White flash and click together at 2 s and 4 s.
	r.ffmpeg("-f", "lavfi", "-i", "color=black:s=320x180:r=25:d=6,geq=lum='if(between(N\\,50\\,50)+between(N\\,100\\,100)\\,235\\,16)':cb=128:cr=128",
		"-f", "lavfi", "-i", "aevalsrc='if(between(mod(t\\,2)\\,0\\,0.002)*gt(t\\,1)\\,0.9\\,0)':s=48000:d=6", "-c:v", "libx264", "-c:a", "aac", "-b:a", "256k", "s.mp4")
	r.do("media_import", MediaImportArgs{Paths: []string{"s.mp4"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "s.mp4", Track: "V1", AudioTrack: "A1"})
	r.do("clip_trim", ClipTrimArgs{Clip: "clip_001", In: "1s", Out: "5s", Ripple: true})
	r.do("clip_move", ClipMoveArgs{Clip: "clip_002", At: "7f"})
	out := r.render("", "")
	frames, samples := r.rgb(out), r.samples(out)
	var flashes, clicks []int
	for i, f := range frames {
		if pixel(f, 10, 10)[0] > 128 {
			flashes = append(flashes, i)
		}
	}
	for i := 0; i < len(samples); i++ {
		if samples[i][0] > 0.3 {
			clicks = append(clicks, i)
			i += 4800
		}
	}
	equal(t, "flashes", flashes, []int{32, 82})
	if len(clicks) != 2 {
		t.Fatalf("clicks at %v", clicks)
	}
	for i := range clicks { // within 1 ms; AAC smears the edge
		near(t, "click offset", float64(clicks[i]), float64(flashes[i]*1920), 48)
	}
}

func TestAnalysis(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "color=black:s=320x180:r=30:d=2", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=2",
		"-f", "lavfi", "-i", "aevalsrc='if(lt(t\\,2)\\,0\\,0.2*sin(2*PI*440*t))':d=4", "-filter_complex", "[0][1]concat=n=2[v]", "-map", "[v]", "-map", "2", "-pix_fmt", "yuv420p", "s.mkv")
	a, err := r.eng.Analyze(context.Background(), "", "s.mkv", media.AnalyzeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Silence) != 1 || a.Silence[0].StartFrames != 0 || a.Silence[0].EndFrames != 60 {
		t.Errorf("silence %+v", a.Silence)
	}
	if len(a.Black) != 1 || a.Black[0].EndFrames != 60 {
		t.Errorf("black %+v", a.Black)
	}
	if len(a.Scenes) != 1 || a.Scenes[0].Frame != 60 {
		t.Errorf("scenes %+v", a.Scenes)
	}
}

func TestRefusesPlaylistsAndEscapes(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.color("ok.mkv", "red", 1)
	os.WriteFile(filepath.Join(r.dir, "x.m3u8"), []byte("#EXTM3U\n#EXTINF:1,\nok.mkv\n#EXT-X-ENDLIST\n"), 0o644)
	os.WriteFile(filepath.Join(r.dir, "x.ffconcat"), []byte("ffconcat version 1.0\nfile ok.mkv\n"), 0o644)
	for _, f := range []string{"x.m3u8", "x.ffconcat"} {
		if _, _, err := r.eng.Inspect(context.Background(), f); err == nil {
			t.Errorf("%s was accepted", f)
		}
	}
	ws := filepath.Join(r.dir, "ws")
	os.Mkdir(ws, 0o755)
	os.Symlink(r.dir, filepath.Join(ws, "link"))
	c, err := NewConfined(ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../ok.mkv", "link/ok.mkv", "link/new/x.mkv", filepath.Join(r.dir, "ok.mkv")} {
		if _, err := c.Path(p); err == nil || !strings.Contains(err.Error(), "outside the workspace") {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, err := c.Path("new/dir/out.mp4"); err != nil {
		t.Error(err)
	}
	// An escaping path inside the project file must be caught as well.
	if _, _, err := c.Create(CreateOptions{Name: "x"}); err != nil {
		t.Fatal(err)
	}
	s, _ := c.Store("")
	_, err = s.Update("test", true, func(p *project.Project) error {
		p.Assets = append(p.Assets, &project.Asset{ID: "a", Path: "../ok.mkv", Type: "video"})
		p.Sequences = append(p.Sequences, &project.Sequence{ID: "main", Tracks: []*project.Track{{ID: "V1", Type: "video",
			Clips: []*project.Clip{{ID: "c", AssetID: "a", DurationFrames: 10}}}}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Render(context.Background(), RenderRequest{Output: render.Output{Path: "o.mp4"}}, nil); err == nil || !strings.Contains(err.Error(), "outside the workspace") {
		t.Errorf("render: %v", err)
	}
}

// Encoder names contain hyphens and capitals; a parsing slip hides presets.
func TestCapabilitiesMatchFFmpeg(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	out, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range render.Presets() {
		for _, e := range []string{p.VideoEncoder, p.AudioEncoder} {
			if e != "" && r.eng.Tools.HasEncoder(e) != strings.Contains(string(out), " "+e+" ") {
				t.Errorf("%s: availability is wrong", e)
			}
		}
	}
	for _, f := range render.Filters() {
		if !r.eng.Tools.HasFilter(f) {
			t.Errorf("no filter %s", f)
		}
	}
}

// Every available preset must produce a file with the right length.
func TestPresets(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=1", "-f", "lavfi", "-i", "sine=d=1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "s.mp4")
	r.do("media_import", MediaImportArgs{Paths: []string{"s.mp4"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "s.mp4", Track: "V1", AudioTrack: "A1", Duration: "20f"})
	for _, p := range render.Presets() {
		for _, ext := range p.Extensions {
			if p.Name == "png" || p.VideoEncoder != "" && !r.eng.Tools.HasEncoder(p.VideoEncoder) || p.AudioEncoder != "" && !r.eng.Tools.HasEncoder(p.AudioEncoder) {
				t.Logf("%s.%s skipped", p.Name, ext)
				continue
			}
			res, err := r.eng.Render(context.Background(), RenderRequest{Output: render.Output{Path: p.Name + "." + ext, Preset: p.Name}}, nil)
			if err != nil {
				t.Errorf("%s.%s: %v %v", p.Name, ext, err, err)
				continue
			}
			if d := res.Media.Duration.Float(); math.Abs(d-2.0/3) > 0.04 {
				t.Errorf("%s.%s lasts %.3f s", p.Name, ext, d)
			}
		}
	}
}

// Long graphs go through a file rather than the command line.
func TestManyClips(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.coded("s.mp4", "30", 300, h264...)
	r.do("media_import", MediaImportArgs{Paths: []string{"s.mp4"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	var calls []Call
	var want []int
	for i := range 60 {
		c, _ := NewCall("clip_add", ClipAddArgs{Asset: "s.mp4", Track: "V1", In: fmt.Sprintf("%df", 290-i*4), Duration: "2f"})
		calls = append(calls, c)
		want = append(want, 290-i*4, 291-i*4)
	}
	if _, err := r.eng.Apply(context.Background(), "", calls, false); err != nil {
		t.Fatal(err)
	}
	equal(t, "frames", numbers(r.rgb(r.render("", ""))), want)
}

// Variable-rate footage: each output frame shows whatever was on screen then.
func TestVariableFrameRate(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	src := fmt.Sprintf("nullsrc=s=%dx%d:r=30,format=yuv420p,geq=lum='if(mod(floor(N/pow(2\\,floor(X/32)))\\,2)\\,235\\,16)':cb=128:cr=128,select='not(mod(n\\,7))+not(mod(n\\,5))'", tw, th)
	r.ffmpeg("-f", "lavfi", "-i", src, "-frames:v", "90", "-fps_mode", "vfr", "-c:v", "libx264", "-crf", "12", "vfr.mp4")
	v := r.do("media_import", MediaImportArgs{Paths: []string{"vfr.mp4"}}).(AssetsResult).Assets[0].Media.Video
	if !v.VariableRate {
		t.Error("not detected as variable rate")
	}
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "vfr.mp4", Track: "V1", In: "66f", Duration: "50f"})
	var want []int
	for n := 66; n < 116; n++ {
		want = append(want, max(n/7*7, n/5*5))
	}
	equal(t, "frames", numbers(r.rgb(r.render("", ""))), want)
}

func TestFreezeDetection(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=1,tpad=stop_mode=clone:stop_duration=2", "-pix_fmt", "yuv420p", "s.mkv")
	a, err := r.eng.Analyze(context.Background(), "", "s.mkv", media.AnalyzeOptions{Kinds: []string{"freeze"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Freeze) != 1 || a.Freeze[0].StartFrames < 28 || a.Freeze[0].StartFrames > 31 || a.Freeze[0].EndFrames < 89 {
		t.Errorf("freeze %+v", a.Freeze)
	}
}

// Grading must not reduce a high bit depth source to 8 bits.
func TestSixteenBitPrecision(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	// A dark ramp with 320 of 65536 levels: less than two steps in 8 bits.
	r.ffmpeg("-f", "lavfi", "-i", "nullsrc=s=320x180:r=30:d=1,format=rgb48le,geq=r='8000+X':g='8000+X':b='8000+X'", "-c:v", "ffv1", "ramp.mkv")
	r.do("media_import", MediaImportArgs{Paths: []string{"ramp.mkv"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "ramp.mkv", Track: "V1", Duration: "2f"})
	r.do("clip_add", ClipAddArgs{Asset: "ramp.mkv", Track: "V2", Duration: "2f"})
	r.do("effect_add", EffectAddArgs{Clip: "clip_002", Type: "transform", Params: map[string]any{"opacity": 0.5}})
	r.do("effect_add", EffectAddArgs{Clip: "clip_002", Type: "color-correction", Params: map[string]any{"exposure": 1}})
	raw := r.ffmpeg("-i", r.render("", ""), "-frames:v", "1", "-pix_fmt", "rgb48le", "-f", "rawvideo", "-")
	for x := range tw {
		got := float64(int(raw[x*6]) | int(raw[x*6+1])<<8)
		near(t, fmt.Sprintf("column %d", x), got, 1.5*float64(8000+x), 6)
	}
}

// FFmpeg 9.1 corrupts one 16-bit conversion, depending on size and cropping.
func TestPlanarSourcesAtOddSizes(t *testing.T) {
	t.Parallel()
	for _, size := range []string{"318x178", "1366x768"} {
		r := newRig(t, "30")
		var w, h int
		fmt.Sscanf(size, "%dx%d", &w, &h)
		if _, _, err := r.eng.Create(CreateOptions{Name: "odd", Path: "odd.json", Width: w, Height: h}); err != nil {
			t.Fatal(err)
		}
		for i, f := range []string{"gbrp", "gbrp10le", "gbrp16le", "gbrap"} {
			name := f + ".mkv"
			r.ffmpeg("-f", "lavfi", "-i", "color=white:s="+size+":r=30:d=0.2,format="+f, "-c:v", "ffv1", name)
			var calls []Call
			add := func(op string, args any) {
				c, err := NewCall(op, args)
				if err != nil {
					t.Fatal(err)
				}
				calls = append(calls, c)
			}
			if i == 0 {
				add("track_add", TrackAddArgs{Type: "video"})
			}
			add("media_import", MediaImportArgs{Paths: []string{name}})
			add("clip_add", ClipAddArgs{Asset: name, Track: "V1", Duration: "2f", ID: "c" + fmt.Sprint(i)})
			add("effect_add", EffectAddArgs{Clip: "c" + fmt.Sprint(i), Type: "crop", Params: map[string]any{"left": 0.01}})
			add("effect_add", EffectAddArgs{Clip: "c" + fmt.Sprint(i), Type: "transform", Params: map[string]any{"fit": "cover"}})
			if _, err := r.eng.Apply(context.Background(), "odd.json", calls, false); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := r.eng.Render(context.Background(), RenderRequest{Project: "odd.json", Output: render.Output{Path: "o.mkv", Preset: "lossless"}}, nil); err != nil {
			t.Fatal(err)
		}
		raw := r.ffmpeg("-i", "o.mkv", "-pix_fmt", "gray", "-f", "rawvideo", "-")
		if len(raw) != 8*w*h {
			t.Fatalf("%s: %d bytes", size, len(raw))
		}
		for i, v := range raw {
			if v < 250 {
				t.Fatalf("%s: frame %d has a hole at %d,%d", size, i/(w*h), i%(w*h)%w, i%(w*h)/w)
			}
		}
	}
}

// Clips must start on their exact frame at rates that are not whole numbers.
func TestStartFramesAtNTSCRates(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30000/1001")
	r.coded("s.mp4", "30000/1001", 200, h264...)
	r.do("media_import", MediaImportArgs{Paths: []string{"s.mp4"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	want := make([]int, 0, 200)
	for i := range 40 { // single frames at irregular distances
		for range i % 7 {
			want = append(want, 0)
		}
		r.do("clip_add", ClipAddArgs{Asset: "s.mp4", Track: "V1", At: fmt.Sprintf("%df", len(want)), In: fmt.Sprintf("%df", 100+i), Duration: "1f"})
		want = append(want, 100+i)
	}
	equal(t, "frames", numbers(r.rgb(r.render("", ""))), want)
}

func (r *rig) fails(code errs.Code, op string, args any) {
	r.t.Helper()
	c, err := NewCall(op, args)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.eng.Apply(context.Background(), "", []Call{c}, false); err == nil || errs.From(err).Code != code {
		r.t.Errorf("%s: %v, want %s", op, err, code)
	}
}

// talk places a coded picture with tones from 1 to 2 s and 4 to 5 s of 6 s.
func (r *rig) talk() {
	r.coded("p.mp4", "30", 180, h264...)
	r.ffmpeg("-i", "p.mp4", "-f", "lavfi", "-i", "aevalsrc='0.3*sin(2*PI*440*t)*(between(t,1,2)+between(t,4,5))':s=48000:d=6", "-c:v", "copy", "-c:a", "pcm_s16le", "talk.mkv")
	r.do("media_import", MediaImportArgs{Paths: []string{"talk.mkv"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "talk.mkv", Track: "V1", AudioTrack: "A1"})
}
