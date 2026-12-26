package timeline

import (
	"cmp"
	"math/big"
	"slices"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
)

// Span is a half-open range of frames.
type Span struct {
	Start int64 `json:"startFrames"`
	End   int64 `json:"endFrames"`
}

func (s Span) Len() int64 { return s.End - s.Start }

// Union sorts spans, joins those that touch and drops empty ones.
func Union(list []Span) []Span {
	list = slices.DeleteFunc(slices.Clone(list), func(s Span) bool { return s.End <= s.Start })
	slices.SortFunc(list, func(a, b Span) int { return cmp.Compare(a.Start, b.Start) })
	out := []Span{}
	for _, s := range list {
		if n := len(out); n > 0 && s.Start <= out[n-1].End {
			out[n-1].End = max(out[n-1].End, s.End)
		} else {
			out = append(out, s)
		}
	}
	return out
}

// Subtract returns the parts of a that are not in b.
func Subtract(a, b []Span) []Span {
	out := []Span{}
	b = Union(b)
	for _, s := range Union(a) {
		for _, x := range b {
			if x.End <= s.Start || x.Start >= s.End {
				continue
			}
			if x.Start > s.Start {
				out = append(out, Span{s.Start, x.Start})
			}
			s.Start = x.End
		}
		if s.Start < s.End {
			out = append(out, s)
		}
	}
	return out
}

// FrameOf converts seconds of a clip's source to an exact timeline position in
// frames, which may lie outside the clip.
func FrameOf(c *project.Clip, sec float64, fps rational.Rational) *big.Rat {
	src := rational.Mul(new(big.Rat).SetFloat64(sec), fps.Rat())
	return rational.Add(rational.Int(c.TimelineStartFrames), rational.Quo(rational.Sub(src, rational.Int(c.SourceInFrames)), c.SpeedRat()))
}

// RemoveRanges cuts spans of time out of a whole sequence and closes the gaps.
// Clips, captions and markers after a span move left by its length, so everything
// stays in sync. Tracks named in keep are left alone. It returns the spans that
// were removed, in the positions they had before.
func (e *Editor) RemoveRanges(seq string, spans []Span, keep []string) ([]Span, error) {
	s, err := e.Sequence(seq)
	if err != nil {
		return nil, err
	}
	for _, id := range keep {
		if s.Track(id) == nil {
			return nil, errs.New(errs.NotFound, "sequence %s has no track %q", s.ID, id)
		}
	}
	total := s.Duration()
	for i := range spans {
		spans[i] = Span{max(0, spans[i].Start), min(total, spans[i].End)}
	}
	if spans = Union(spans); len(spans) == 0 {
		return nil, errs.New(errs.Validation, "there is nothing to remove in the given ranges").WithHint("the sequence has %d frames", total)
	}
	var tracks []*project.Track
	for _, t := range s.Tracks {
		if slices.Contains(keep, t.ID) {
			continue
		}
		if t.Locked {
			return nil, errs.New(errs.Conflict, "track %s is locked", t.ID).WithHint("unlock it, or name it in keepTracks to leave it as it is")
		}
		tracks = append(tracks, t)
	}
	for _, x := range slices.Backward(spans) {
		e.removeSpan(s, tracks, x)
	}
	return spans, nil
}

func (e *Editor) removeSpan(s *project.Sequence, tracks []*project.Track, x Span) {
	move := func(n int64) int64 {
		if n >= x.End {
			return n - x.Len()
		}
		return min(n, x.Start)
	}
	// Titles and stills without animation look the same after shortening, so they
	// stay whole.
	still := func(c *project.Clip) bool {
		return e.P.Unbounded(c) && !slices.ContainsFunc(c.Effects, func(fx *project.Effect) bool { return len(fx.Keyframes) > 0 })
	}
	for _, at := range []int64{x.End, x.Start} {
		links := map[string]string{}
		for _, t := range tracks {
			for _, c := range slices.Clone(t.Clips) {
				if c.TimelineStartFrames >= at || c.End() <= at || still(c) {
					continue
				}
				link := c.LinkID
				right := e.cut(t, c, at)
				if e.P.Unbounded(right) {
					right.SourceInFrames = 0
				}
				if link == "" {
					continue
				}
				if links[link] == "" {
					links[link] = e.newID("link")
				}
				right.LinkID = links[link]
			}
		}
		// Partners that lie wholly after the cut belong to its right side.
		for _, t := range tracks {
			for _, c := range t.Clips {
				if n := links[c.LinkID]; n != "" && c.TimelineStartFrames >= at {
					c.LinkID = n
				}
			}
		}
	}
	for _, t := range tracks {
		for _, c := range t.Clips {
			start, end := c.TimelineStartFrames, c.End()
			if still(c) || start >= x.End {
				c.TimelineStartFrames, c.DurationFrames = move(start), move(end)-move(start)
			} else if start >= x.Start {
				c.DurationFrames = 0
			}
		}
		t.Clips = slices.DeleteFunc(t.Clips, func(c *project.Clip) bool { return c.DurationFrames == 0 })
	}
	for _, t := range s.Captions {
		for _, q := range t.Cues {
			q.StartFrames, q.EndFrames = move(q.StartFrames), move(q.EndFrames)
		}
		t.Cues = slices.DeleteFunc(t.Cues, func(q *project.Cue) bool { return q.EndFrames <= q.StartFrames })
	}
	for _, m := range s.Markers {
		m.Frame = move(m.Frame)
	}
}
