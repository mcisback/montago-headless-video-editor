// Package render plans and executes renders. BuildPlan is backend neutral;
// compile.go lowers a plan to FFmpeg.
package render

import (
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/text"
)

// Plan is the deterministic render graph of a sequence range:
// sources -> clips -> layers (joined by transitions) -> composite, and
// sources -> audio items -> mix -> master.
type Plan struct {
	Sequence string           `json:"sequence"`
	Settings project.Settings `json:"settings"`
	// From and Frames select the rendered range of the sequence.
	From   int64       `json:"fromFrames"`
	Frames int64       `json:"frames"`
	Total  int64       `json:"sequenceFrames"`
	Assets []PlanAsset `json:"assets"`
	Layers []Layer     `json:"layers"` // bottom to top
	Audio  []AudioItem `json:"audio"`
	Buses  []PlanBus   `json:"buses,omitempty"` // those that have sound
	// GainDb, Loudness and LimitDb apply to the mix of the whole sequence.
	GainDb   float64           `json:"masterGainDb"`
	Loudness *project.Loudness `json:"loudness,omitempty"`
	LimitDb  *float64          `json:"limitDb,omitempty"`
	Warnings []string          `json:"warnings"`
	Captions []PlanCaptions    `json:"captions,omitempty"`
}

// PlanCaptions is a caption track with times relative to the rendered range.
type PlanCaptions struct {
	Track    string            `json:"track"`
	Mode     string            `json:"mode"`
	Language string            `json:"language,omitempty"`
	Position string            `json:"position,omitempty"`
	Style    project.TextStyle `json:"style"`
	Cues     []project.Cue     `json:"cues"`
}

type segment struct {
	frames int64
	text   string
}

// segments cuts [0, total) wherever the visible text changes. Overlapping cues
// are stacked in order.
func (t PlanCaptions) segments(total int64) []segment {
	cuts := []int64{0, total}
	for _, c := range t.Cues {
		cuts = append(cuts, c.StartFrames, c.EndFrames)
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	var out []segment
	var active []project.Cue
	next := 0
	for i, at := range cuts[:len(cuts)-1] {
		active = slices.DeleteFunc(active, func(c project.Cue) bool { return c.EndFrames <= at })
		for ; next < len(t.Cues) && t.Cues[next].StartFrames <= at; next++ {
			active = append(active, t.Cues[next])
		}
		var lines []string
		for _, c := range active {
			lines = append(lines, c.Text)
		}
		out = append(out, segment{cuts[i+1] - at, strings.Join(lines, "\n")})
	}
	return out
}

func planCaptions(plan *Plan, seq *project.Sequence, r Range, resolve func(string) (string, error)) error {
	for _, t := range seq.Captions {
		if t.Mode == project.CaptionsOff {
			continue
		}
		pc := PlanCaptions{Track: t.ID, Mode: t.Mode, Language: t.Language, Position: t.Position, Style: text.CaptionStyle(plan.Settings.Height)}
		if pc.Mode == "" {
			pc.Mode = project.CaptionsBurn
		}
		if t.Style != nil {
			pc.Style = *t.Style
		}
		if pc.Style.Font != "" {
			var err error
			if pc.Style.Font, err = resolve(pc.Style.Font); err != nil {
				return err
			}
		}
		for _, c := range t.Cues {
			if c.StartFrames < r.To && c.EndFrames > r.From {
				pc.Cues = append(pc.Cues, project.Cue{ID: c.ID, StartFrames: max(0, c.StartFrames-r.From), EndFrames: min(r.To, c.EndFrames) - r.From, Text: c.Text})
			}
		}
		if len(pc.Cues) > 0 {
			plan.Captions = append(plan.Captions, pc)
		}
	}
	return nil
}

type PlanAsset struct {
	ID    string             `json:"id"`
	Path  string             `json:"path"`
	Type  string             `json:"type"`
	Media *project.MediaInfo `json:"media,omitempty"`
}

// Layer is a run of clips on one track joined by transitions. Lone clips are
// layers of one.
type Layer struct {
	Track       string            `json:"track"`
	Start       int64             `json:"startFrames"`
	Frames      int64             `json:"frames"`
	Clips       []ClipNode        `json:"clips"`
	Transitions []LayerTransition `json:"transitions,omitempty"` // [i] joins Clips[i] and Clips[i+1]
}

// ClipNode is one use of an asset. Local frame 0 is the clip's first timeline
// frame; First is negative when a transition uses the head handle.
type ClipNode struct {
	Clip     string            `json:"clip"`
	Asset    string            `json:"asset,omitempty"`
	Text     *project.Text     `json:"text,omitempty"` // Font is an absolute path
	First    int64             `json:"firstLocalFrame"`
	Frames   int64             `json:"frames"`
	Duration int64             `json:"clipFrames"`
	SourceIn int64             `json:"sourceInFrames"`
	Speed    rational.Rational `json:"speed"`
	Effects  []*project.Effect `json:"effects,omitempty"`
}

type LayerTransition struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Offset int64  `json:"offsetFrames"` // from the start of the layer
	Frames int64  `json:"frames"`
}

