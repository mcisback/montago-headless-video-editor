package timeline

import (
	"slices"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
)

func TestSpans(t *testing.T) {
	if got := Union([]Span{{5, 9}, {0, 3}, {3, 4}, {8, 12}, {7, 7}}); !slices.Equal(got, []Span{{0, 4}, {5, 12}}) {
		t.Error(got)
	}
	if got := Subtract([]Span{{0, 10}, {20, 30}}, []Span{{-5, 2}, {4, 6}, {9, 25}}); !slices.Equal(got, []Span{{2, 4}, {6, 9}, {25, 30}}) {
		t.Error(got)
	}
}

func TestFrameOf(t *testing.T) {
	fps := rational.Rational{Num: 30, Den: 1}
	c := &project.Clip{TimelineStartFrames: 100, SourceInFrames: 60, DurationFrames: 30, Speed: &rational.Rational{Num: 2, Den: 1}}
	// 3 s is source frame 90, 30 after the in point, which takes 15 at double speed.
	if got := FrameOf(c, 3, fps); got.Cmp(rational.Int(115)) != 0 {
		t.Error(got)
	}
}

func TestRemoveRangesMovesEverythingTogether(t *testing.T) {
	e, v := three(t) // clips of 50 frames at 0, 50 and 100, with linked sound
	s := e.P.Sequences[0]
	still := &project.Text{Content: "x"}
	must(e.AddTitle("still", "", "V2", still, ptr(10), 60, ""))(t)
	must(e.AddTitle("moving", "", "V2", still, ptr(70), 60, ""))(t)
	_, _, m := e.P.FindClip("moving")
	m.Effects = []*project.Effect{{ID: "fx", Type: "transform", Keyframes: map[string][]*effects.Keyframe{"x": {{Frame: 0, Value: 0}, {Frame: 50, Value: 9}}}}}
	s.Captions = []*project.CaptionTrack{{ID: "c", Cues: []*project.Cue{{ID: "a", StartFrames: 10, EndFrames: 30}, {ID: "b", StartFrames: 21, EndFrames: 29}, {ID: "d", StartFrames: 120, EndFrames: 130}}}}
	s.Markers = []*project.Marker{{ID: "m1", Frame: 25}, {ID: "m2", Frame: 110}}

	got := must(e.RemoveRanges("", []Span{{80, 90}, {20, 30}, {145, 999}}, nil))(t)
	if !slices.Equal(got, []Span{{20, 30}, {80, 90}, {145, 150}}) {
		t.Fatal(got)
	}
	want := []int64{0, 20, 100, 20, 40, 130, 40, 70, 100, 70, 80, 140, 80, 125, 100}
	check(t, "video", starts(v), want...)
	check(t, "audio", starts(s.Track("A1")), want...)
	// The unanimated title is shortened, the animated one keeps its motion in place.
	check(t, "titles", starts(s.Track("V2")), 10, 60, 0, 60, 70, 0, 70, 110, 0)
	if k := s.Track("V2").Clips[2].Effects[0].Keyframes["x"]; k[0].Frame != -20 || k[1].Frame != 30 {
		t.Errorf("animation at %d and %d", k[0].Frame, k[1].Frame)
	}
	if q := s.Captions[0].Cues; len(q) != 2 || *q[0] != (project.Cue{ID: "a", StartFrames: 10, EndFrames: 20}) || q[1].StartFrames != 100 {
		t.Errorf("cues %+v %+v", q[0], q[1])
	}
	if s.Markers[0].Frame != 20 || s.Markers[1].Frame != 90 {
		t.Errorf("markers %+v %+v", s.Markers[0], s.Markers[1])
	}
	for i, c := range v.Clips { // each picture stays linked to its own sound only
		if a := s.Track("A1").Clips[i]; c.LinkID == "" || a.LinkID != c.LinkID || i > 0 && v.Clips[i-1].LinkID == c.LinkID {
			t.Errorf("clip %d: links %q %q", i, c.LinkID, a.LinkID)
		}
	}
	if err := e.P.Validate(); err != nil {
		t.Error(err)
	}
}

// A sound that starts before its picture keeps its partner when cut before it.
func TestRemoveRangesKeepsSplitEditsLinked(t *testing.T) {
	e := fixture()
	must(e.AddClip(NewClip{AssetID: "av", Track: "V1", AudioTrack: "A1", In: 100, Duration: 50, At: 50}))(t)
	must(e.TrimClip("clip_002", ptr(70), nil, false, true))(t)
	must(e.RemoveRanges("", []Span{{30, 40}}, nil))(t)
	s := e.P.Sequences[0]
	check(t, "sound", starts(s.Track("A1")), 20, 30, 70, 30, 90, 90)
	if a, v := s.Track("A1").Clips[1], s.Track("V1").Clips[0]; a.LinkID != v.LinkID || v.LinkID == s.Track("A1").Clips[0].LinkID {
		t.Error("the picture is not linked to the sound beside it")
	}
}

func TestRemoveRangesKeepAndLock(t *testing.T) {
	e, v := three(t)
	e.P.Sequences[0].Track("A1").Locked = true
	if _, err := e.RemoveRanges("", []Span{{0, 10}}, nil); err == nil {
		t.Error("cut a locked track")
	}
	must(e.RemoveRanges("", []Span{{0, 10}}, []string{"A1"}))(t)
	if v.Clips[0].DurationFrames != 40 || e.P.Sequences[0].Track("A1").Clips[0].DurationFrames != 50 {
		t.Error("keep was ignored")
	}
	for _, x := range [][]Span{{{10, 10}}, {{500, 600}}} {
		if _, err := e.RemoveRanges("", x, []string{"A1"}); err == nil {
			t.Errorf("%v removed nothing without an error", x)
		}
	}
}
