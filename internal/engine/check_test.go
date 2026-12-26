package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func (r *rig) check(q CheckRequest) (*CheckReport, map[string]Finding) {
	r.t.Helper()
	v, err := r.eng.Check(context.Background(), q)
	if err != nil {
		r.t.Fatal(err)
	}
	m := map[string]Finding{}
	for _, f := range v.Findings {
		m[f.Code] = f
	}
	return v, m
}

func TestCheckPassesGoodEdits(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=6", "-f", "lavfi", "-i", "sine=d=6", "-c:v", "ffv1", "ok.mkv")
	r.do("media_import", MediaImportArgs{Paths: []string{"ok.mkv"}})
	for _, typ := range []string{"video", "video", "audio"} {
		r.do("track_add", TrackAddArgs{Type: typ})
	}
	r.do("title_add", TitleAddArgs{Text: "Opening", Track: "V1", At: "0", Duration: "1s", ID: "card"})
	r.do("clip_add", ClipAddArgs{Asset: "ok.mkv", Track: "V1", AudioTrack: "A1", ID: "a", Duration: "5s"})
	r.do("effect_add", EffectAddArgs{Clip: "a", Type: "fade", Params: map[string]any{"inFrames": 10}})
	// A title that slides in from outside ends up inside.
	r.do("title_add", TitleAddArgs{Text: "Name", Track: "V2", At: "2s", Duration: "2s", ID: "slide"})
	r.do("keyframe_add", KeyframeAddArgs{Clip: "slide", Param: "x", At: "0", Value: -300})
	r.do("keyframe_add", KeyframeAddArgs{Clip: "slide", Param: "x", At: "15f", Value: 0})
	r.do("caption_add", CaptionAddArgs{Start: "2s", End: "4s", Text: "Easy to read."})
	v, m := r.check(CheckRequest{})
	if !v.Passed || v.Warnings != 0 || v.Frames != 180 || m["title_on_black"].Clips == nil || v.Loudness == nil {
		b, _ := json.MarshalIndent(v, "", " ")
		t.Errorf("%s", b)
	}
	out := r.render("", "")
	if v, _ := r.check(CheckRequest{File: out}); !v.Passed || v.Warnings != 0 {
		t.Errorf("export: %+v", v.Findings)
	}
}

func TestCheckFindsDefects(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=10", "-f", "lavfi", "-i", "aevalsrc='sin(2*PI*440*t)*lt(t,5)':s=48000:d=10", "-c:v", "ffv1", "a.mkv")
	r.color("still.mkv", "gray", 3)
	r.do("media_import", MediaImportArgs{Paths: []string{"a.mkv", "still.mkv"}})
	for _, typ := range []string{"video", "video", "video", "audio"} {
		r.do("track_add", TrackAddArgs{Type: typ})
	}
	r.do("clip_add", ClipAddArgs{Asset: "a.mkv", Track: "V1", AudioTrack: "A1", ID: "a", Out: "3s"})
	r.do("clip_add", ClipAddArgs{Asset: "a.mkv", Track: "V1", AudioTrack: "A1", ID: "b", In: "3s", Out: "6s", At: "91f"}) // one black frame
	r.do("clip_slip", ClipByArgs{Clip: "b", By: "3f", Unlinked: true})
	r.do("clip_add", ClipAddArgs{Asset: "still.mkv", Track: "V1", ID: "dead"})
	r.do("audio_master_gain", MasterGainArgs{GainDb: 6})
	size := func(n float64) StyleArgs { return StyleArgs{Size: &n} }
	at := func(n float64) *float64 { return &n }
	r.do("title_add", TitleAddArgs{Text: "Over the edge", Track: "V2", At: "0", Duration: "1s", ID: "cut", X: at(130)})
	r.do("title_add", TitleAddArgs{Text: "gone", Track: "V2", At: "1s", Duration: "1s", ID: "gone", X: at(900)})
	r.do("title_add", TitleAddArgs{Text: "At the edge", Track: "V3", At: "1s", Duration: "1s", ID: "unsafe", Y: at(-80)})
	r.do("title_add", TitleAddArgs{Text: "small", Track: "V2", At: "85f", Duration: "20f", ID: "small", StyleArgs: size(4)}) // over the black frame
	r.do("title_add", TitleAddArgs{Text: "Low", Track: "V2", At: "4s", Duration: "2s", ID: "low", Y: at(74)})
	r.do("caption_add", CaptionAddArgs{Start: "4s", End: "5s", Text: "Far too many words to be read by anyone in just one second"})
	v, m := r.check(CheckRequest{})
	for code, want := range map[string]struct {
		severity, id string
		start        int64
	}{"text_cut_off": {"error", "cut", 0}, "text_not_visible": {"error", "gone", 30}, "clipping": {"error", "", -1}, "text_outside_safe_area": {"warning", "unsafe", 30},
		"text_too_small": {"warning", "small", 85}, "text_overlap": {"warning", "low", 120}, "caption_too_fast": {"warning", "cue_001", 120},
		"out_of_sync": {"warning", "b", 91}, "gap": {"warning", "", 90}, "frozen": {"warning", "dead", 181}, "silence": {"warning", "", -2}} {
		f, ok := m[code]
		if !ok || f.Severity != want.severity || want.id != "" && !slices.Contains(append(f.Clips, f.Cues...), want.id) || want.start >= 0 && (f.Start == nil || *f.Start != want.start) {
			t.Errorf("%s: %+v", code, f)
		}
	}
	if v.Passed || v.Errors != 3 {
		t.Errorf("%d errors", v.Errors)
	}
	if t.Failed() {
		b, _ := json.MarshalIndent(v, "", " ")
		t.Logf("%s", b)
	}
	// Positions are those of the timeline when only a part is checked.
	if _, m := r.check(CheckRequest{From: "80f", To: "100f"}); m["gap"].Start == nil || *m["gap"].Start != 90 {
		t.Errorf("range: %+v", m["gap"])
	}
	// An export of a part is not an export of the sequence.
	if _, m := r.check(CheckRequest{File: r.render("0", "2s")}); m["duration_mismatch"].Severity != "error" {
		t.Error("an incomplete export passed")
	}
	if err := os.Remove(filepath.Join(r.dir, "still.mkv")); err != nil {
		t.Fatal(err)
	}
	if v, m := r.check(CheckRequest{}); v.Passed || !slices.Equal(m["media_unusable"].Clips, []string{"dead"}) {
		t.Errorf("missing media: %+v", v.Findings)
	}
}
