package engine

import (
	"context"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
)

func TestLimiterHoldsTruePeaks(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	// The samples of this tone never meet its crests, which are 3 dB higher.
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.5*sin(2*PI*12000*t+PI/4)*(0.2+0.8*gt(mod(t,1),0.5))':s=48000:d=6", "-c:a", "pcm_f32le", "tone.wav")
	r.do("media_import", MediaImportArgs{Paths: []string{"tone.wav"}})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "tone.wav", Track: "A1"})
	peak := func() float64 {
		t.Helper()
		a, err := r.eng.Analyze(context.Background(), "", r.render("", ""), media.AnalyzeOptions{Kinds: []string{"loudness"}})
		if err != nil {
			t.Fatal(err)
		}
		return *a.Loudness.TruePeakDb
	}
	before := r.samples(r.render("", ""))
	r.do("audio_limit", AudioLimitArgs{})
	after := r.samples(r.render("", ""))
	if len(before) != len(after) {
		t.Fatalf("%d samples, then %d", len(before), len(after))
	}
	// Below the ceiling nothing changes, not even by a sample of delay.
	var worst float32
	for i := range before {
		if at := i % 24000; at < 2400 || at > 21600 {
			continue // the tone jumps here, which holds more than the sample rate can carry
		}
		worst = max(worst, before[i][0]-after[i][0], after[i][0]-before[i][0])
	}
	if worst > 0.001 {
		t.Errorf("a mix below the ceiling changed by %f", worst)
	}

	r.do("audio_master_gain", MasterGainArgs{GainDb: 9})
	near(t, "limited", peak(), -1, 0.2)
	low := -12.0
	r.do("audio_limit", AudioLimitArgs{PeakDb: &low})
	near(t, "a lower ceiling", peak(), -12, 0.2)
	target, ceiling := -5.0, -9.0
	r.do("audio_normalize", AudioNormalizeArgs{TargetLufs: &target, PeakDb: &ceiling})
	near(t, "the lower of two ceilings", peak(), -12, 0.2)
	r.do("audio_limit", AudioLimitArgs{Off: true})
	near(t, "normalization alone", peak(), -9, 0.2)

	high := 1.0
	r.fails(errs.Usage, "audio_limit", AudioLimitArgs{PeakDb: &high})
}
