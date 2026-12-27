package engine

import (
	"math"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// busRig has a tone on each of three audio tracks.
func busRig(t *testing.T) *rig {
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.2*sin(2*PI*440*t)':s=48000:d=4", "-c:a", "pcm_f32le", "a.wav")
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.2*sin(2*PI*660*t)*(0.3+0.7*gt(mod(t,1),0.5))':s=48000:d=4", "-c:a", "pcm_f32le", "b.wav")
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.1*sin(2*PI*880*t)':s=48000:d=4", "-c:a", "pcm_f32le", "c.wav")
	r.do("media_import", MediaImportArgs{Paths: []string{"a.wav", "b.wav", "c.wav"}})
	for i, name := range []string{"a.wav", "b.wav", "c.wav"} {
		r.do("track_add", TrackAddArgs{Type: "audio"})
		track := []string{"A1", "A2", "A3"}[i]
		r.do("clip_add", ClipAddArgs{Asset: name, Track: track, Out: "2s"})
		r.do("clip_add", ClipAddArgs{Asset: name, Track: track, In: "2s"})
	}
	return r
}

// apart is the largest difference between two sounds.
func apart(t *testing.T, a, b [][2]float32) float64 {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("%d samples and %d", len(a), len(b))
	}
	var worst float64
	for i := range a {
		for ch := range 2 {
			worst = max(worst, math.Abs(float64(a[i][ch]-b[i][ch])))
		}
	}
	return worst
}

func TestBus(t *testing.T) {
	t.Parallel()
	r := busRig(t)
	mix := func(from, to string) [][2]float32 { t.Helper(); return r.samples(r.render(from, to)) }
	plain := mix("", "")

	r.do("bus_add", BusAddArgs{ID: "voices", Tracks: []string{"A1", "A2"}})
	if d := apart(t, plain, mix("", "")); d > 1e-4 {
		t.Errorf("a bus without processing changed the mix by %f", d)
	}

	// Gain and mute reach the tracks of the bus and no other.
	quiet, on, off := -96.0, true, false
	r.do("bus_update", BusUpdateArgs{Bus: "voices", Muted: &on})
	near(t, "muted", rms(mix("", ""), 0), 0.1/math.Sqrt2, 0.001)
	r.do("bus_update", BusUpdateArgs{Bus: "voices", Muted: &off, GainDb: &quiet})
	near(t, "lowered", rms(mix("", ""), 0), 0.1/math.Sqrt2, 0.001)
	zero := 0.0
	r.do("bus_update", BusUpdateArgs{Bus: "voices", GainDb: &zero})

	// The compressor hears the sum: neither track alone reaches its threshold.
	r.do("track_update", TrackUpdateArgs{Track: "A3", Muted: &on})
	r.do("bus_effect_add", BusEffectAddArgs{Bus: "voices", ID: "comp", Type: "compressor", Params: map[string]any{"thresholdDb": -12.0, "ratio": 20.0, "releaseMs": 300.0}})
	pressed := mix("", "")
	if d := apart(t, plain, pressed); d < 0.02 {
		t.Errorf("the compressor changed the sum by only %f", d)
	}
	// A part sounds as it does in the whole, although its first clips begin before it.
	part := mix("65f", "90f")
	if d := apart(t, pressed[65*1600:90*1600], part); d > 0.003 {
		t.Errorf("a partial render differs by %f", d)
	}

	r.do("effect_update", EffectUpdateArgs{Effect: "comp", Params: map[string]any{"ratio": 1.0}})
	r.do("effect_remove", EffectArgs{"comp"})
	r.do("track_update", TrackUpdateArgs{Track: "A3", Muted: &off})
	r.do("bus_remove", BusArgs{Bus: "voices"})
	if d := apart(t, plain, mix("", "")); d > 1e-4 {
		t.Errorf("after removing the bus the mix differs by %f", d)
	}
}

func TestBusRefusals(t *testing.T) {
	t.Parallel()
	r := busRig(t)
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("bus_add", BusAddArgs{ID: "music", Tracks: []string{"A1"}})
	music, none := "music", "nope"
	r.fails(errs.Usage, "bus_add", BusAddArgs{})
	r.fails(errs.NotFound, "bus_add", BusAddArgs{Tracks: []string{"V1"}})
	r.fails(errs.Validation, "bus_add", BusAddArgs{ID: "music", Tracks: []string{"A2"}})
	r.fails(errs.NotFound, "track_update", TrackUpdateArgs{Track: "A2", Bus: &none})
	r.fails(errs.Usage, "track_update", TrackUpdateArgs{Track: "V1", Bus: &music})
	r.fails(errs.NotFound, "bus_update", BusUpdateArgs{Bus: "nope"})
	for _, typ := range []string{"duck", "audio-fade", "blur", "nope"} {
		r.fails(errs.Validation, "bus_effect_add", BusEffectAddArgs{Bus: "music", Type: typ})
	}
	r.fails(errs.Validation, "bus_effect_add", BusEffectAddArgs{Bus: "music", Type: "pan", Params: map[string]any{"position": 7.0}})
	// Names are free in another sequence.
	r.do("sequence_create", SequenceCreateArgs{ID: "short"})
	r.do("track_add", TrackAddArgs{Type: "audio", Sequence: "short"})
	r.do("bus_add", BusAddArgs{ID: "music", Tracks: []string{"A1"}, Sequence: "short"})
	// A bus leaves its tracks when they move.
	empty := ""
	r.do("track_update", TrackUpdateArgs{Track: "A1", Bus: &empty})
	v, err := r.eng.Timeline("", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Buses) != 1 || v.Tracks[0].Bus != "" {
		t.Errorf("buses %v, track %+v", v.Buses, v.Tracks[0])
	}
}
