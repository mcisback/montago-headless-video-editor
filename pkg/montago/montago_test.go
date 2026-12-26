package montago_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/pkg/montago"
)

func TestSDK(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("ffmpeg not installed")
	}
	dir, ctx := t.TempDir(), context.Background()
	src := filepath.Join(dir, "a.mp4")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=3", "-pix_fmt", "yuv420p", src).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	p, err := montago.NewProject(montago.ProjectOptions{Path: dir, Name: "Demo", Width: 320, Height: 180, FPS: montago.Rational{Num: 30, Den: 1}})
	if err != nil {
		t.Fatal(err)
	}
	assets, err := p.ImportMedia(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	track, err := p.AddTrack(ctx, montago.TrackAdd{Type: "video"})
	if err != nil {
		t.Fatal(err)
	}
	clips, err := p.AddClip(ctx, montago.ClipAdd{Asset: assets[0].ID, Track: track, Duration: "1s"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddEffect(ctx, montago.EffectAdd{Clip: clips[0].ID, Type: "blur"}); err != nil {
		t.Fatal(err)
	}
	if p, err = montago.Open(p.Path()); err != nil {
		t.Fatal(err)
	}
	var last montago.Progress
	r, err := p.Render(ctx, montago.RenderOptions{Output: montago.Output{Path: filepath.Join(dir, "out.mp4")}, OnProgress: func(x montago.Progress) { last = x }})
	if err != nil || r.Frames != 30 || last.Percent != 100 {
		t.Fatalf("%+v %+v %v", r, last, err)
	}
	var e *montago.Error
	if _, err := p.AddEffect(ctx, montago.EffectAdd{Clip: "nope", Type: "blur"}); !errors.As(err, &e) || e.Code != montago.ErrNotFound {
		t.Fatalf("%v", err)
	}
}
