// Package timeline implements non-linear edits on a project. It does no I/O.
//
// Every edit either succeeds and leaves tracks ordered and non-overlapping, or
// returns an error; callers discard the project on error.
package timeline

import (
	"fmt"
	"math/big"
	"slices"
	"sort"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
)

// Placement modes for clips landing on occupied frames.
const (
	Strict    = "strict"    // fail on overlap
	Overwrite = "overwrite" // replace what is there
	Insert    = "insert"    // split and push later clips right
)

type Editor struct {
	P        *project.Project
	Warnings []string

	// reserved holds ids of clips and effects that are temporarily off the
	// timeline, so that a split caused by placing them cannot reuse their ids.
	reserved map[string]bool
}

func (e *Editor) reserve(c *project.Clip) {
	if e.reserved == nil {
		e.reserved = map[string]bool{}
	}
	e.reserved[c.ID] = true
	for _, fx := range c.Effects {
		e.reserved[fx.ID] = true
	}
}

func (e *Editor) newID(kind string) string { return e.P.NewID(kind, e.reserved) }

func (e *Editor) warn(format string, a ...any) {
	e.Warnings = append(e.Warnings, fmt.Sprintf(format, a...))
}

// Sequence resolves a sequence; an empty id means the first one.
func (e *Editor) Sequence(id string) (*project.Sequence, error) {
	if id == "" && len(e.P.Sequences) > 0 {
		return e.P.Sequences[0], nil
	}
	if s := e.P.Sequence(id); s != nil {
		return s, nil
	}
	if id == "" {
		return nil, errs.New(errs.NotFound, "the project has no sequence").WithHint("create one with timeline create, or add a track")
	}
	return nil, errs.New(errs.NotFound, "no sequence %q", id)
}

func (e *Editor) Track(seq, id string) (*project.Sequence, *project.Track, error) {
	s, err := e.Sequence(seq)
	if err != nil {
		return nil, nil, err
	}
	if t := s.Track(id); t != nil {
		return s, t, nil
	}
	return nil, nil, errs.New(errs.NotFound, "sequence %s has no track %q", s.ID, id)
}

func (e *Editor) Clip(id string) (*project.Sequence, *project.Track, *project.Clip, error) {
	s, t, c := e.P.FindClip(id)
	if c == nil {
		return nil, nil, nil, errs.New(errs.NotFound, "no clip %q", id)
	}
	return s, t, c, nil
}

func editable(t *project.Track) error {
	if t.Locked {
		return errs.New(errs.Conflict, "track %s is locked", t.ID).WithHint("unlock it with track update --locked=false")
	}
	return nil
}

type located struct {
	t *project.Track
	c *project.Clip
}

// group returns the clip and, unless unlinked, the clips linked to it. The
// requested clip is first. All of their tracks must be unlocked.
func (e *Editor) group(id string, unlinked bool) (*project.Sequence, []located, error) {
	s, t, c, err := e.Clip(id)
	if err != nil {
		return nil, nil, err
	}
	g := []located{{t, c}}
	if c.LinkID != "" && !unlinked {
		for _, ot := range s.Tracks {
			for _, oc := range ot.Clips {
				if oc != c && oc.LinkID == c.LinkID {
					g = append(g, located{ot, oc})
				}
			}
		}
	}
	for _, m := range g {
		if err := editable(m.t); err != nil {
			return nil, nil, err
		}
	}
	return s, g, nil
}

func sortClips(t *project.Track) {
	sort.SliceStable(t.Clips, func(i, j int) bool {
		return t.Clips[i].TimelineStartFrames < t.Clips[j].TimelineStartFrames
	})
}

func detach(t *project.Track, c *project.Clip) {
	t.Clips = slices.DeleteFunc(t.Clips, func(x *project.Clip) bool { return x == c })
}

// shift moves every clip starting at or after from.
func shift(t *project.Track, from, delta int64) {
	for _, c := range t.Clips {
		if c.TimelineStartFrames >= from {
			c.TimelineStartFrames += delta
		}
	}
}

func overlapping(t *project.Track, from, to int64) *project.Clip {
	for _, c := range t.Clips {
		if c.TimelineStartFrames < to && c.End() > from {
			return c
		}
	}
	return nil
}

