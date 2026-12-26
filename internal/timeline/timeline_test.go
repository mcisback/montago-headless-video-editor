package timeline

import (
	"math/rand/v2"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
)

func fixture() *Editor {
	fps := rational.Rational{Num: 30, Den: 1}
	p := &project.Project{SchemaVersion: 1, Name: "t", Settings: project.Settings{Width: 64, Height: 64, FrameRate: fps, SampleRate: 48000},
		Assets: []*project.Asset{{ID: "av", Path: "av.mp4", Type: "video", Media: &project.MediaInfo{Format: "mp4", Duration: &rational.Rational{Num: 20, Den: 1},
			Video: &project.VideoStream{Codec: "h264", Width: 64, Height: 64}, Audio: &project.AudioStream{Codec: "aac", SampleRate: 48000, Channels: 2}}}}}
	e := &Editor{P: p}
	for _, t := range []string{"video", "video", "audio"} {
		if _, err := e.AddTrack("", t, "", ""); err != nil {
			panic(err)
		}
	}
	return e
}

func ptr(n int64) *int64 { return &n }

func starts(t *project.Track) (out []int64) {
	for _, c := range t.Clips {
		out = append(out, c.TimelineStartFrames, c.End(), c.SourceInFrames)
	}
	return
}

func check(t *testing.T, what string, got []int64, want ...int64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: %v, want %v", what, got, want)
		}
	}
}

