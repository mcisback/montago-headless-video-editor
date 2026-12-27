package engine

import (
	"slices"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

type RemoveRangesArgs struct {
	Ranges     []string `json:"ranges" jsonschema:"timeline ranges START-END, such as 2s-3.5s or 60f-105f, all in positions before this edit"`
	KeepTracks []string `json:"keepTracks,omitempty" jsonschema:"tracks to leave as they are, such as a music bed"`
	Sequence   string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type RemoveSilenceArgs struct {
	Tracks     []string `json:"tracks,omitempty" jsonschema:"audio tracks to listen to; default all audible ones not in keepTracks. A range counts as silent when all of them are"`
	Min        string   `json:"min,omitempty" jsonschema:"shortest silence to remove; default 700ms"`
	Margin     string   `json:"margin,omitempty" jsonschema:"silence to leave beside sound; default 150ms"`
	SilenceDb  float64  `json:"silenceDb,omitempty" jsonschema:"threshold in dBFS, measured in the source before effects and gain; default -40"`
	KeepTracks []string `json:"keepTracks,omitempty" jsonschema:"tracks to leave as they are, such as a music bed"`
	Sequence   string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

// RemovedRange is a cut, in positions before the edit.
type RemovedRange struct {
	timeline.Span
	Timecode string `json:"timecode"`
	Text     string `json:"text,omitempty"`
}

type RemovedResult struct {
	Removed       []RemovedRange `json:"removed"`
	RemovedFrames int64          `json:"removedFrames"`
	Frames        int64          `json:"durationFrames"` // of the sequence, afterwards
}

func (e *edit) removeRanges(seq string, spans []timeline.Span, keep []string) (RemovedResult, error) {
	r := RemovedResult{Removed: []RemovedRange{}}
	done, err := e.RemoveRanges(seq, spans, keep)
	if err != nil {
		return r, err
	}
	for _, x := range done {
		r.Removed = append(r.Removed, RemovedRange{Span: x, Timecode: rational.Timecode(x.Start, e.P.Settings.FrameRate)})
		r.RemovedFrames += x.Len()
	}
	s, err := e.Sequence(seq)
	if err != nil {
		return r, err
	}
	r.Frames = s.Duration()
	return r, nil
}

// duration parses a length with a default.
func (e *edit) duration(s, def string) (int64, error) {
	if s == "" {
		s = def
	}
	n, err := e.frames(s)
	if err == nil && n < 0 {
		err = errs.New(errs.Usage, "%q must not be negative", s)
	}
	return n, err
}

// heard returns the audible audio tracks of a sequence, or the named ones.
func heard(s *project.Sequence, names, except []string) ([]*project.Track, error) {
	var out []*project.Track
	for _, id := range names {
		t := s.Track(id)
		if t == nil || t.Type != project.Audio {
			return nil, errs.New(errs.NotFound, "sequence %s has no audio track %q", s.ID, id)
		}
		out = append(out, t)
	}
	if len(names) > 0 {
		return out, nil
	}
	solo := slices.ContainsFunc(s.Tracks, func(t *project.Track) bool { return t.Type == project.Audio && t.Solo })
	for _, t := range s.Tracks {
		if t.Type == project.Audio && !s.Silent(t) && (!solo || t.Solo) && !slices.Contains(except, t.ID) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, errs.New(errs.Validation, "sequence %s has no audible audio track", s.ID)
	}
	return out, nil
}

// silences finds where all tracks play a clip without any of them making a sound.
// Stretches without a clip do not count: nothing was recorded there.
func (e *edit) silences(tracks []*project.Track, db float64) ([]timeline.Span, error) {
	covered, sound, err := e.listen(tracks, db)
	return timeline.Subtract(covered, sound), err
}

// listen finds where tracks play a clip, and where one of them makes a sound.
func (e *edit) listen(tracks []*project.Track, db float64) (covered, sound []timeline.Span, err error) {
	fps := e.P.Settings.FrameRate
	for _, t := range tracks {
		for _, c := range t.Clips {
			a := e.P.Asset(c.AssetID)
			if c.Disabled || a == nil {
				continue
			}
			abs, err := e.eng.assetPath(e.store, a)
			if err != nil {
				return nil, nil, err
			}
			an, err := e.eng.analyze(e.ctx, &e.store, abs, fps, media.AnalyzeOptions{Kinds: []string{"silence"}, SilenceDb: db, MinSeconds: 0.1})
			if err != nil {
				return nil, nil, err
			}
			whole := timeline.Span{Start: c.TimelineStartFrames, End: c.End()}
			var quiet []timeline.Span
			for _, x := range an.Silence {
				quiet = append(quiet, timeline.Span{Start: rational.Ceil(timeline.FrameOf(c, x.StartSec, fps)), End: rational.Floor(timeline.FrameOf(c, x.EndSec, fps))})
			}
			covered = append(covered, whole)
			sound = append(sound, timeline.Subtract([]timeline.Span{whole}, quiet)...)
		}
	}
	return covered, sound, nil
}

func init() {
	define("timeline_remove_ranges", "Cut ranges of time out of the whole sequence and close the gaps. Clips on every track, captions and markers follow, so everything stays in sync.", func(e *edit, a RemoveRangesArgs) (RemovedResult, error) {
		var spans []timeline.Span
		for _, r := range a.Ranges {
			from, to, ok := strings.Cut(r, "-")
			if !ok || from == "" || to == "" {
				return RemovedResult{}, errs.New(errs.Usage, "invalid range %q", r).WithHint("use START-END, such as 2s-3.5s or 60f-105f")
			}
			x, err := e.frames(from)
			if err != nil {
				return RemovedResult{}, err
			}
			y, err := e.frames(to)
			if err != nil {
				return RemovedResult{}, err
			}
			if y <= x {
				return RemovedResult{}, errs.New(errs.Usage, "range %q ends before it starts", r)
			}
			spans = append(spans, timeline.Span{Start: x, End: y})
		}
		return e.removeRanges(a.Sequence, spans, a.KeepTracks)
	})

	define("timeline_remove_silence", "Cut out the silent parts of a sequence, on all tracks, and close the gaps. Try it with dryRun to see the cuts.", func(e *edit, a RemoveSilenceArgs) (RemovedResult, error) {
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return RemovedResult{}, err
		}
		least, err := e.duration(a.Min, "700ms")
		if err != nil {
			return RemovedResult{}, err
		}
		margin, err := e.duration(a.Margin, "150ms")
		if err != nil {
			return RemovedResult{}, err
		}
		if a.SilenceDb == 0 {
			a.SilenceDb = -40
		}
		tracks, err := heard(s, a.Tracks, a.KeepTracks)
		if err != nil {
			return RemovedResult{}, err
		}
		quiet, err := e.silences(tracks, a.SilenceDb)
		if err != nil {
			return RemovedResult{}, err
		}
		total := s.Duration()
		var cuts []timeline.Span
		for _, x := range quiet {
			if x.Len() < max(1, least) {
				continue
			}
			// The start and end of the sequence have no sound beside them.
			if x.Start > 0 {
				x.Start += margin
			}
			if x.End < total {
				x.End -= margin
			}
			if x.End > x.Start {
				cuts = append(cuts, x)
			}
		}
		if len(cuts) == 0 {
			e.Warnings = append(e.Warnings, "no silence long enough to remove was found")
			return RemovedResult{Removed: []RemovedRange{}, Frames: total}, nil
		}
		if len(cuts) == 1 && cuts[0].Len() == total {
			return RemovedResult{}, errs.New(errs.Validation, "the whole sequence is below %g dBFS", a.SilenceDb).WithHint("lower silenceDb")
		}
		return e.removeRanges(a.Sequence, cuts, a.KeepTracks)
	})
}
