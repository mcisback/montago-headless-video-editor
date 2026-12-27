package render

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
)

// An FFmpeg process opens every clip it is given and decodes ahead in each, which
// takes 160 MB or more for a 4K source, and fails at a few hundred clips. Larger sequences are divided, in ways that do not
// change the result: frames do not depend on each other, and a mix is a sum.
//
//   - The picture is rendered in stretches of time by one process after another.
//     They pipe finished frames to a single encoder.
//   - Sound is mixed in groups of clips to 32-bit float files, which are then mixed.
//
// These are variables so that tests can compare both ways.
var (
	maxPictures = 24 // clips per process
	maxSounds   = 64
	// maxPixels bounds the sizes of the sources and of the frames made from them,
	// summed over the clips of a process: 8 clips for 1080p in 1080p, 4 for 4K.
	maxPixels = 32_000_000
)

// pixels is the size of the frames held for a clip.
func (p *Plan) pixels(n ClipNode) int {
	size := p.Settings.Width * p.Settings.Height
	for _, a := range p.Assets {
		if a.ID == n.Asset && a.Media != nil && a.Media.Video != nil {
			size += a.Media.Video.Width * a.Media.Video.Height
		}
	}
	return size
}

// stretches divides the rendered range so that each part shows few clips. It
// returns the boundaries, including both ends.
func (p *Plan) stretches() []int64 {
	end := p.From + p.Frames
	type span struct {
		from, to int64
		pixels   int
	}
	var clips []span
	for _, l := range p.Layers {
		for i, at := range l.positions() {
			if from, to := l.Start+at, l.Start+at+l.Clips[i].Frames; to > p.From && from < end {
				clips = append(clips, span{from, to, p.pixels(l.Clips[i])})
			}
		}
	}
	cuts := []int64{p.From}
	slices.SortFunc(clips, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	// Clips shown since the last boundary, and those of them that began there or
	// later. Clips that go on across a boundary are opened again, so a stretch
	// must also bring enough new ones, or many layers would give a process each.
	var n, size, fresh, freshSize int
	for _, c := range clips {
		full := n >= maxPictures && 2*fresh >= maxPictures || size+c.pixels > maxPixels && 2*freshSize >= maxPixels
		if full && c.from > cuts[len(cuts)-1] {
			cuts = append(cuts, c.from)
			n, size, fresh, freshSize = 0, 0, 0, 0
			for _, o := range clips {
				if o.from < c.from && o.to > c.from {
					n++
					size += o.pixels
				}
			}
		}
		n++
		fresh++
		size += c.pixels
		freshSize += c.pixels
	}
	return append(cuts, end)
}

// positions returns where the clips of a layer start, counted from its start.
func (l Layer) positions() []int64 {
	out := []int64{0}
	for _, x := range l.Transitions {
		out = append(out, x.Offset)
	}
	return out
}

// during returns the part of a layer needed to draw [from, to). Transitions with
// clips that are left out lie outside that range.
func (l Layer) during(from, to int64) (Layer, bool) {
	at := l.positions()
	first, last := -1, -1
	for i, n := range l.Clips {
		if start := l.Start + at[i]; start < to && start+n.Frames > from {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return l, false
	}
	out := Layer{Track: l.Track, Start: l.Start + at[first], Frames: at[last] + l.Clips[last].Frames - at[first], Clips: l.Clips[first : last+1]}
	for _, x := range l.Transitions[first:last] {
		x.Offset -= at[first]
		out.Transitions = append(out.Transitions, x)
	}
	return out, true
}

// pictures returns a plan for the frames [from, to) without sound.
func (p *Plan) pictures(from, to int64) *Plan {
	q := *p
	q.From, q.Frames, q.Layers, q.Audio, q.Captions = from, to-from, nil, nil, nil
	for _, l := range p.Layers {
		if part, ok := l.during(from, to); ok {
			q.Layers = append(q.Layers, part)
		}
	}
	for _, t := range p.Captions {
		if t.Mode != project.CaptionsBurn {
			continue
		}
		all := t.Cues
		t.Cues = nil
		for _, c := range all {
			c.StartFrames, c.EndFrames = max(0, c.StartFrames+p.From-from), min(q.Frames, c.EndFrames+p.From-from)
			if c.StartFrames < c.EndFrames {
				t.Cues = append(t.Cues, c)
			}
		}
		if len(t.Cues) > 0 {
			q.Captions = append(q.Captions, t)
		}
	}
	return &q
}

// frameArgs renders the plan's frames as raw video for the encoder.
func frameArgs(p *Plan, o Output, pr Preset) (*invocation, error) {
	c := newCompiler(p)
	c.chain(c.video(), finish(p, o, pr), "[vout]")
	if c.err != nil {
		return nil, c.err
	}
	return &invocation{append(c.args("error"), "-map", "[vout]", "-fps_mode", "passthrough", "-c:v", "rawvideo", "-f", "rawvideo", "pipe:1"), c.files, c.filters}, nil
}

type submix struct {
	plan *Plan
	path string
}

func (m submix) args() *invocation {
	c := newCompiler(m.plan)
	out := c.audio(nil, false)
	return &invocation{append(c.args("error"), "-map", out, "-c:a", "pcm_f32le", "-f", "w64", "file:"+m.path), c.files, c.filters}
}

// mixdown replaces the sound of a large plan by submixes in dir, to be made in
// order. The plan itself is not changed.
func (p *Plan) mixdown(dir string) (*Plan, []submix) {
	var mixes []submix
	for len(p.Audio) > maxSounds {
		items := slices.Clone(p.Audio)
		slices.SortStableFunc(items, func(a, b AudioItem) int { return cmp.Compare(a.Start, b.Start) })
		q := *p
		q.Audio, q.Assets = nil, slices.Clone(p.Assets)
		var groups [][]AudioItem // each for one bus
		for _, bus := range append([]PlanBus{{}}, p.Buses...) {
			own := slices.DeleteFunc(slices.Clone(items), func(it AudioItem) bool { return it.Bus != bus.ID })
			groups = slices.AppendSeq(groups, slices.Chunk(own, maxSounds))
		}
		for _, group := range groups {
			sub := *p
			sub.Buses = nil // applied to the submixes
			bus := group[0].Bus
			for i := range group {
				group[i].Bus = ""
			}
			sub.Layers, sub.Captions, sub.Loudness, sub.LimitDb, sub.GainDb, sub.Audio = nil, nil, nil, nil, 0, group
			sub.From = group[0].Start
			end := sub.From
			for _, it := range group {
				end = max(end, it.Start+it.Frames)
			}
			sub.Frames = end - sub.From
			// Asset ids cannot contain a slash, so this one is free.
			id := fmt.Sprintf("mix/%d", len(mixes))
			path := filepath.Join(dir, fmt.Sprintf("mix%d.w64", len(mixes)))
			mixes = append(mixes, submix{&sub, path})
			q.Assets = append(q.Assets, PlanAsset{ID: id, Path: path, Type: project.Audio,
				Media: &project.MediaInfo{Audio: &project.AudioStream{SampleRate: p.Settings.SampleRate, Channels: 2}}})
			q.Audio = append(q.Audio, AudioItem{Track: "mix", Bus: bus, Start: sub.From,
				ClipNode: ClipNode{Asset: id, Frames: sub.Frames, Duration: sub.Frames, Speed: rational.Rational{Num: 1, Den: 1}}})
		}
		p = &q
	}
	return p, mixes
}

// premix makes the submixes of a large plan and returns the plan that uses them.
// clean removes them.
func (p *Plan) premix(ctx context.Context, t *ffmpeg.Tools) (q *Plan, clean func(), err error) {
	if len(p.Audio) <= maxSounds {
		return p, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "montago-mix-")
	if err != nil {
		return nil, nil, err
	}
	clean = func() { os.RemoveAll(dir) }
	q, mixes := p.mixdown(dir)
	for _, m := range mixes {
		if err := run(ctx, t, m.args(), nil); err != nil {
			clean()
			return nil, nil, err
		}
	}
	return q, clean, nil
}

// run executes an invocation in its own working directory.
func run(ctx context.Context, t *ffmpeg.Tools, inv *invocation, stdout *os.File) error {
	dir, args, clean, err := workdir(t, inv)
	if err != nil {
		return err
	}
	defer clean()
	if stdout == nil {
		return ffmpeg.ExecIn(ctx, dir, t.FFmpeg, args, nil, nil)
	}
	return ffmpeg.ExecIn(ctx, dir, t.FFmpeg, args, stdout, nil)
}

// encode runs the output pass. With more than one stretch, their frames are piped
// to it.
func encode(ctx context.Context, t *ffmpeg.Tools, p *Plan, o Output, pr Preset, inv *invocation, cuts []int64, report func(frame, micros int64)) error {
	dir, args, clean, err := workdir(t, inv)
	if err != nil {
		return err
	}
	defer clean()
	if len(cuts) <= 2 {
		return t.RunProgress(ctx, dir, args, nil, report)
	}
	pr0, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer pr0.Close()
	inner, cancel := context.WithCancel(ctx)
	defer cancel()
	failed := make(chan error, 1)
	go func() {
		defer pw.Close()
		for i := range len(cuts) - 1 {
			inv, err := frameArgs(p.pictures(cuts[i], cuts[i+1]), o, pr)
			if err == nil {
				err = run(inner, t, inv, pw)
			}
			if err != nil {
				failed <- err
				cancel()
				return
			}
		}
		failed <- nil
	}()
	var frames int64
	err = t.RunProgress(inner, dir, args, pr0, func(frame, us int64) {
		frames = frame
		report(frame, us)
	})
	cancel()
	source := <-failed
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, context.Canceled): // stopped because a stretch failed
		return source
	case err != nil:
		return err
	case source != nil && !errors.Is(source, context.Canceled):
		return source
	case frames != p.Frames:
		return errs.New(errs.Render, "%d frames were rendered instead of %d", frames, p.Frames)
	}
	return nil
}