func (e *Editor) trimHead(c *project.Clip, n int64) {
	limit, bounded := e.P.SourceLimit(e.P.Asset(c.AssetID))
	bounded = bounded && c.SourceOutFrames() <= limit
	c.SourceInFrames += c.SourceFrames(n)
	c.TimelineStartFrames += n
	c.DurationFrames -= n
	c.ShiftKeyframes(-n)
	// At speeds that are not whole, both ends are rounded, which together can pass
	// the end of the source by a frame.
	if over := c.SourceOutFrames() - limit; bounded && over > 0 {
		c.SourceInFrames -= over
	}
}

func clone(c *project.Clip) *project.Clip {
	d := *c
	d.Effects = nil
	for _, fx := range c.Effects {
		params := map[string]any{}
		for k, v := range fx.Params {
			params[k] = v
		}
		var keys map[string][]*effects.Keyframe
		for name, list := range fx.Keyframes {
			if keys == nil {
				keys = map[string][]*effects.Keyframe{}
			}
			for _, k := range list {
				kk := *k
				keys[name] = append(keys[name], &kk)
			}
		}
		d.Effects = append(d.Effects, &project.Effect{Type: fx.Type, Params: params, Keyframes: keys})
	}
	if c.Text != nil {
		t := *c.Text
		if t.Style != nil {
			st := *t.Style
			t.Style = &st
		}
		d.Text = &t
	}
	return &d
}

// adopt gives a cloned clip and its effects fresh ids and adds it to a track.
func (e *Editor) adopt(t *project.Track, c *project.Clip) {
	c.ID = e.newID("clip")
	t.Clips = append(t.Clips, c)
	for _, fx := range c.Effects {
		fx.ID = e.newID("effect")
	}
	sortClips(t)
}

// cut splits a clip at a timeline frame strictly inside it, returning the right
// part. Fades stay on the outer ends.
func (e *Editor) cut(t *project.Track, c *project.Clip, at int64) *project.Clip {
	n := at - c.TimelineStartFrames
	right := clone(c)
	e.trimHead(right, n)
	right.LinkID = ""
	c.DurationFrames = n
	zero := func(list []*project.Effect, key string) {
		for _, fx := range list {
			if fx.Type == "fade" || fx.Type == "audio-fade" {
				delete(fx.Params, key)
			}
		}
	}
	zero(c.Effects, "outFrames")
	zero(right.Effects, "inFrames")
	e.adopt(t, right)
	for _, x := range t.Transitions {
		if x.FromClipID == c.ID {
			x.FromClipID = right.ID
		}
	}
	return right
}

// place puts c on t according to mode.
func (e *Editor) place(t *project.Track, c *project.Clip, mode string) error {
	e.reserve(c)
	from, to := c.TimelineStartFrames, c.End()
	if from < 0 {
		return errs.New(errs.Validation, "clip %s would start before the timeline", c.ID)
	}
	switch mode {
	case "", Strict:
		if o := overlapping(t, from, to); o != nil {
			return errs.New(errs.Conflict, "frames %d-%d of track %s are occupied by clip %s (%d-%d)", from, to, t.ID, o.ID, o.TimelineStartFrames, o.End()).
				WithHint("choose a free position, another track, or mode overwrite or insert")
		}
	case Insert:
		if o := overlapping(t, from, from+1); o != nil && o.TimelineStartFrames < from {
			e.cut(t, o, from)
		}
		shift(t, from, c.DurationFrames)
	case Overwrite:
		for o := overlapping(t, from, to); o != nil; o = overlapping(t, from, to) {
			switch {
			case o.TimelineStartFrames < from && o.End() > to:
				e.cut(t, o, from)
			case o.TimelineStartFrames < from:
				o.DurationFrames = from - o.TimelineStartFrames
			case o.End() > to:
				e.trimHead(o, to-o.TimelineStartFrames)
			default:
				detach(t, o)
			}
		}
	default:
		return errs.New(errs.Usage, "unknown mode %q", mode).WithHint("use strict, overwrite or insert")
	}
	t.Clips = append(t.Clips, c)
	sortClips(t)
	return nil
}

func (e *Editor) checkSource(c *project.Clip) error {
	if c.DurationFrames < 1 {
		return errs.New(errs.Validation, "clip %s would have no duration", c.ID)
	}
	if e.P.Unbounded(c) {
		c.SourceInFrames = 0
		return nil
	}
	if c.SourceInFrames < 0 {
		return errs.New(errs.Validation, "clip %s would start %d frames before its source", c.ID, -c.SourceInFrames)
	}
	if limit, ok := e.P.SourceLimit(e.P.Asset(c.AssetID)); ok && c.SourceOutFrames() > limit {
		return errs.New(errs.Validation, "clip %s would end at source frame %d but the source has %d frames", c.ID, c.SourceOutFrames(), limit)
	}
	return nil
}

