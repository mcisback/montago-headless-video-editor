package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type result struct {
	OK   bool `json:"ok"`
	Data json.RawMessage
	Err  struct{ Code, Message, Hint string } `json:"error"`
}

func runIn(t *testing.T, dir, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(context.Background(), append([]string{"-C", dir}, args...), strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func ok(t *testing.T, dir string, args ...string) json.RawMessage {
	t.Helper()
	code, out, errs := runIn(t, dir, "", append(args, "--json")...)
	var r result
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v: stdout is not one JSON document: %v\n%s%s", args, err, out, errs)
	}
	if code != 0 || !r.OK {
		t.Fatalf("%v: exit %d %+v", args, code, r.Err)
	}
	return r.Data
}

func fails(t *testing.T, dir string, exit int, code string, args ...string) {
	t.Helper()
	got, out, _ := runIn(t, dir, "", append(args, "--json")...)
	var r result
	json.Unmarshal([]byte(out), &r)
	if got != exit || r.OK || r.Err.Code != code {
		t.Errorf("%v: exit %d, %s; want %d, %s", args, got, out, exit, code)
	}
}

func footage(t *testing.T, dir, name string, seconds string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("ffmpeg not installed")
	}
	b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d="+seconds, "-f", "lavfi", "-i", "sine=d="+seconds,
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", filepath.Join(dir, name)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, b)
	}
}

// TestSpecificationWorkflow follows the command sequence in the specification.
func TestSpecificationWorkflow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	footage(t, dir, "footage.mp4", "20")
	ok(t, dir, "project", "init", "demo", "--resolution", "320x180", "--fps", "30")
	ok(t, dir, "media", "import", "footage.mp4")
	ok(t, dir, "media", "inspect", "footage.mp4")
	ok(t, dir, "timeline", "create", "main")
	ok(t, dir, "track", "add", "--type", "video")
	ok(t, dir, "track", "add", "--type", "audio")
	ok(t, dir, "clip", "add", "footage.mp4", "--track", "V1", "--at", "0s")
	ok(t, dir, "clip", "trim", "clip_001", "--in", "2s", "--out", "15s")
	ok(t, dir, "clip", "split", "clip_001", "--at", "5s")
	ok(t, dir, "clip", "move", "clip_001", "--at", "10s", "--ripple")
	ok(t, dir, "effect", "add", "clip_001", "color-correction", "--params", `{"exposure":0.5,"saturation":1.2}`)
	ok(t, dir, "keyframe", "add", "clip_001", "opacity", "--at", "0s", "--value", "0")
	ok(t, dir, "keyframe", "add", "clip_001", "opacity", "--at", "1s", "--value", "1")
	os.WriteFile(filepath.Join(dir, "subtitles.srt"), []byte("1\n00:00:12,500 --> 00:00:13,500\nHello <i>there</i>\n"), 0o644)
	ok(t, dir, "caption", "import", "subtitles.srt")
	ok(t, dir, "caption", "export", "--output", "out.vtt")
	ok(t, dir, "transition", "add", "clip_001", "clip_002", "--type", "dissolve", "--duration", "500ms")
	ok(t, dir, "audio", "normalize", "--target-lufs", "-14")
	ok(t, dir, "clip", "add", "footage.mp4", "--track", "A1", "--at", "10s", "--duration", "5s")
	ok(t, dir, "project", "validate")
	ok(t, dir, "render", "plan")
	ok(t, dir, "render", "scope", "--at", "1s", "--kind", "histogram", "--output", "scope.png")
	fails(t, dir, 5, "conflict", "render", "scope", "--output", "scope.png")
	var v struct {
		Frames int64 `json:"durationFrames"`
		Tracks []struct {
			Clips []struct{ StartFrames, EndFrames int64 }
		}
	}
	json.Unmarshal(ok(t, dir, "timeline", "inspect"), &v)
	if v.Frames != 23*30 || v.Tracks[0].Clips[0].StartFrames != 300 || v.Tracks[0].Clips[1].StartFrames != 390 {
		t.Fatalf("timeline %+v", v)
	}
	var r struct {
		Frames int64
		Media  struct {
			Duration struct{ Num, Den float64 }
			Video    struct{ Width, Height int }
			Audio    *struct{}
		}
	}
	json.Unmarshal(ok(t, dir, "render", "--output", "final.mp4", "--preset", "youtube-1080p", "--from", "12s", "--to", "14s"), &r)
	if r.Media.Video.Width != 1920 || r.Media.Video.Height != 1080 || r.Media.Audio == nil || r.Media.Duration.Num/r.Media.Duration.Den != 2 {
		t.Fatalf("output %+v", r)
	}
	fails(t, dir, 5, "conflict", "render", "--output", "final.mp4")
	fails(t, dir, 5, "conflict", "render", "--output", "footage.mp4", "--overwrite")

	ok(t, dir, "timeline", "contact-sheet", "--shots", "--output", "sheet.jpg")
	ok(t, dir, "media", "contact-sheet", "footage.mp4", "--at", "1s,2s", "--frames-dir", "frames", "--output", "source.png")
	if _, err := os.Stat(filepath.Join(dir, "frames", "frame_000060.png")); err != nil {
		t.Error(err)
	}
	fails(t, dir, 5, "conflict", "timeline", "contact-sheet", "--output", "sheet.jpg")
	fails(t, dir, 4, "not_found", "timeline", "transcript")
	var report struct{ Findings []struct{ Code string } }
	json.Unmarshal(ok(t, dir, "render", "check"), &report)
	if len(report.Findings) == 0 || report.Findings[0].Code != "gap" { // the first ten seconds
		t.Errorf("check: %+v", report)
	}
	ok(t, dir, "timeline", "remove-ranges", "0-10s", "--dry-run")
	ok(t, dir, "timeline", "remove-ranges", "0-5s", "5s-10s", "--keep-tracks", "A1")
	json.Unmarshal(ok(t, dir, "timeline", "inspect"), &v)
	if v.Tracks[0].Clips[0].StartFrames != 0 {
		t.Errorf("after removing the gap: %+v", v)
	}

	// The parts of the specified workflow that are not built say so.
	fails(t, dir, 8, "unsupported", "media", "proxy", "footage.mp4")
	fails(t, dir, 8, "unsupported", "ai", "tts", "generate", "--provider", "elevenlabs")
}

func TestErrorsAndDryRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fails(t, dir, 4, "not_found", "project", "inspect")
	if _, err := os.Stat(filepath.Join(dir, ".montago")); err == nil {
		t.Error("a failed command left state behind")
	}
	ok(t, dir, "project", "init", "demo")
	fails(t, dir, 5, "conflict", "project", "init", "demo")
	fails(t, dir, 2, "usage", "clip", "frobnicate")
	fails(t, dir, 2, "usage", "clip", "trim")
	fails(t, dir, 2, "usage", "clip", "trim", "x", "--bogus")
	fails(t, dir, 2, "usage", "track", "add")
	fails(t, dir, 2, "usage", "render", "--outptu", "x.mp4")
	fails(t, dir, 4, "not_found", "clip", "trim", "clip_001", "--in", "1s")
	before, _ := os.ReadFile(filepath.Join(dir, "montago.json"))
	ok(t, dir, "track", "add", "--type", "video", "--dry-run")
	after, _ := os.ReadFile(filepath.Join(dir, "montago.json"))
	if !bytes.Equal(before, after) {
		t.Error("dry run changed the project")
	}
	// A failing transaction changes nothing.
	code, _, _ := runIn(t, dir, `[{"op":"track_add","args":{"type":"video"}},{"op":"track_add","args":{"type":"smell"}}]`, "transaction", "apply", "-")
	after, _ = os.ReadFile(filepath.Join(dir, "montago.json"))
	if code != 2 || !bytes.Equal(before, after) {
		t.Errorf("exit %d, changed %v", code, !bytes.Equal(before, after))
	}
	ok(t, dir, "track", "add", "--type", "video")
	ok(t, dir, "project", "undo")
	after, _ = os.ReadFile(filepath.Join(dir, "montago.json"))
	if !bytes.Equal(before, after) {
		t.Error("undo did not restore the file")
	}
	fails(t, dir, 5, "conflict", "project", "undo")
	ok(t, dir, "project", "redo")
}

func TestEveryOperationHasACommand(t *testing.T) {
	a := &app{}
	a.root() // panics on an unknown operation or unsupported field type
}
