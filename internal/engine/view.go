package engine

import (
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

type TrackView struct {
	ID          string                `json:"id"`
	Type        string                `json:"type"`
	Name        string                `json:"name,omitempty"`
	Locked      bool                  `json:"locked,omitempty"`
	Hidden      bool                  `json:"hidden,omitempty"`
	Muted       bool                  `json:"muted,omitempty"`
	Solo        bool                  `json:"solo,omitempty"`
	GainDb      float64               `json:"gainDb,omitempty"`
	Bus         string                `json:"bus,omitempty"`
	Clips       []ClipView            `json:"clips"`
	Transitions []*project.Transition `json:"transitions,omitempty"`
}

type SequenceView struct {
	ID       string            `json:"id"`
	Frames   int64             `json:"durationFrames"`
	Seconds  float64           `json:"durationSeconds"`
	Timecode string            `json:"duration"`
	FPS      rational.Rational `json:"frameRate"`
	Tracks   []TrackView       `json:"tracks"`
	Gaps     []timeline.Gap    `json:"gaps"`
	Markers  []*project.Marker `json:"markers,omitempty"`
	Buses    []*project.Bus    `json:"buses,omitempty"`
	Master   *project.Master   `json:"master,omitempty"`
	Captions []CaptionView     `json:"captions,omitempty"`
}

type CaptionView struct {
	ID       string `json:"id"`
	Language string `json:"language,omitempty"`
	Mode     string `json:"mode"`
	Cues     int    `json:"cues"`
}

// Timeline describes a sequence; an empty id means the first.
func (e *Engine) Timeline(path, id string) (*SequenceView, error) {
	p, _, err := e.Load(path)
	if err != nil {
		return nil, err
	}
	s, err := (&timeline.Editor{P: p}).Sequence(id)
	if err != nil {
		return nil, err
	}
	fps := p.Settings.FrameRate
	d := s.Duration()
	secs, _ := rational.Seconds(d, fps).Float64()
	v := &SequenceView{ID: s.ID, Frames: d, Seconds: secs, Timecode: rational.Timecode(d, fps), FPS: fps,
		Tracks: []TrackView{}, Gaps: timeline.Gaps(s), Markers: s.Markers, Buses: s.Buses, Master: s.Master}
	for _, t := range s.Captions {
		cv := CaptionView{t.ID, t.Language, t.Mode, len(t.Cues)}
		if cv.Mode == "" {
			cv.Mode = project.CaptionsBurn
		}
		v.Captions = append(v.Captions, cv)
	}
	for _, t := range s.Tracks {
		tv := TrackView{ID: t.ID, Type: t.Type, Name: t.Name, Locked: t.Locked, Hidden: t.Hidden, Muted: t.Muted,
			Solo: t.Solo, GainDb: t.GainDb, Bus: t.Bus, Clips: []ClipView{}, Transitions: t.Transitions}
		for _, c := range t.Clips {
			cv := viewClip(p, c)
			cv.Track = ""
			tv.Clips = append(tv.Clips, cv)
		}
		v.Tracks = append(v.Tracks, tv)
	}
	return v, nil
}

type SequenceSummary struct {
	ID     string   `json:"id"`
	Frames int64    `json:"durationFrames"`
	Tracks []string `json:"tracks"`
	Clips  int      `json:"clips"`
}

type ProjectView struct {
	Name      string            `json:"name"`
	Path      string            `json:"path"`
	Settings  project.Settings  `json:"settings"`
	Assets    []*project.Asset  `json:"assets"`
	Sequences []SequenceSummary `json:"sequences"`
	Revision  int               `json:"revision"`
	CanUndo   bool              `json:"canUndo"`
	CanRedo   bool              `json:"canRedo"`
}

func (e *Engine) Project(path string) (*ProjectView, error) {
	p, s, err := e.Load(path)
	if err != nil {
		return nil, err
	}
	v := &ProjectView{Name: p.Name, Path: s.Path, Settings: p.Settings, Assets: p.Assets, Sequences: []SequenceSummary{}}
	for _, q := range p.Sequences {
		sum := SequenceSummary{ID: q.ID, Frames: q.Duration(), Tracks: []string{}}
		for _, t := range q.Tracks {
			sum.Tracks = append(sum.Tracks, t.ID)
			sum.Clips += len(t.Clips)
		}
		v.Sequences = append(v.Sequences, sum)
	}
	revs, cur, err := s.History()
	if err != nil {
		return nil, err
	}
	v.Revision = cur
	if n := len(revs); n > 0 {
		v.CanUndo, v.CanRedo = revs[0].Number < cur, revs[n-1].Number > cur
	}
	return v, nil
}