func (e *Editor) checkID(kind, id string) (string, error) {
	if id == "" {
		return e.newID(kind), nil
	}
	if !project.ValidID(id) {
		return "", errs.New(errs.Validation, "invalid id %q", id).WithHint("use letters, digits, '_', '-' and '.'")
	}
	used := false
	e.P.EachID(func(k, x string) { used = used || k == kind && x == id })
	if used {
		return "", errs.New(errs.Conflict, "%s %q already exists", kind, id)
	}
	return id, nil
}

func (e *Editor) AddSequence(id string) (*project.Sequence, error) {
	id, err := e.checkID("sequence", id)
	if err != nil {
		return nil, err
	}
	s := &project.Sequence{ID: id, Tracks: []*project.Track{}}
	e.P.Sequences = append(e.P.Sequences, s)
	return s, nil
}

func (e *Editor) AddTrack(seq, typ, id, name string) (*project.Track, error) {
	if typ != project.Video && typ != project.Audio {
		return nil, errs.New(errs.Usage, "track type must be video or audio, not %q", typ)
	}
	if seq == "" && len(e.P.Sequences) == 0 {
		if _, err := e.AddSequence("main"); err != nil {
			return nil, err
		}
		e.warn("created sequence main")
	}
	s, err := e.Sequence(seq)
	if err != nil {
		return nil, err
	}
	for n := 1; id == ""; n++ {
		if c := fmt.Sprintf("%s%d", map[string]string{"video": "V", "audio": "A"}[typ], n); s.Track(c) == nil {
			id = c
		}
	}
	if s.Track(id) != nil {
		return nil, errs.New(errs.Conflict, "track %q already exists in sequence %s", id, s.ID)
	}
	if !project.ValidID(id) {
		return nil, errs.New(errs.Validation, "invalid track id %q", id)
	}
	t := &project.Track{ID: id, Type: typ, Name: name, Clips: []*project.Clip{}}
	s.Tracks = append(s.Tracks, t)
	return t, nil
}

func (e *Editor) RemoveTrack(seq, id string) error {
	s, t, err := e.Track(seq, id)
	if err != nil {
		return err
	}
	if err := editable(t); err != nil {
		return err
	}
	s.Tracks = slices.DeleteFunc(s.Tracks, func(x *project.Track) bool { return x == t })
	return nil
}

// NewClip describes a clip to add. AudioTrack also adds the asset's audio as a
// linked clip.
type NewClip struct {
	ID, AssetID, Sequence, Track, AudioTrack, Mode string
	At, In, Duration                               int64 // Duration 0 means the rest of the source
	End                                            bool  // append after the last clip, ignoring At
}

