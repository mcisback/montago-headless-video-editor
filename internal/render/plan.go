// Package render plans and executes renders. BuildPlan is backend neutral;
// compile.go lowers a plan to FFmpeg.
package render

import (
	"sort"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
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
	// GainDb and Loudness apply to the mix of the whole sequence.
	GainDb   float64           `json:"masterGainDb"`
	Loudness *project.Loudness `json:"loudness,omitempty"`
	Warnings []string          `json:"warnings"`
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

type AudioItem struct {
	Track string `json:"track"`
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
		plan.GainDb, plan.Loudness = m.GainDb, m.Loudness
	}
	used := map[string]bool{}
	solo := map[string]bool{}
	for _, t := range seq.Tracks {
		solo[t.Type] = solo[t.Type] || t.Solo
	}
	for _, t := range seq.Tracks {
		if t.Hidden && t.Type == project.Video || t.Muted && t.Type == project.Audio || solo[t.Type] && !t.Solo {
			continue
		}
		joins := map[string]*project.Transition{} // by outgoing clip
		for _, x := range t.Transitions {
			joins[x.FromClipID] = x
		}
		if t.Type == project.Video {
			planVideo(plan, t, joins, r)
		} else {
			planAudio(plan, t, joins, r)
		}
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
			item := AudioItem{Track: t.ID, ClipNode: node(c, before, after), Start: c.TimelineStartFrames - before,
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