// PlanBus is a submix with its processing: effects, then gain.
type PlanBus struct {
	ID      string            `json:"id"`
	GainDb  float64           `json:"gainDb"`
	Effects []*project.Effect `json:"effects,omitempty"`
}

type AudioItem struct {
	Track string `json:"track"`
	Bus   string `json:"bus,omitempty"`
	ClipNode
	Start int64 `json:"startFrames"` // timeline position of First
	// Crossfade lengths at each end, from transitions.
	FadeIn  *Crossfade `json:"fadeIn,omitempty"`
	FadeOut *Crossfade `json:"fadeOut,omitempty"`
	GainDb  float64    `json:"trackGainDb"`
}

type Crossfade struct {
	Type   string `json:"type"`
	Frames int64  `json:"frames"`
}

// Range limits a render to [From, To) timeline frames; To 0 means the end.
type Range struct{ From, To int64 }

// BuildPlan converts a validated sequence. resolve maps a path in the project
// file to an absolute path.
func BuildPlan(p *project.Project, seq *project.Sequence, r Range, resolve func(string) (string, error)) (*Plan, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	total := seq.Duration()
	if total == 0 {
		return nil, errs.New(errs.Validation, "sequence %s is empty", seq.ID)
	}
	if r.To == 0 {
		r.To = total
	}
	if r.From < 0 || r.To > total || r.From >= r.To {
		return nil, errs.New(errs.Validation, "range %d-%d is outside the sequence, which has %d frames", r.From, r.To, total)
	}
	plan := &Plan{Sequence: seq.ID, Settings: p.Settings, From: r.From, Frames: r.To - r.From, Total: total,
		Layers: []Layer{}, Audio: []AudioItem{}, Warnings: []string{}}
	if m := seq.Master; m != nil {
		plan.GainDb, plan.Loudness, plan.LimitDb = m.GainDb, m.Loudness, m.LimitDb
	}
	used := map[string]bool{}
	solo := map[string]bool{}
	for _, t := range seq.Tracks {
		solo[t.Type] = solo[t.Type] || t.Solo
	}
	for _, t := range seq.Tracks {
		if t.Hidden && t.Type == project.Video || t.Type == project.Audio && seq.Silent(t) || solo[t.Type] && !t.Solo {
			continue
		}
		joins := map[string]*project.Transition{} // by outgoing clip
		for _, x := range t.Transitions {
			joins[x.FromClipID] = x
		}
		if t.Type == project.Video {
			planVideo(plan, t, joins, r)
		} else {
			q := r
			if b := seq.Bus(t.Bus); b != nil && len(b.Effects) > 0 {
				// What sounded shortly before still acts on a compressor.
				q.From -= int64(10 * p.Settings.FrameRate.Float())
			}
			planAudio(plan, t, joins, q)
		}
	}
	for _, b := range seq.Buses {
		if slices.ContainsFunc(plan.Audio, func(it AudioItem) bool { return it.Bus == b.ID }) {
			plan.Buses = append(plan.Buses, PlanBus{b.ID, b.GainDb, b.Effects})
		}
	}
	if err := planCaptions(plan, seq, r, resolve); err != nil {
		return nil, err
	}
	for _, l := range plan.Layers {
		for i, c := range l.Clips {
			used[c.Asset] = true
			if c.Text != nil && c.Text.Style != nil && c.Text.Style.Font != "" {
				t := *c.Text
				st := *t.Style
				t.Style = &st
				var err error
				if st.Font, err = resolve(st.Font); err != nil {
					return nil, err
				}
				l.Clips[i].Text = &t
			}
			var err error
			if l.Clips[i].Effects, err = resolveFiles(c.Effects, resolve); err != nil {
				return nil, err
			}
		}
	}
	for _, a := range plan.Audio {
		used[a.Asset] = true
	}
	for _, a := range p.Assets {
		if !used[a.ID] {
			continue
		}
		path, err := resolve(a.Path)
		if err != nil {
			return nil, err
		}
		plan.Assets = append(plan.Assets, PlanAsset{a.ID, path, a.Type, a.Media})
	}
	sort.Slice(plan.Assets, func(i, j int) bool { return plan.Assets[i].ID < plan.Assets[j].ID })
	return plan, nil
}