func (e *Editor) AddClip(n NewClip) ([]*project.Clip, error) {
	a := e.P.Asset(n.AssetID)
	if a == nil {
		return nil, errs.New(errs.NotFound, "no asset %q", n.AssetID)
	}
	if n.Duration == 0 {
		if a.Type == project.Image {
			n.Duration = rational.Round(rational.Mul(rational.Int(5), e.P.Settings.FrameRate.Rat()))
		} else if limit, ok := e.P.SourceLimit(a); ok {
			n.Duration = limit - n.In
		} else {
			return nil, errs.New(errs.Validation, "the length of asset %s is unknown", a.ID).WithHint("give a duration")
		}
	}
	names := []string{n.Track}
	if n.AudioTrack != "" {
		names = append(names, n.AudioTrack)
	}
	var tracks []*project.Track
	for i, name := range names {
		_, t, err := e.Track(n.Sequence, name)
		if err != nil {
			return nil, err
		}
		if err := editable(t); err != nil {
			return nil, err
		}
		if err := project.Compatible(a, t.Type); err != nil {
			return nil, err
		}
		if i == 1 && (t.Type != project.Audio || tracks[0].Type != project.Video) {
			return nil, errs.New(errs.Usage, "audioTrack links an audio track to a clip on a video track")
		}
		tracks = append(tracks, t)
		if n.End && len(t.Clips) > 0 {
			if i == 0 {
				n.At = 0
			}
			n.At = max(n.At, t.Clips[len(t.Clips)-1].End())
		}
	}
	link := ""
	if len(tracks) == 2 {
		link = e.newID("link")
	}
	var out []*project.Clip
	for i, t := range tracks {
		id := ""
		if i == 0 {
			id = n.ID
		}
		id, err := e.checkID("clip", id)
		if err != nil {
			return nil, err
		}
		c := &project.Clip{ID: id, AssetID: a.ID, LinkID: link, TimelineStartFrames: n.At, SourceInFrames: n.In, DurationFrames: n.Duration}
		if a.Type == project.Image {
			c.SourceInFrames = 0
		}
		if err := e.checkSource(c); err != nil {
			return nil, err
		}
		if err := e.place(t, c, n.Mode); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func clips(g []located) []*project.Clip {
	out := make([]*project.Clip, len(g))
	for i, m := range g {
		out[i] = m.c
	}
	return out
}

func (e *Editor) RemoveClip(id string, ripple, unlinked bool) ([]*project.Clip, error) {
	_, g, err := e.group(id, unlinked)
	if err != nil {
		return nil, err
	}
	for _, m := range g {
		detach(m.t, m.c)
		if ripple {
			shift(m.t, m.c.End(), -m.c.DurationFrames)
		}
	}
	return clips(g), nil
}

// MoveClip moves a clip to a frame and optionally another track. With ripple,
// later clips on the same track move by the same amount.
func (e *Editor) MoveClip(id string, at *int64, track, mode string, ripple, unlinked bool) ([]*project.Clip, error) {
	s, g, err := e.group(id, unlinked)
	if err != nil {
		return nil, err
	}
	var delta int64
	if at != nil {
		delta = *at - g[0].c.TimelineStartFrames
	}
	if ripple {
		if track != "" && track != g[0].t.ID || mode != "" && mode != Strict {
			return nil, errs.New(errs.Usage, "ripple cannot be combined with a track change or a mode")
		}
		for _, m := range g {
			start := m.c.TimelineStartFrames
			if o := overlapping(m.t, min(start, start+delta), start); o != nil {
				return nil, errs.New(errs.Conflict, "clip %s is in the way on track %s", o.ID, m.t.ID)
			}
			if start+delta < 0 {
				return nil, errs.New(errs.Validation, "clip %s would start before the timeline", m.c.ID)
			}
		}
		for _, m := range g {
			shift(m.t, m.c.TimelineStartFrames, delta)
		}
		return clips(g), nil
	}
	for _, m := range g {
		e.reserve(m.c)
		detach(m.t, m.c)
	}
	for i, m := range g {
		t := m.t
		if i == 0 && track != "" {
			if t = s.Track(track); t == nil {
				return nil, errs.New(errs.NotFound, "sequence %s has no track %q", s.ID, track)
			}
			if err := editable(t); err != nil {
				return nil, err
			}
			if t.Type != m.t.Type {
				return nil, errs.New(errs.Validation, "cannot move a %s clip to %s track %s", m.t.Type, t.Type, t.ID)
			}
		}
		m.c.TimelineStartFrames += delta
		if err := e.place(t, m.c, mode); err != nil {
			return nil, err
		}
	}
	return clips(g), nil
}

// TrimClip sets the used source range. Without ripple, remaining content stays
// where it was on the timeline. With ripple, the clip keeps its start and later
// clips follow its end.
func (e *Editor) TrimClip(id string, in, out *int64, ripple, unlinked bool) ([]*project.Clip, error) {
	_, g, err := e.group(id, unlinked)
	if err != nil {
		return nil, err
	}
	first := g[0].c
	if in == nil && out == nil {
		return nil, errs.New(errs.Usage, "give an in point, an out point, or both")
	}
	toTimeline := func(src int64) int64 {
		return rational.Round(rational.Quo(rational.Int(src), first.SpeedRat()))
	}
	var head, tail int64 // timeline frames removed at each end; negative extends
	if in != nil {
		head = toTimeline(*in - first.SourceInFrames)
	}
	if out != nil {
		tail = first.DurationFrames - toTimeline(*out-first.SourceInFrames)
	}
	for _, m := range g {
		c, end := m.c, m.c.End()
		if head+tail >= c.DurationFrames {
			return nil, errs.New(errs.Validation, "clip %s would have no duration", c.ID)
		}
		if ripple {
			shift(m.t, end, -(head + tail))
			start := c.TimelineStartFrames
			e.trimHead(c, head)
			c.TimelineStartFrames = start
			c.DurationFrames -= tail
		} else {
			e.trimHead(c, head)
			c.DurationFrames -= tail
			detach(m.t, c)
			if err := e.place(m.t, c, Strict); err != nil {
				return nil, err
			}
		}
		if err := e.checkSource(c); err != nil {
			return nil, err
		}
	}
	return clips(g), nil
}

// SplitClip cuts at a timeline frame and returns the left and right parts.
func (e *Editor) SplitClip(id string, at int64, unlinked bool) (left, right []*project.Clip, err error) {
	_, g, err := e.group(id, unlinked)
	if err != nil {
		return nil, nil, err
	}
	link := ""
	if len(g) > 1 {
		link = e.newID("link")
	}
	for i, m := range g {
		if at <= m.c.TimelineStartFrames || at >= m.c.End() {
			if i == 0 {
				return nil, nil, errs.New(errs.Validation, "frame %d is not inside clip %s (%d-%d)", at, id, m.c.TimelineStartFrames, m.c.End()).
					WithHint("the split position is timeline time")
			}
			continue
		}
		r := e.cut(m.t, m.c, at)
		r.LinkID = link
		left, right = append(left, m.c), append(right, r)
	}
	return left, right, nil
}

func (e *Editor) DuplicateClip(id string, at *int64, track, mode string) (*project.Clip, error) {
	s, t, c, err := e.Clip(id)
	if err != nil {
		return nil, err
	}
	if track != "" {
		dst := s.Track(track)
		if dst == nil {
			return nil, errs.New(errs.NotFound, "sequence %s has no track %q", s.ID, track)
		}
		if dst.Type != t.Type {
			return nil, errs.New(errs.Validation, "cannot copy a %s clip to %s track %s", t.Type, dst.Type, dst.ID)
		}
		t = dst
	}
	if err := editable(t); err != nil {
		return nil, err
	}
	d := clone(c)
	d.LinkID = ""
	d.TimelineStartFrames = c.End()
	if at != nil {
		d.TimelineStartFrames = *at
	}
	d.ID = e.newID("clip")
	if err := e.place(t, d, mode); err != nil {
		return nil, err
	}
	for _, fx := range d.Effects {
		fx.ID = e.newID("effect")
	}
	return d, nil
}

// SlipClip changes which source frames are shown without moving the clip.
func (e *Editor) SlipClip(id string, by int64, unlinked bool) ([]*project.Clip, error) {
	_, g, err := e.group(id, unlinked)
	if err != nil {
		return nil, err
	}
	for _, m := range g {
		m.c.SourceInFrames += by
		if err := e.checkSource(m.c); err != nil {
			return nil, err
		}
	}
	return clips(g), nil
}

func neighbours(t *project.Track, c *project.Clip) (prev, next *project.Clip) {
	i := slices.Index(t.Clips, c)
	if i > 0 && t.Clips[i-1].End() == c.TimelineStartFrames {
		prev = t.Clips[i-1]
	}
	if i+1 < len(t.Clips) && t.Clips[i+1].TimelineStartFrames == c.End() {
		next = t.Clips[i+1]
	}
	return
}

// roll moves the cut between two adjacent clips.
func (e *Editor) roll(left, right *project.Clip, by int64) error {
	if by >= right.DurationFrames || -by >= left.DurationFrames {
		return errs.New(errs.Validation, "moving the cut by %d frames would remove clip %s or %s", by, left.ID, right.ID)
	}
	left.DurationFrames += by
	e.trimHead(right, by)
	if err := e.checkSource(left); err != nil {
		return err
	}
	return e.checkSource(right)
}

// RollClip moves the cut between a clip and the one after it, for each linked
// clip that has an adjacent successor.
func (e *Editor) RollClip(id string, by int64, unlinked bool) ([]*project.Clip, error) {
	_, g, err := e.group(id, unlinked)
	if err != nil {
		return nil, err
	}
	var out []*project.Clip
	for i, m := range g {
		_, next := neighbours(m.t, m.c)
		if next == nil {
			if i == 0 {
				return nil, errs.New(errs.Validation, "clip %s has no adjacent clip after it", id)
			}
			e.warn("linked clip %s has no adjacent clip after it and was not rolled", m.c.ID)
			continue
		}
		if err := e.roll(m.c, next, by); err != nil {
			return nil, err
		}
		out = append(out, m.c, next)
	}
	return out, nil
}

// SlideClip moves a clip between its neighbours, which absorb the change.
func (e *Editor) SlideClip(id string, by int64) ([]*project.Clip, error) {
	_, g, err := e.group(id, false)
	if err != nil {
		return nil, err
	}
	var out []*project.Clip
	for _, m := range g {
		prev, next := neighbours(m.t, m.c)
		if prev == nil || next == nil {
			return nil, errs.New(errs.Validation, "sliding needs adjacent clips on both sides of %s", m.c.ID)
		}
		if -by >= prev.DurationFrames || by >= next.DurationFrames {
			return nil, errs.New(errs.Validation, "sliding by %d frames would remove a neighbour of %s", by, m.c.ID)
		}
		prev.DurationFrames += by
		m.c.TimelineStartFrames += by
		e.trimHead(next, by)
		for _, c := range []*project.Clip{prev, next} {
			if err := e.checkSource(c); err != nil {
				return nil, err
			}
		}
		out = append(out, prev, m.c, next)
	}
	return out, nil
}

// SetSpeed retimes a clip, keeping its source range, so its duration changes.
func (e *Editor) SetSpeed(id string, speed rational.Rational, ripple, unlinked bool) ([]*project.Clip, error) {
	_, g, err := e.group(id, unlinked)
	if err != nil {
		return nil, err
	}
	for _, m := range g {
		if m.c.Text != nil {
			return nil, errs.New(errs.Validation, "clip %s is a title and has no speed", m.c.ID)
		}
		c, end := m.c, m.c.End()
		src := rational.Mul(rational.Int(c.DurationFrames), c.SpeedRat())
		// Floor so that the retimed clip never reads past its source range.
		dur := max(1, rational.Floor(rational.Quo(src, speed.Rat())))
		if ripple {
			shift(m.t, end, dur-c.DurationFrames)
		}
		for _, fx := range c.Effects { // animation stays on the content
			for name, keys := range fx.Keyframes {
				scaled := keys[:0]
				for _, k := range keys {
					k.Frame = rational.Round(big.NewRat(k.Frame*dur, c.DurationFrames))
					if n := len(scaled); n > 0 && scaled[n-1].Frame == k.Frame {
						scaled = scaled[:n-1] // speeding up merged two keyframes
					}
					scaled = append(scaled, k)
				}
				fx.Keyframes[name] = scaled
			}
		}
		c.DurationFrames = dur
		c.Speed = &speed
		if speed.Num == speed.Den {
			c.Speed = nil
		}
		detach(m.t, c)
		if err := e.place(m.t, c, Strict); err != nil {
			return nil, err
		}
		if err := e.checkSource(c); err != nil {
			return nil, err
		}
	}
	return clips(g), nil
}

func (e *Editor) Link(ids []string) (string, error) {
	if len(ids) < 2 {
		return "", errs.New(errs.Usage, "linking needs at least two clips")
	}
	link := e.newID("link")
	var seq *project.Sequence
	for _, id := range ids {
		s, _, c, err := e.Clip(id)
		if err != nil {
			return "", err
		}
		if seq != nil && s != seq {
			return "", errs.New(errs.Validation, "linked clips must be in the same sequence")
		}
		seq = s
		c.LinkID = link
	}
	return link, nil
}

func (e *Editor) Unlink(id string) error {
	s, _, c, err := e.Clip(id)
	if err != nil || c.LinkID == "" {
		return err
	}
	link := c.LinkID
	for _, t := range s.Tracks {
		for _, o := range t.Clips {
			if o.LinkID == link {
				o.LinkID = ""
			}
		}
	}
	return nil
}

type Gap struct {
	Track          string `json:"track"`
	StartFrames    int64  `json:"startFrames"`
	DurationFrames int64  `json:"durationFrames"`
}

// Gaps lists empty ranges before the last clip of each track.
func Gaps(s *project.Sequence) []Gap {
	out := []Gap{}
	for _, t := range s.Tracks {
		var end int64
		for _, c := range t.Clips {
			if c.TimelineStartFrames > end {
				out = append(out, Gap{t.ID, end, c.TimelineStartFrames - end})
			}
			end = c.End()
		}
	}
	return out
}

func (e *Editor) CloseGaps(seq, track string) ([]Gap, error) {
	_, t, err := e.Track(seq, track)
	if err != nil {
		return nil, err
	}
	if err := editable(t); err != nil {
		return nil, err
	}
	gaps := Gaps(&project.Sequence{Tracks: []*project.Track{t}})
	var end int64
	for _, c := range t.Clips {
		c.TimelineStartFrames = end
		end = c.End()
	}
	return gaps, nil
}

func (e *Editor) AddTransition(id, from, to, typ, alignment string, frames int64) (*project.Transition, error) {
	_, t, _, err := e.Clip(from)
	if err != nil {
		return nil, err
	}
	if _, _, _, err := e.Clip(to); err != nil {
		return nil, err
	}
	if err := editable(t); err != nil {
		return nil, err
	}
	if id, err = e.checkID("transition", id); err != nil {
		return nil, err
	}
	switch alignment {
	case "", project.AlignCenter:
		alignment = ""
	case project.AlignStart, project.AlignEnd:
	default:
		return nil, errs.New(errs.Usage, "unknown alignment %q", alignment).WithHint("use center, start or end")
	}
	x := &project.Transition{ID: id, Type: typ, FromClipID: from, ToClipID: to, DurationFrames: frames, Alignment: alignment}
	if err := e.P.CheckTransition(t, x); err != nil {
		return nil, err
	}
	t.Transitions = append(t.Transitions, x)
	return x, nil
}

func (e *Editor) RemoveTransition(id string) error {
	for _, s := range e.P.Sequences {
		for _, t := range s.Tracks {
			for i, x := range t.Transitions {
				if x.ID == id {
					if err := editable(t); err != nil {
						return err
					}
					t.Transitions = slices.Delete(t.Transitions, i, i+1)
					return nil
				}
			}
		}
	}
	return errs.New(errs.NotFound, "no transition %q", id)
}

// DropBrokenTransitions removes transitions an edit made impossible.
func (e *Editor) DropBrokenTransitions() {
	for _, s := range e.P.Sequences {
		for _, t := range s.Tracks {
			for i := 0; i < len(t.Transitions); {
				if err := e.P.CheckTransition(t, t.Transitions[i]); err != nil {
					e.warn("removed transition %s: %s", t.Transitions[i].ID, err)
					t.Transitions = slices.Delete(t.Transitions, i, i+1)
					continue
				}
				i++
			}
		}
	}
}

// SyncOffsets maps each link to whether its clips are in sync, that is, show the
// same source time at the same timeline time.
func (e *Editor) SyncOffsets() map[string]bool {
	type key struct{ asset, off string }
	first, out := map[string]key{}, map[string]bool{}
	for _, s := range e.P.Sequences {
		for _, t := range s.Tracks {
			for _, c := range t.Clips {
				if c.LinkID == "" {
					continue
				}
				off := rational.Sub(rational.Int(c.TimelineStartFrames), rational.Quo(rational.Int(c.SourceInFrames), c.SpeedRat()))
				k := key{c.AssetID, off.String()}
				if f, ok := first[c.LinkID]; !ok {
					first[c.LinkID], out[c.LinkID] = k, true
				} else if f != k {
					out[c.LinkID] = false
				}
			}
		}
	}
	return out
}

// WarnDesync compares against SyncOffsets taken before the edit.
func (e *Editor) WarnDesync(before map[string]bool) {
	var lost []string
	for id, ok := range e.SyncOffsets() {
		if !ok && before[id] {
			lost = append(lost, id)
		}
	}
	sort.Strings(lost)
	for _, id := range lost {
		e.warn("clips with link %s are no longer in sync", id)
	}
}

// AddTitle places a text clip on a video track.
func (e *Editor) AddTitle(id, seq, track string, text *project.Text, at *int64, frames int64, mode string) (*project.Clip, error) {
	_, t, err := e.Track(seq, track)
	if err != nil {
		return nil, err
	}
	if err := editable(t); err != nil {
		return nil, err
	}
	if t.Type != project.Video {
		return nil, errs.New(errs.Validation, "titles go on video tracks, and %s is an audio track", t.ID)
	}
	if id, err = e.checkID("clip", id); err != nil {
		return nil, err
	}
	c := &project.Clip{ID: id, Text: text, DurationFrames: frames}
	if at != nil {
		c.TimelineStartFrames = *at
	} else if n := len(t.Clips); n > 0 {
		c.TimelineStartFrames = t.Clips[n-1].End()
	}
	if err := e.checkSource(c); err != nil {
		return nil, err
	}
	return c, e.place(t, c, mode)
}