func must[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func three(t *testing.T) (*Editor, *project.Track) {
	e := fixture()
	for range 3 {
		must(e.AddClip(NewClip{AssetID: "av", Track: "V1", AudioTrack: "A1", In: 100, Duration: 50, End: true}))(t)
	}
	return e, e.P.Sequences[0].Track("V1")
}

func TestTrimSemantics(t *testing.T) {
	e, v := three(t)
	must(e.TrimClip("clip_003", ptr(110), ptr(140), false, false))(t)
	check(t, "trim leaves gaps", starts(v), 0, 50, 100, 60, 90, 110, 100, 150, 100)
	check(t, "audio follows", starts(e.P.Sequences[0].Track("A1")), 0, 50, 100, 60, 90, 110, 100, 150, 100)
	e, v = three(t)
	must(e.TrimClip("clip_003", ptr(110), ptr(140), true, false))(t)
	check(t, "ripple trim", starts(v), 0, 50, 100, 50, 80, 110, 80, 130, 100)
	if _, err := e.TrimClip("clip_003", nil, ptr(601), true, false); err == nil {
		t.Fatal("trimmed past the end of the source")
	}
}

func TestRollSlipSlide(t *testing.T) {
	e, v := three(t)
	must(e.RollClip("clip_001", 10, false))(t)
	check(t, "roll", starts(v), 0, 60, 100, 60, 100, 110, 100, 150, 100)
	must(e.SlipClip("clip_003", -20, false))(t)
	check(t, "slip", starts(v), 0, 60, 100, 60, 100, 90, 100, 150, 100)
	must(e.SlideClip("clip_003", 5))(t)
	check(t, "slide", starts(v), 0, 65, 100, 65, 105, 90, 105, 150, 105)
}

func TestOverwriteInsideClipSplitsIt(t *testing.T) {
	e := fixture()
	must(e.AddClip(NewClip{AssetID: "av", Track: "V1", In: 0, Duration: 100}))(t)
	must(e.AddClip(NewClip{AssetID: "av", Track: "V1", In: 300, Duration: 20, At: 40, Mode: Overwrite}))(t)
	check(t, "overwrite", starts(e.P.Sequences[0].Track("V1")), 0, 40, 0, 40, 60, 300, 60, 100, 60)
}

func TestBrokenTransitionIsReported(t *testing.T) {
	e, v := three(t)
	must(e.AddTransition("", "clip_001", "clip_003", "dissolve", "", 10))(t)
	if _, err := e.AddTransition("", "clip_001", "clip_003", "dissolve", "", 10); err == nil {
		t.Fatal("two transitions on one cut")
	}
	must(e.MoveClip("clip_003", ptr(200), "", "", false, false))(t)
	e.DropBrokenTransitions()
	if len(v.Transitions) != 0 || len(e.Warnings) == 0 {
		t.Fatal("transition kept, or removed silently")
	}
}

// Random edits must never produce an invalid project. Failed edits are rolled
// back, as the engine does.
func TestInvariantsUnderRandomEdits(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	modes := []string{Strict, Overwrite, Insert}
	for round := range 60 {
		e := fixture()
		applied := 0
		for step := range 120 {
			before, _ := e.P.Encode()
			var ids []string
			e.P.EachID(func(k, id string) {
				if k == "clip" {
					ids = append(ids, id)
				}
			})
			id := ""
			if len(ids) > 0 {
				id = ids[r.IntN(len(ids))]
			}
			n, m := r.Int64N(200), r.Int64N(60)-30
			mode, b := modes[r.IntN(3)], r.IntN(2) == 0
			tr := []string{"V1", "V2"}[r.IntN(2)]
			var err error
			op := r.IntN(13)
			switch op {
			case 0, 1:
				_, err = e.AddClip(NewClip{AssetID: "av", Track: tr, AudioTrack: "A1", At: n, In: r.Int64N(300), Duration: 1 + r.Int64N(90), Mode: mode})
			case 2:
				_, err = e.RemoveClip(id, b, !b)
			case 3:
				_, err = e.MoveClip(id, &n, tr, mode, false, b)
			case 4:
				_, err = e.MoveClip(id, &n, "", "", true, b)
			case 5:
				_, err = e.TrimClip(id, &n, ptr(n+40), b, !b)
			case 6:
				_, _, err = e.SplitClip(id, n, b)
			case 7:
				_, err = e.SlipClip(id, m, b)
			case 8:
				_, err = e.RollClip(id, m, b)
			case 9:
				_, err = e.SlideClip(id, m)
			case 10:
				_, err = e.SetSpeed(id, rational.Rational{Num: 1 + r.Int64N(5), Den: 1 + r.Int64N(5)}, b, !b)
			case 11:
				_, err = e.DuplicateClip(id, &n, tr, mode)
			case 12:
				_, err = e.RemoveRanges("", []Span{{n, n + 1 + r.Int64N(40)}, {n + 50, n + 60}}, nil)
			}
			if err != nil {
				e.P, err = project.Decode(before)
				if err != nil {
					t.Fatal(err)
				}
				continue
			}
			applied++
			e.DropBrokenTransitions()
			if err := e.P.Validate(); err != nil {
				t.Fatalf("round %d step %d op %d: %v", round, step, op, err)
			}
		}
		if applied < 20 {
			t.Fatalf("only %d edits applied; the test is not exercising anything", applied)
		}
	}
}

// Source positions are rounded at speeds that are not whole. A cut in a clip that
// uses its source to the end must not round past it.
func TestCutsAtOddSpeedsStayWithinTheSource(t *testing.T) {
	for at := int64(1); at < 400; at += 7 {
		for _, op := range []func(*Editor) error{
			func(e *Editor) error { _, _, err := e.SplitClip("clip_001", at, false); return err },
			func(e *Editor) error { _, err := e.RemoveRanges("", []Span{{at, at + 1}}, nil); return err },
			func(e *Editor) error {
				_, err := e.AddClip(NewClip{AssetID: "av", Track: "V1", AudioTrack: "A1", At: 0, Duration: at, Mode: Overwrite})
				return err
			},
		} {
			e := fixture()
			must(e.AddClip(NewClip{AssetID: "av", Track: "V1", AudioTrack: "A1", Duration: 600}))(t)
			must(e.SetSpeed("clip_001", rational.Rational{Num: 3, Den: 2}, false, false))(t)
			if err := op(e); err != nil {
				t.Fatal(err)
			}
			if err := e.P.Validate(); err != nil {
				t.Fatalf("at %d: %v", at, err)
			}
		}
	}
}
