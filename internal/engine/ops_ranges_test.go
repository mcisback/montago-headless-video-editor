package engine

import (
	"math"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

func TestRemoveRangesRendersTheRest(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.talk()
	r.do("timeline_remove_ranges", RemoveRangesArgs{Ranges: []string{"10f-40f", "2s-3s"}})
	want := append(append(seq(0, 10, 1), seq(40, 20, 1)...), seq(90, 90, 1)...)
	out := r.render("", "")
	equal(t, "frames", numbers(r.rgb(out)), want)
	// The first tone began at frame 30; frames 40 to 60 of it are left, at 10 to 30.
	s := r.samples(out)
	loud := func(frame int) bool {
		sum := 0.0
		for _, v := range s[frame*1600 : (frame+1)*1600] {
			sum += math.Abs(float64(v[0]))
		}
		return sum/1600 > 0.05
	}
	for f, on := range map[int]bool{8: false, 11: true, 28: true, 31: false, 58: false, 61: true, 88: true, 91: false} {
		if loud(f) != on {
			t.Errorf("frame %d: sound %v", f, !on)
		}
	}
	r.fails(errs.Usage, "timeline_remove_ranges", RemoveRangesArgs{Ranges: []string{"3s"}})
	r.fails(errs.Usage, "timeline_remove_ranges", RemoveRangesArgs{Ranges: []string{"3s-2s"}})
	r.fails(errs.NotFound, "timeline_remove_ranges", RemoveRangesArgs{Ranges: []string{"0-1s"}, KeepTracks: []string{"A9"}})
}

func TestRemoveSilence(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.talk()
	res := r.do("timeline_remove_silence", RemoveSilenceArgs{Margin: "5f"}).(RemovedResult)
	// Silent from 0 to 30, 60 to 120 and 150 to 180; five frames stay beside sound.
	want := [][2]int64{{0, 25}, {65, 115}, {155, 180}}
	if len(res.Removed) != 3 {
		t.Fatalf("%+v", res)
	}
	for i, x := range res.Removed {
		if d := max(x.Start-want[i][0], want[i][0]-x.Start, x.End-want[i][1], want[i][1]-x.End); d > 1 {
			t.Errorf("cut %d is %d-%d, want %v", i, x.Start, x.End, want[i])
		}
	}
	if res.Frames != 180-res.RemovedFrames {
		t.Errorf("%+v", res)
	}
	// Nothing is left to cut, which is not an error.
	if again := r.do("timeline_remove_silence", RemoveSilenceArgs{Margin: "5f"}).(RemovedResult); len(again.Removed) != 0 {
		t.Errorf("%+v", again)
	}
	// A time without any clip was not recorded, so it is not silence.
	r.do("clip_add", ClipAddArgs{Asset: "talk.mkv", Track: "V1", AudioTrack: "A1", At: "10s", In: "1s", Out: "2s"})
	if again := r.do("timeline_remove_silence", RemoveSilenceArgs{}).(RemovedResult); len(again.Removed) != 0 {
		t.Errorf("cut a gap: %+v", again)
	}
}
