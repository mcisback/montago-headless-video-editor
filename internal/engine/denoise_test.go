package engine

import (
	"math"
	"testing"
)

func TestDenoiseKeepsTime(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.8*between(n,24000,24003)+0.0005*sin(2*PI*300*t)':s=48000:d=1", "-c:a", "pcm_f32le", "click.wav")
	r.do("media_import", MediaImportArgs{Paths: []string{"click.wav"}})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "click.wav", Track: "A1", ID: "c"})
	r.do("effect_add", EffectAddArgs{Clip: "c", Type: "denoise"})
	s := r.samples(r.render("", ""))
	at := 0
	for i := range s {
		if math.Abs(float64(s[i][0])) > math.Abs(float64(s[at][0])) {
			at = i
		}
	}
	if len(s) != 48000 || at < 23998 || at > 24005 {
		t.Errorf("%d samples, click at %d, want 24000", len(s), at)
	}
}
