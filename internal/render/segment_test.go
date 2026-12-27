package render_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/engine"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
)

func ffmpeg(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("ffmpeg", append([]string{"-v", "error", "-nostdin", "-y"}, args...)...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, errb.String())
	}
	return out.Bytes()
}

// busy builds a sequence that uses everything a boundary could fall into: chained
// transitions, a long clip and moving title over all of it, gaps, captions,
// keyframes and overlapping sounds, at a frame rate that is not whole.
func busy(t *testing.T) (*engine.Engine, string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	ffmpeg(t, dir, "-f", "lavfi", "-i", "testsrc2=s=160x90:r=30000/1001:d=12", "-f", "lavfi", "-i", "aevalsrc='0.2*sin(2*PI*(200+40*t)*t)':s=44100:d=12", "-c:v", "libx264", "-g", "40", "-c:a", "flac", "-shortest", "a.mkv")
	eng, err := engine.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := eng.Create(engine.CreateOptions{Name: "busy", Width: 160, Height: 90, FrameRate: rational.Rational{Num: 30000, Den: 1001}}); err != nil {
		t.Fatal(err)
	}
	var calls []engine.Call
	do := func(op string, args map[string]any) {
		c, err := engine.NewCall(op, args)
		if err != nil {
			t.Fatal(err)
		}
		calls = append(calls, c)
	}
	type m = map[string]any
	do("media_import", m{"paths": []string{"a.mkv"}, "id": "a"})
	for _, typ := range []string{"video", "video", "video", "audio", "audio"} {
		do("track_add", m{"type": typ})
	}
	do("clip_add", m{"asset": "a", "track": "V1", "audioTrack": "A2", "out": "300f", "id": "long"})
	for i := range 12 {
		at := i * 21
		if i >= 8 {
			at += 9 // a gap
		}
		id := fmt.Sprintf("c%d", i)
		do("clip_add", m{"asset": "a", "track": "V2", "audioTrack": "A1", "at": fmt.Sprintf("%df", at), "in": fmt.Sprintf("%df", 20+i*17), "duration": "21f", "id": id})
		if i > 0 && i != 8 {
			do("transition_add", m{"from": fmt.Sprintf("c%d", i-1), "to": id, "type": "dissolve", "duration": "7f"})
		}
		if i%3 == 0 {
			do("effect_add", m{"clip": id, "type": "transform", "params": m{"scale": 0.6, "x": 10}})
		}
	}
	do("effect_add", m{"clip": "long", "type": "color-correction", "params": m{"saturation": 0.4}})
	do("title_add", m{"text": "over all", "track": "V3", "at": "5f", "duration": "270f", "id": "title", "size": 14})
	do("keyframe_add", m{"clip": "title", "param": "x", "at": "0", "value": -60})
	do("keyframe_add", m{"clip": "title", "param": "x", "at": "269f", "value": 60})
	for i := range 6 {
		do("caption_add", m{"start": fmt.Sprintf("%df", 3+i*45), "end": fmt.Sprintf("%df", 40+i*45), "text": fmt.Sprint("cue ", i)})
	}
	if _, err := eng.Apply(context.Background(), "", calls, false); err != nil {
		t.Fatal(err)
	}
	return eng, dir
}

func TestDividedRendersAreIdentical(t *testing.T) {
	eng, dir := busy(t)
	a, b := render.SetLimits(1000, 1000)
	defer render.SetLimits(a, b)
	for i, r := range [][2]string{{"", ""}, {"50f", "211f"}} {
		if i == 1 {
			c, _ := engine.NewCall("audio_normalize", map[string]any{"targetLufs": -20})
			bus, _ := engine.NewCall("bus_add", map[string]any{"id": "voices", "tracks": []string{"A1"}, "gainDb": -2})
			comp, _ := engine.NewCall("bus_effect_add", map[string]any{"bus": "voices", "type": "compressor", "params": map[string]any{"thresholdDb": -24, "ratio": 6}})
			if _, err := eng.Apply(context.Background(), "", []engine.Call{c, bus, comp}, false); err != nil {
				t.Fatal(err)
			}
		}
		var frames, sound [][]byte
		for _, n := range [][2]int{{1000, 1000}, {3, 2}, {5, 7}} {
			render.SetLimits(n[0], n[1])
			req := engine.RenderRequest{From: r[0], To: r[1], Output: render.Output{Path: filepath.Join(dir, "o.mkv"), Preset: "lossless", Overwrite: true}}
			plan, out, err := eng.Prepare(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			cmds, err := render.Commands(eng.Tools, plan, out)
			if err != nil || n[0] < 1000 && len(cmds) < 6 {
				t.Fatalf("%d commands, %v", len(cmds), err)
			}
			res, err := render.Run(context.Background(), eng.Tools, plan, out, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(ffmpeg(t, dir, "-i", res.Path, "-map", "0:v", "-pix_fmt", "gray", "-f", "rawvideo", "-")) / (160 * 90); int64(got) != plan.Frames {
				t.Errorf("%d frames, want %d", got, plan.Frames)
			}
			frames = append(frames, ffmpeg(t, dir, "-i", res.Path, "-map", "0:v", "-f", "framemd5", "-"))
			sound = append(sound, ffmpeg(t, dir, "-i", res.Path, "-map", "0:a", "-f", "f32le", "-"))
		}
		for k := 1; k < len(frames); k++ {
			if !bytes.Equal(frames[0], frames[k]) {
				x, y := strings.Split(string(frames[0]), "\n"), strings.Split(string(frames[k]), "\n")
				for j := range min(len(x), len(y)) {
					if x[j] != y[j] {
						t.Errorf("range %v, limits %d: first difference: %s | %s", r, k, x[j], y[j])
						break
					}
				}
			}
			if len(sound[0]) != len(sound[k]) {
				t.Fatalf("range %v: %d and %d bytes of sound", r, len(sound[0]), len(sound[k]))
			}
			worst := 0.0
			for j := 0; j < len(sound[0]); j += 4 {
				x := math.Float32frombits(binary.LittleEndian.Uint32(sound[0][j:]))
				y := math.Float32frombits(binary.LittleEndian.Uint32(sound[k][j:]))
				worst = max(worst, math.Abs(float64(x-y)))
			}
			if worst > 1e-4 { // -80 dBFS; both ways are rounded for FLAC
				t.Errorf("range %v, limits %d: sound differs by %g", r, k, worst)
			}
		}
	}
}

func TestDividedRenderFailures(t *testing.T) {
	eng, dir := busy(t)
	a, b := render.SetLimits(3, 1000)
	defer render.SetLimits(a, b)
	out := render.Output{Path: filepath.Join(dir, "o.mp4")}
	plan, out, err := eng.Prepare(context.Background(), engine.RenderRequest{Output: out})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, err = render.Run(ctx, eng.Tools, plan, out, func(p render.Progress) { cancel() })
	if errs.From(err).Code != errs.Canceled {
		t.Errorf("canceled: %v", err)
	}
	// The source disappears after the checks: the error is that of the stretch.
	if err := os.Remove(filepath.Join(dir, "a.mkv")); err != nil {
		t.Fatal(err)
	}
	plan.Audio = nil
	if _, err = render.Run(context.Background(), eng.Tools, plan, out, nil); errs.From(err).Code != errs.Render || !strings.Contains(strings.Join(errs.From(err).Details, " "), "No such file") {
		t.Errorf("missing source: %v %v", err, errs.From(err).Details)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if n := f.Name(); n != "montago.json" && n != ".montago" {
			t.Errorf("left behind: %s", n)
		}
	}
}
