package engine

import (
	"cmp"
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
	"github.com/mcisback/montago-headless-video-editor/internal/text"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

// CheckRequest selects what to check: a range of a sequence, rendered as a draft,
// or File, an export of the whole sequence.
type CheckRequest struct {
	Project, Sequence string
	From, To          string
	File              string
}

// Severities of findings.
const (
	SeverityError   = "error"   // broken: the result will not be as the project says, or is unreadable
	SeverityWarning = "warning" // often a mistake, sometimes intended
	SeverityInfo    = "info"
)

// Finding is one technical problem, with what it concerns.
type Finding struct {
	Code     string   `json:"code"`
	Severity string   `json:"severity"`
	Message  string   `json:"message"`
	Start    *int64   `json:"startFrames,omitempty"` // on the timeline
	End      *int64   `json:"endFrames,omitempty"`
	Timecode string   `json:"timecode,omitempty"`
	Clips    []string `json:"clips,omitempty"`
	Cues     []string `json:"cues,omitempty"`
	Assets   []string `json:"assets,omitempty"`
	Hint     string   `json:"hint,omitempty"`
}

// CheckReport lists technical problems. It says nothing about whether the edit is
// good.
type CheckReport struct {
	Passed   bool                  `json:"passed"` // there are no errors
	Errors   int                   `json:"errors"`
	Warnings int                   `json:"warnings"`
	Sequence string                `json:"sequence"`
	Frames   int64                 `json:"checkedFrames"`
	File     string                `json:"file,omitempty"`
	Loudness *media.LoudnessResult `json:"loudness,omitempty"`
	Findings []Finding             `json:"findings"`
	// Omitted counts findings left out, by code, where there were very many.
	Omitted map[string]int `json:"omitted,omitempty"`
}

const maxPerCode = 20

type checker struct {
	*CheckReport
	fps rational.Rational
	n   map[string]int
}

func (c *checker) add(f Finding) {
	switch f.Severity {
	case SeverityError:
		c.Errors++
	case SeverityWarning:
		c.Warnings++
	}
	if c.n[f.Code]++; c.n[f.Code] > maxPerCode {
		if c.Omitted == nil {
			c.Omitted = map[string]int{}
		}
		c.Omitted[f.Code]++
		return
	}
	c.Findings = append(c.Findings, f)
}

func (c *checker) at(f Finding, start, end int64) {
	f.Start, f.End, f.Timecode = &start, &end, rational.Timecode(start, c.fps)
	c.add(f)
}

func (c *checker) seconds(frames int64) float64 {
	s, _ := rational.Seconds(frames, c.fps).Float64()
	return s
}

// Check looks for technical problems in the project, its text layout, and the
// actual rendered picture and sound.
func (e *Engine) Check(ctx context.Context, r CheckRequest) (*CheckReport, error) {
	p, s, err := e.Load(r.Project)
	if err != nil {
		return nil, err
	}
	seq, err := (&timeline.Editor{P: p}).Sequence(r.Sequence)
	if err != nil {
		return nil, err
	}
	if r.File != "" && (r.From != "" || r.To != "") {
		return nil, errs.New(errs.Usage, "an exported file is checked as a whole; leave out from and to")
	}
	c := &checker{&CheckReport{Sequence: seq.ID, Findings: []Finding{}}, p.Settings.FrameRate, map[string]int{}}
	finish := func() (*CheckReport, error) {
		rank := map[string]int{SeverityError: 0, SeverityWarning: 1, SeverityInfo: 2}
		slices.SortStableFunc(c.Findings, func(a, b Finding) int { return cmp.Compare(rank[a.Severity], rank[b.Severity]) })
		c.Passed = c.Errors == 0
		return c.CheckReport, nil
	}
	for _, x := range p.Problems() {
		c.add(Finding{Code: "invalid_project", Severity: SeverityError, Message: x})
	}
	bad, err := e.checkMedia(ctx, p, s)
	if err != nil {
		return nil, err
	}
	for _, x := range bad {
		f := Finding{Code: "media_unusable", Severity: SeverityError, Message: x.err.Error(), Assets: []string{x.asset}, Hint: "point the asset at a working file with media relink"}
		if x.changed {
			f.Code, f.Severity, f.Hint = "media_changed", SeverityWarning, "look at the clips that use it, then run media relink"
		}
		for _, t := range seq.Tracks {
			for _, q := range t.Clips {
				if q.AssetID == x.asset {
					f.Clips = append(f.Clips, q.ID)
				}
			}
		}
		if f.Clips == nil {
			f.Severity = SeverityInfo
			f.Message += " (not used in this sequence)"
		}
		c.add(f)
	}
	if c.Errors > 0 { // it cannot be rendered
		return finish()
	}

	plan, _, err := e.Prepare(ctx, RenderRequest{Project: r.Project, Sequence: seq.ID, From: r.From, To: r.To})
	if err != nil {
		return nil, err
	}
	c.Frames = plan.Frames
	c.links(p, seq)
	if err := c.text(p, plan, seq); err != nil {
		return nil, err
	}
	if c.Loudness, err = render.MeasureMix(ctx, e.Tools, plan); err != nil {
		return nil, err
	}
	c.levels(plan)

	dir, err := os.MkdirTemp("", "montago-check-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	picture, sound := filepath.Join(dir, "draft.mp4"), filepath.Join(dir, "mix.wav")
	if r.File != "" {
		if picture, err = e.Path(r.File); err != nil {
			return nil, err
		}
		sound, c.File = picture, picture
		if ok, err := c.export(ctx, e, plan, picture); err != nil || !ok {
			if err != nil {
				return nil, err
			}
			return finish()
		}
	} else {
		w := min(640, plan.Settings.Width/2*2)
		h := max(16, int(math.Round(float64(w)*float64(plan.Settings.Height)/float64(plan.Settings.Width)/2))*2)
		draft := *plan
		draft.Audio, draft.Captions = nil, nil // captions would hide black frames
		if _, err := render.Run(ctx, e.Tools, &draft, render.Output{Path: picture, Preset: "draft", Width: w, Height: h}, nil); err != nil {
			return nil, err
		}
		if len(plan.Audio) > 0 {
			if _, err := render.Run(ctx, e.Tools, plan, render.Output{Path: sound, Preset: "wav"}, nil); err != nil {
				return nil, err
			}
		}
	}
	if err := c.picture(ctx, e, plan, seq, picture); err != nil {
		return nil, err
	}
	if err := c.silence(ctx, e, plan, sound); err != nil {
		return nil, err
	}
	return finish()
}

func (c *checker) links(p *project.Project, seq *project.Sequence) {
	inSync := (&timeline.Editor{P: p}).SyncOffsets()
	clips := map[string][]*project.Clip{}
	var order []string
	for _, t := range seq.Tracks {
		for _, x := range t.Clips {
			if ok, linked := inSync[x.LinkID]; linked && !ok {
				if clips[x.LinkID] == nil {
					order = append(order, x.LinkID)
				}
				clips[x.LinkID] = append(clips[x.LinkID], x)
			}
		}
	}
	for _, id := range order {
		f := Finding{Code: "out_of_sync", Severity: SeverityWarning, Message: "linked clips do not play the same moment of their source",
			Hint: "move or slip one of them, or unlink them if this is intended"}
		for _, x := range clips[id] {
			f.Clips = append(f.Clips, x.ID)
		}
		c.at(f, clips[id][0].TimelineStartFrames, clips[id][0].End())
	}
}

// textBox is where text is seen during a span of the plan.
type textBox struct {
	timeline.Span
	box       image.Rectangle
	clip, cue string
}

// text checks titles and burned-in captions with the renderer's own layout.
func (c *checker) text(p *project.Project, plan *render.Plan, seq *project.Sequence) error {
	var fonts text.Fonts
	W, H := plan.Settings.Width, plan.Settings.Height
	canvas := image.Rect(0, 0, W, H)
	safe := image.Rect(W/20, H/20, W-W/20, H-H/20)
	tiny := float64(min(W, H)) / 40
	var boxes []textBox
	for _, l := range plan.Layers {
		for _, n := range l.Clips {
			if n.Text == nil {
				continue
			}
			_, _, clip := p.FindClip(n.Clip)
			shape, err := plan.Title(&fonts, n)
			if err != nil {
				return err
			}
			frames := []float64{0, float64(n.Duration-1) / 2, float64(n.Duration - 1)}
			moves := false
			for _, e := range n.Effects {
				for name, keys := range e.Keyframes {
					moves = moves || name != "opacity"
					for _, k := range keys {
						if k.Frame >= 0 && k.Frame < n.Duration {
							frames = append(frames, float64(k.Frame))
						}
					}
				}
			}
			var inside, inSafe, seen bool
			largest := 0.0
			for _, f := range frames {
				box, opacity, scale := shape.At(f)
				if opacity < 0.3 {
					continue
				}
				seen = seen || box.Overlaps(canvas)
				inside, inSafe = inside || box.In(canvas), inSafe || box.In(safe)
				largest = max(largest, scale)
			}
			f := Finding{Clips: []string{n.Clip}, Severity: SeverityError}
			box, _, _ := shape.At(frames[1])
			switch {
			case !seen:
				f.Code, f.Message, f.Hint = "text_not_visible", "the title is never visible", "check its opacity and position"
			case inside && !inSafe:
				f.Code, f.Severity, f.Message, f.Hint = "text_outside_safe_area", SeverityWarning, "the title comes within 5% of the edge of the picture", "move it inwards or make it smaller"
			case !inside && moves && (box.Dx() > W || box.Dy() > H): // rolling credits, tickers
			case !inside:
				f.Code, f.Message, f.Hint = "text_cut_off", "the edge of the picture cuts the title off", "move it, make it smaller, or lower maxWidth"
			}
			if f.Code != "" {
				c.at(f, clip.TimelineStartFrames, clip.End())
			}
			size := float64(H) / 18
			if n.Text.Style != nil && n.Text.Style.Size > 0 {
				size = n.Text.Style.Size
			}
			if size *= largest; seen && size < tiny {
				c.at(Finding{Code: "text_too_small", Severity: SeverityWarning, Clips: []string{n.Clip},
					Message: fmt.Sprintf("the title is %.0f pixels high, hard to read on a small screen", size), Hint: fmt.Sprintf("use at least %.0f", math.Ceil(tiny))}, clip.TimelineStartFrames, clip.End())
			}
			if seen && !moves {
				boxes = append(boxes, textBox{timeline.Span{Start: clip.TimelineStartFrames, End: clip.End()}, box, n.Clip, ""})
			}
		}
	}
	end := seq.Duration()
	for _, t := range plan.Captions {
		for i, q := range t.Cues {
			q.StartFrames, q.EndFrames = q.StartFrames+plan.From, q.EndFrames+plan.From
			about := Finding{Severity: SeverityWarning, Cues: []string{q.ID}}
			// Cut by the checked range, the shown times would be wrong.
			whole := q.StartFrames > plan.From && q.EndFrames < plan.From+plan.Frames || plan.Frames == plan.Total
			sec := c.seconds(q.EndFrames - q.StartFrames)
			chars := utf8.RuneCountInString(strings.ReplaceAll(q.Text, "\n", " "))
			if rate := float64(chars) / sec; whole && rate > 21 {
				f := about
				f.Code, f.Message, f.Hint = "caption_too_fast", fmt.Sprintf("%d characters in %.1f s (%.0f per second) are hard to read in time", chars, sec, rate), "shorten the text or show it longer"
				c.at(f, q.StartFrames, q.EndFrames)
			} else if whole && sec < 0.5 {
				f := about
				f.Code, f.Message, f.Hint = "caption_too_short", fmt.Sprintf("the caption shows for only %.2f s", sec), "show it longer or join it with another"
				c.at(f, q.StartFrames, q.EndFrames)
			}
			if i > 0 && t.Cues[i-1].EndFrames+plan.From > q.StartFrames {
				f := about
				f.Code, f.Message, f.Cues = "caption_overlap", "two captions of a track show at the same time", []string{t.Cues[i-1].ID, q.ID}
				c.at(f, q.StartFrames, min(q.EndFrames, t.Cues[i-1].EndFrames+plan.From))
			}
			if t.Mode != project.CaptionsBurn {
				continue
			}
			box, lines, err := plan.CaptionBox(&fonts, t, q.Text)
			if err != nil {
				return err
			}
			if !box.In(canvas) {
				f := about
				f.Code, f.Severity, f.Message, f.Hint = "text_cut_off", SeverityError, "the edge of the picture cuts the caption off", "use less text or a smaller size"
				c.at(f, q.StartFrames, q.EndFrames)
			} else if lines > 2 {
				f := about
				f.Code, f.Message, f.Hint = "caption_too_tall", fmt.Sprintf("the caption takes %d lines", lines), "divide it, or use a smaller size"
				c.at(f, q.StartFrames, q.EndFrames)
			}
			boxes = append(boxes, textBox{timeline.Span{Start: q.StartFrames, End: q.EndFrames}, box, "", q.ID})
		}
	}
	for _, t := range seq.Captions {
		for _, q := range t.Cues {
			if t.Mode != project.CaptionsOff && q.EndFrames > end && plan.From+plan.Frames == end {
				c.at(Finding{Code: "caption_after_end", Severity: SeverityWarning, Message: "the caption lasts beyond the end of the sequence", Cues: []string{q.ID}}, q.StartFrames, q.EndFrames)
			}
		}
	}
	slices.SortStableFunc(boxes, func(a, b textBox) int { return cmp.Compare(a.Start, b.Start) })
	for i, a := range boxes {
		for _, b := range boxes[i+1:] {
			if b.Start >= a.End {
				break
			}
			if !a.box.Overlaps(b.box) {
				continue
			}
			f := Finding{Code: "text_overlap", Severity: SeverityWarning, Message: "two texts are drawn over each other", Hint: "move one of them, or show them one after the other"}
			for _, x := range []textBox{a, b} {
				if x.clip != "" {
					f.Clips = append(f.Clips, x.clip)
				} else {
					f.Cues = append(f.Cues, x.cue)
				}
			}
			c.at(f, b.Start, min(a.End, b.End))
		}
	}
	return nil
}

// levels judges the measured mix.
func (c *checker) levels(plan *render.Plan) {
	m := c.Loudness
	if m == nil {
		c.add(Finding{Code: "no_sound", Severity: SeverityInfo, Message: "there are no audio clips in the checked range"})
		return
	}
	if m.TruePeakDb == nil {
		return // silent; found again, with its position, in the rendered sound
	}
	heavy := func(what string, over float64) {
		if over > 6 {
			c.add(Finding{Code: "heavy_limiting", Severity: SeverityWarning, Message: fmt.Sprintf("%s has to press peaks down by %.1f dB, which can be heard", what, over),
				Hint: "add a compressor to the loudest clips, lower them, or aim for less loudness"})
		}
	}
	if l := plan.Loudness; l == nil {
		if plan.LimitDb != nil {
			heavy("the limiter", *m.TruePeakDb-*plan.LimitDb)
		} else if *m.TruePeakDb > 0 {
			c.add(Finding{Code: "clipping", Severity: SeverityError, Message: fmt.Sprintf("the mix peaks at %+.1f dBFS and will distort", *m.TruePeakDb),
				Hint: fmt.Sprintf("run audio_normalize or audio_limit, or lower audio_master_gain by %.1f dB", math.Ceil((*m.TruePeakDb+1)*10)/10)})
		}
	} else if m.IntegratedLufs != nil {
		peak := l.PeakDb
		if plan.LimitDb != nil {
			peak = min(peak, *plan.LimitDb)
		}
		heavy("normalization", *m.TruePeakDb+l.TargetLufs-*m.IntegratedLufs-peak)
	}
}

// export compares a rendered file with the sequence. It reports false if the file
// cannot be examined further.
func (c *checker) export(ctx context.Context, e *Engine, plan *render.Plan, path string) (bool, error) {
	info, _, err := media.Probe(ctx, e.Tools, path)
	if err != nil {
		if errs.From(err).Code != errs.Media {
			return false, err
		}
		c.add(Finding{Code: "output_unreadable", Severity: SeverityError, Message: err.Error(), Hint: "render it again"})
		return false, nil
	}
	want, _ := rational.Seconds(plan.Frames, plan.Settings.FrameRate).Float64()
	if got := info.Duration.Float(); math.Abs(got-want) > 0.1 {
		c.add(Finding{Code: "duration_mismatch", Severity: SeverityError, Message: fmt.Sprintf("the file lasts %.2f s, the sequence %.2f s", got, want),
			Hint: "the file may show a part or an older version of the sequence; render it again"})
	}
	if v := info.Video; v == nil {
		if len(plan.Layers) > 0 {
			c.add(Finding{Code: "no_picture", Severity: SeverityWarning, Message: "the file has no picture, but the sequence does"})
		}
	} else {
		if v.FrameRate != nil && math.Abs(v.FrameRate.Float()/plan.Settings.FrameRate.Float()-1) > 0.0005 {
			c.add(Finding{Code: "frame_rate_mismatch", Severity: SeverityWarning, Message: fmt.Sprintf("the file has %.3f frames per second, the project %.3f", v.FrameRate.Float(), plan.Settings.FrameRate.Float())})
		}
		if a, b := float64(v.Width)/float64(v.Height), float64(plan.Settings.Width)/float64(plan.Settings.Height); math.Abs(a/b-1) > 0.01 {
			c.add(Finding{Code: "shape_mismatch", Severity: SeverityWarning, Message: fmt.Sprintf("the file is %dx%d, the project %dx%d: the picture has bars", v.Width, v.Height, plan.Settings.Width, plan.Settings.Height)})
		}
	}
	if info.Audio == nil && len(plan.Audio) > 0 {
		c.add(Finding{Code: "sound_missing", Severity: SeverityError, Message: "the file has no sound, but the sequence does", Hint: "render it again with a preset that includes audio"})
	}
	return true, nil
}

// picture looks for black and frozen stretches in a rendered file.
func (c *checker) picture(ctx context.Context, e *Engine, plan *render.Plan, seq *project.Sequence, path string) error {
	info, _, err := media.Probe(ctx, e.Tools, path)
	if err != nil || info.Video == nil {
		return err
	}
	fps := plan.Settings.FrameRate
	frame := 1 / fps.Float()
	// One pass finds single black frames; frozen pictures only matter when long.
	black, err := media.Analyze(ctx, e.Tools, path, info, fps, media.AnalyzeOptions{Kinds: []string{"black"}, MinSeconds: frame * 0.9})
	if err != nil {
		return err
	}
	frozen, err := media.Analyze(ctx, e.Tools, path, info, fps, media.AnalyzeOptions{Kinds: []string{"freeze"}, MinSeconds: 2})
	if err != nil {
		return err
	}
	last := plan.From + plan.Frames
	span := func(r media.Range) timeline.Span {
		return timeline.Span{Start: plan.From + r.StartFrames, End: min(last, plan.From+r.EndFrames)}
	}
	var dark []timeline.Span
	for _, r := range black.Black {
		dark = append(dark, span(r))
	}
	dark = timeline.Union(dark)
	for _, x := range atEdges(dark, pictures(seq, -1)) {
		var footage, titles, fading []string
		card := true
		for _, q := range pictures(seq, -1) {
			if q.TimelineStartFrames >= x.End || q.End() <= x.Start {
				continue
			}
			if q.Text != nil {
				// A title that also runs over footage is not a title card: the
				// footage below it has a hole.
				card = card && !slices.ContainsFunc(pictures(seq, -1), func(o *project.Clip) bool {
					return o.Text == nil && o.TimelineStartFrames < q.End() && o.End() > q.TimelineStartFrames
				})
				titles = append(titles, q.ID)
				continue
			}
			footage = append(footage, q.ID)
			if fades(seq, q) {
				fading = append(fading, q.ID)
			}
		}
		length := fmt.Sprintf("%d frames (%.2f s)", x.Len(), c.seconds(x.Len()))
		switch {
		case len(footage) == 0 && len(titles) > 0 && card:
			c.at(Finding{Code: "title_on_black", Severity: SeverityInfo, Message: "a title stands on black for " + length, Clips: titles}, x.Start, x.End)
		case len(footage) == 0:
			c.at(Finding{Code: "gap", Severity: SeverityWarning, Message: "no picture on the timeline: black for " + length,
				Hint: "close the gap with timeline_remove_ranges or track_close_gaps, or cover it"}, x.Start, x.End)
		case len(fading) > 0 && c.seconds(x.Len()) < 1:
			c.at(Finding{Code: "fade_through_black", Severity: SeverityInfo, Message: "a fade is black for " + length, Clips: fading}, x.Start, x.End)
		default:
			c.at(Finding{Code: "black", Severity: SeverityWarning, Message: "the picture is black for " + length, Clips: footage,
				Hint: "look at the source there; trim the black part if it is not wanted"}, x.Start, x.End)
		}
	}
	for _, r := range frozen.Freeze {
		// Black does not move either, and stills are meant to stand.
		for _, x := range timeline.Subtract([]timeline.Span{span(r)}, dark) {
			var moving []string
			for _, q := range pictures(seq, -1) {
				if a := plan.Asset(q.AssetID); a != nil && a.Type == project.Video && q.TimelineStartFrames < x.End && q.End() > x.Start {
					moving = append(moving, q.ID)
				}
			}
			if len(moving) > 0 && c.seconds(x.Len()) >= 1.9 {
				c.at(Finding{Code: "frozen", Severity: SeverityWarning, Message: fmt.Sprintf("the picture stands still for %.1f s", c.seconds(x.Len())), Clips: moving,
					Hint: "look at the source there; it may be a still shot or a fault in the recording"}, x.Start, x.End)
			}
		}
	}
	return nil
}

// atEdges divides spans where clips start and end, so that each part shows the
// same clips throughout.
func atEdges(spans []timeline.Span, clips []*project.Clip) []timeline.Span {
	var out []timeline.Span
	for _, x := range spans {
		cuts := []int64{x.Start, x.End}
		for _, q := range clips {
			for _, n := range []int64{q.TimelineStartFrames, q.End()} {
				if n > x.Start && n < x.End {
					cuts = append(cuts, n)
				}
			}
		}
		slices.Sort(cuts)
		cuts = slices.Compact(cuts)
		for i := range len(cuts) - 1 {
			out = append(out, timeline.Span{Start: cuts[i], End: cuts[i+1]})
		}
	}
	return out
}

// fades reports whether a clip is made to appear or disappear.
func fades(seq *project.Sequence, q *project.Clip) bool {
	for _, fx := range q.Effects {
		if fx.Type == "fade" || fx.Keyframes["opacity"] != nil {
			return true
		}
	}
	for _, t := range seq.Tracks {
		for _, x := range t.Transitions {
			if _, ok := effects.LookupTransition(x.Type); ok && (x.FromClipID == q.ID || x.ToClipID == q.ID) {
				return true
			}
		}
	}
	return false
}

// silence looks for long silences in the rendered sound.
func (c *checker) silence(ctx context.Context, e *Engine, plan *render.Plan, path string) error {
	if len(plan.Audio) == 0 {
		return nil
	}
	info, _, err := media.Probe(ctx, e.Tools, path)
	if err != nil || info.Audio == nil {
		return err
	}
	a, err := media.Analyze(ctx, e.Tools, path, info, plan.Settings.FrameRate, media.AnalyzeOptions{Kinds: []string{"silence", "loudness"}, SilenceDb: -50, MinSeconds: 2})
	if err != nil {
		return err
	}
	c.Loudness = a.Loudness // of the result, normalized
	for _, r := range a.Silence {
		start, end := plan.From+r.StartFrames, min(plan.From+plan.Frames, plan.From+r.EndFrames)
		if start < end {
			c.at(Finding{Code: "silence", Severity: SeverityWarning, Message: fmt.Sprintf("there is no sound for %.1f s", c.seconds(end-start)),
				Hint: "cut it with timeline_remove_silence, or put music or room tone there"}, start, end)
		}
	}
	return nil
}