// resolveFiles returns effects whose file parameters are absolute paths.
func resolveFiles(list []*project.Effect, resolve func(string) (string, error)) ([]*project.Effect, error) {
	out := slices.Clone(list)
	for i, e := range list {
		spec, _ := effects.Lookup(e.Type)
		for _, p := range spec.Params {
			if p.Type != "file" {
				continue
			}
			abs, err := resolve(spec.Values(e.Params).Str(p.Name))
			if err != nil {
				return nil, err
			}
			fx := *out[i]
			fx.Params = maps.Clone(fx.Params)
			fx.Params[p.Name] = abs
			out[i] = &fx
		}
	}
	return out, nil
}

func node(c *project.Clip, before, after int64) ClipNode {
	speed := rational.Rational{Num: 1, Den: 1}
	if c.Speed != nil {
		speed = *c.Speed
	}
	return ClipNode{Clip: c.ID, Asset: c.AssetID, Text: c.Text, First: -before, Frames: before + c.DurationFrames + after,
		Duration: c.DurationFrames, SourceIn: c.SourceInFrames, Speed: speed, Effects: c.Effects}
}

func usable(x *project.Transition, a, b *project.Clip) bool {
	return x != nil && !a.Disabled && !b.Disabled
}

func planVideo(plan *Plan, t *project.Track, joins map[string]*project.Transition, r Range) {
	for i := 0; i < len(t.Clips); {
		c := t.Clips[i]
		if c.Disabled {
			i++
			continue
		}
		l := Layer{Track: t.ID, Start: c.TimelineStartFrames}
		var before int64
		for {
			c = t.Clips[i]
			i++
			x := joins[c.ID]
			if i >= len(t.Clips) || !usable(x, c, t.Clips[i]) {
				l.Clips = append(l.Clips, node(c, before, 0))
				break
			}
			b, a := x.Split()
			l.Clips = append(l.Clips, node(c, before, a))
			l.Transitions = append(l.Transitions, LayerTransition{x.ID, x.Type, c.End() - b - l.Start, x.DurationFrames})
			before = b
		}
		l.Frames = c.End() - l.Start
		if l.Start >= r.To || l.Start+l.Frames <= r.From {
			continue
		}
		plan.Layers = append(plan.Layers, l)
	}
}

// ceiling returns the highest true peak that the finished mix may have. With
// normalized, the ceiling of the normalization counts too.
func (p *Plan) ceiling(normalized bool) (db float64, ok bool) {
	if p.LimitDb != nil {
		db, ok = *p.LimitDb, true
	}
	if normalized && p.Loudness != nil && (!ok || p.Loudness.PeakDb < db) {
		db, ok = p.Loudness.PeakDb, true
	}
	return db, ok
}

func planAudio(plan *Plan, t *project.Track, joins map[string]*project.Transition, r Range) {
	var in *Crossfade
	var before int64
	for i, c := range t.Clips {
		var out *Crossfade
		var after, nextBefore int64
		if x := joins[c.ID]; i+1 < len(t.Clips) && usable(x, c, t.Clips[i+1]) {
			nextBefore, after = x.Split()
			out = &Crossfade{x.Type, x.DurationFrames}
		}
		if !c.Disabled {
			item := AudioItem{Track: t.ID, Bus: t.Bus, ClipNode: node(c, before, after), Start: c.TimelineStartFrames - before,
				FadeIn: in, FadeOut: out, GainDb: t.GainDb}
			// Loudness is measured on the whole mix, so it needs every item.
			if plan.Loudness != nil || item.Start < r.To && item.Start+item.Frames > r.From {
				plan.Audio = append(plan.Audio, item)
			}
		}
		in, before = out, nextBefore
	}
}

// effectValues reads the parameters of a validated effect.
func (p *Plan) effectValues(e *project.Effect) effects.Values {
	s, _ := effects.Lookup(e.Type)
	return s.Values(e.Params).Animate(e.Keyframes)
}

// Asset returns an asset the plan uses, or nil.
func (p *Plan) Asset(id string) *PlanAsset {
	for i := range p.Assets {
		if p.Assets[i].ID == id {
			return &p.Assets[i]
		}
	}
	return nil
}
