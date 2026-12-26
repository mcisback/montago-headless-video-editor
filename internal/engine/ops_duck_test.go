package engine

import (
	"math"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

// ducks returns the duck effects by clip.
func (r *rig) ducks() map[string]*project.Effect {
	r.t.Helper()
	p, _, err := r.eng.Load("")
	if err != nil {
		r.t.Fatal(err)
	}
	out := map[string]*project.Effect{}
	for _, t := range p.Sequences[0].Tracks {
		for _, c := range t.Clips {
			for _, x := range c.Effects {
				if x.Type == "duck" {
					out[c.ID] = x
				}
			}
		}
	}
	return out
}

func TestDuckLowersMusicUnderTheVoice(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.talk() // sound from 1 to 2 s and 4 to 5 s of 6 s
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.1*sin(2*PI*1000*t)|0.1*sin(2*PI*1000*t)':s=48000:d=10", "-c:a", "pcm_f32le", "music.wav")
	r.do("media_import", MediaImportArgs{Paths: []string{"music.wav"}})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	// The clip starts within the first sound, in the middle of its source.
	r.do("clip_add", ClipAddArgs{Asset: "music.wav", Track: "A2", At: "1500ms", In: "2s", Duration: "4500ms", ID: "music"})
	r.do("effect_add", EffectAddArgs{Clip: "music", Type: "gain", Params: map[string]any{"db": -6.0}})
	res := r.do("audio_duck", AudioDuckArgs{Tracks: []string{"A2"}, Db: -20, Attack: "10f", Release: "20f"}).(AudioDuckResult)
	if len(res.Ranges) != 2 || len(res.Clips) != 1 {
		t.Fatalf("%+v", res)
	}
	for i, want := range [][2]int64{{30, 60}, {120, 150}} {
		if x := res.Ranges[i]; max(x.Start-want[0], want[0]-x.Start, x.End-want[1], want[1]-x.End) > 1 {
			t.Errorf("range %d is %d-%d, want %v", i, x.Start, x.End, want)
		}
	}
	// The same graph without the voice shows the level of the music alone.
	yes := true
	r.do("track_update", TrackUpdateArgs{Track: "A1", Muted: &yes})
	s := r.samples(r.render("", ""))
	tone := 0.0707107 * math.Pow(10, -6.0/20)
	level := func(from, to int) float64 { return 20 * math.Log10(rms(s[from*1600:to*1600], 0)/tone) }
	near(t, "under the first sound", level(46, 58), -20, 0.2)
	near(t, "halfway back", level(70, 71), -10, 0.8)
	near(t, "between the sounds", level(83, 108), 0, 0.1)
	near(t, "halfway down", level(115, 116), -10, 1.5)
	near(t, "under the second sound", level(122, 148), -20, 0.2)
	near(t, "afterwards", level(172, 180), 0, 0.1)

	// A part of the timeline has the same levels as the whole.
	part := r.samples(r.render("121f", "149f"))
	near(t, "partial render", rms(part, 0), rms(s[121*1600:149*1600], 0), 0.0005)

	// Pauses up to hold stay down, and repeating replaces.
	r.do("track_update", TrackUpdateArgs{Track: "A1", Muted: new(bool)})
	r.do("audio_duck", AudioDuckArgs{Tracks: []string{"A2"}, Hold: "3s"})
	if d := r.ducks(); len(d) != 1 || len(d["music"].Keyframes["db"]) != 4 || d["music"].Keyframes["db"][1].Value != -12 {
		t.Errorf("%+v", d["music"])
	}
	// Manual animation goes to gain, not to the effect that will be replaced.
	r.do("keyframe_add", KeyframeAddArgs{Clip: "music", Param: "db", At: "0", Value: -3})
	if d := r.ducks(); len(d["music"].Keyframes["db"]) != 4 {
		t.Error("a manual keyframe was added to the ducking")
	}
	r.do("audio_duck", AudioDuckArgs{Tracks: []string{"A2"}, Remove: true})
	if d := r.ducks(); len(d) != 0 {
		t.Errorf("%+v", d)
	}

	r.fails(errs.Usage, "audio_duck", AudioDuckArgs{})
	r.fails(errs.Usage, "audio_duck", AudioDuckArgs{Tracks: []string{"A2"}, Db: 3})
	r.fails(errs.Usage, "audio_duck", AudioDuckArgs{Tracks: []string{"A2"}, Voice: []string{"A2"}})
	r.fails(errs.NotFound, "audio_duck", AudioDuckArgs{Tracks: []string{"V1"}})
	r.do("track_update", TrackUpdateArgs{Track: "A2", Locked: &yes})
	r.fails(errs.Conflict, "audio_duck", AudioDuckArgs{Tracks: []string{"A2"}})
}

// Ranges that touch, very short ones and hundreds of them must render.
func TestDuckManyPhrases(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.3*sin(2*PI*440*t)*lt(mod(t\\,1)\\,0.5)':s=48000:d=300", "-c:a", "pcm_s16le", "voice.wav")
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.1*sin(2*PI*1000*t)':s=48000:d=300", "-c:a", "pcm_s16le", "music.wav")
	r.do("media_import", MediaImportArgs{Paths: []string{"voice.wav", "music.wav"}})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "voice.wav", Track: "A1"})
	r.do("clip_add", ClipAddArgs{Asset: "music.wav", Track: "A2"})
	// Going down and coming back fill each pause of 15 frames exactly.
	res := r.do("audio_duck", AudioDuckArgs{Tracks: []string{"A2"}, Attack: "7f", Release: "7f", Hold: "0f"}).(AudioDuckResult)
	if len(res.Ranges) != 300 {
		t.Fatalf("%d ranges", len(res.Ranges))
	}
	yes := true
	r.do("track_update", TrackUpdateArgs{Track: "A1", Muted: &yes})
	s := r.samples(r.render("290s", ""))
	down := rms(s[4*48000+4800:4*48000+19200], 0)
	near(t, "the 295th phrase", 20*math.Log10(down/0.0707107), -12, 0.3)
	if len(s) != 480000 {
		t.Errorf("%d samples", len(s))
	}
}
