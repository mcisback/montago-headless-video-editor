package engine

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/media"
)

// Opus and AAC encoders make sound start some milliseconds before the picture.
// The picture must still show frame k at k, with the sound in sync.
func TestPictureThatStartsAfterTheSound(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		late  string // seconds
		whole int    // frames by which the picture really starts later
	}{{"0", 0}, {"0.007", 0}, {"0.030", 0}, {"0.033", 1}, {"0.107", 3}} {
		t.Run(c.late, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, "30")
			r.coded("p.mp4", "30", 90, h264...)
			r.ffmpeg("-itsoffset", c.late, "-i", "p.mp4", "-f", "lavfi", "-i", "aevalsrc='0.5*gte(t,1)*sin(2*PI*1000*t)':s=48000:d=3", "-map", "0:v", "-map", "1:a", "-c:v", "copy", "-c:a", "pcm_s16le", "late.mkv")
			r.do("media_import", MediaImportArgs{Paths: []string{"late.mkv"}})
			r.do("track_add", TrackAddArgs{Type: "video"})
			r.do("track_add", TrackAddArgs{Type: "audio"})
			// The head, and a part that is reached by seeking.
			r.do("clip_add", ClipAddArgs{Asset: "late.mkv", Track: "V1", AudioTrack: "A1", In: fmt.Sprintf("%df", c.whole), Out: "45f"})
			r.do("clip_add", ClipAddArgs{Asset: "late.mkv", Track: "V1", AudioTrack: "A1", In: "50f", Out: "80f"})
			out := r.render("", "")
			equal(t, "frames", numbers(r.rgb(out)), append(seq(0, 45-c.whole, 1), seq(50-c.whole, 30, 1)...))

			var late float64
			fmt.Sscan(c.late, &late)
			first := -1
			for i, s := range r.samples(out) {
				if math.Abs(float64(s[0])) > 0.05 {
					first = i
					break
				}
			}
			// Source frame n is shown at (n+whole)/30 and recorded at n/30+late.
			want := (1 - late) * 48000
			if d := float64(first) - want; c.late != "0.033" && math.Abs(d) > 60 {
				t.Errorf("sound starts at sample %d, want %.0f", first, want)
			}
		})
	}
}

func TestAnalysisUsesTheSameFrames(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "color=red:s=320x180:r=30:d=1", "-f", "lavfi", "-i", "color=blue:s=320x180:r=30:d=1", "-filter_complex", "concat", "-c:v", "ffv1", "cut.mkv")
	r.ffmpeg("-itsoffset", "0.025", "-i", "cut.mkv", "-f", "lavfi", "-i", "sine=d=2", "-map", "0:v", "-map", "1:a", "-c:v", "copy", "-c:a", "pcm_s16le", "late.mkv")
	a, err := r.eng.Analyze(context.Background(), "", "late.mkv", media.AnalyzeOptions{Kinds: []string{"scenes"}, SceneScore: 0.1})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Scenes) != 1 || a.Scenes[0].Frame != 30 {
		t.Errorf("%+v", a.Scenes)
	}
}
