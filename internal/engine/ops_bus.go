package engine

import (
	"slices"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

// maxBuses must match the schema. The renderer mixes groups of 64 sounds.
const maxBuses = 32

type BusAddArgs struct {
	Tracks   []string `json:"tracks" jsonschema:"audio tracks to send to the bus"`
	ID       string   `json:"id,omitempty" jsonschema:"bus id, such as voices; default bus_001, ..."`
	Name     string   `json:"name,omitempty" jsonschema:"display name"`
	GainDb   float64  `json:"gainDb,omitempty" jsonschema:"gain in decibels, after the effects"`
	Sequence string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type BusUpdateArgs struct {
	Bus      string   `json:"bus" jsonschema:"bus id"`
	Name     *string  `json:"name,omitempty" jsonschema:"display name"`
	GainDb   *float64 `json:"gainDb,omitempty" jsonschema:"gain in decibels, after the effects"`
	Muted    *bool    `json:"muted,omitempty" jsonschema:"silence all tracks of the bus"`
	Sequence string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type BusArgs struct {
	Bus      string `json:"bus" jsonschema:"bus id"`
	Sequence string `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type BusEffectAddArgs struct {
	Bus      string         `json:"bus" jsonschema:"bus id"`
	Type     string         `json:"type" jsonschema:"audio effect type from the effect list, except those only for clips"`
	Params   map[string]any `json:"params,omitempty" jsonschema:"parameters; missing ones use defaults"`
	ID       string         `json:"id,omitempty" jsonschema:"effect id"`
	Sequence string         `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type BusResult struct {
	Bus    *project.Bus `json:"bus"`
	Tracks []string     `json:"tracks"`
}

func busOf(s *project.Sequence, id string) (*project.Bus, error) {
	if b := s.Bus(id); b != nil {
		return b, nil
	}
	return nil, errs.New(errs.NotFound, "sequence %s has no bus %q", s.ID, id)
}

func busResult(s *project.Sequence, b *project.Bus) BusResult {
	r := BusResult{b, []string{}}
	for _, t := range s.Tracks {
		if t.Bus == b.ID {
			r.Tracks = append(r.Tracks, t.ID)
		}
	}
	return r
}

func (e *edit) bus(seq, id string) (*project.Sequence, *project.Bus, error) {
	s, err := e.Sequence(seq)
	if err != nil {
		return nil, nil, err
	}
	b, err := busOf(s, id)
	return s, b, err
}

func init() {
	define("bus_add", "Add an audio bus: it mixes several tracks, processes them together with effects and gain, and sends the result to the master.", func(e *edit, a BusAddArgs) (BusResult, error) {
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return BusResult{}, err
		}
		if len(a.Tracks) == 0 {
			return BusResult{}, errs.New(errs.Usage, "name the tracks to send to the bus")
		}
		if len(s.Buses) >= maxBuses {
			return BusResult{}, errs.New(errs.Validation, "a sequence can have %d buses", maxBuses)
		}
		tracks, err := heard(s, a.Tracks, nil)
		if err != nil {
			return BusResult{}, err
		}
		if a.ID == "" {
			a.ID = e.P.NewID("bus", nil)
		}
		b := &project.Bus{ID: a.ID, Name: a.Name, GainDb: a.GainDb}
		s.Buses = append(s.Buses, b)
		for _, t := range tracks {
			t.Bus = b.ID
		}
		return busResult(s, b), nil
	})
	define("bus_update", "Change a bus's name, gain or mute. Tracks are moved with track_update.", func(e *edit, a BusUpdateArgs) (BusResult, error) {
		s, b, err := e.bus(a.Sequence, a.Bus)
		if err != nil {
			return BusResult{}, err
		}
		set(&b.Name, a.Name)
		set(&b.GainDb, a.GainDb)
		set(&b.Muted, a.Muted)
		return busResult(s, b), nil
	})
	define("bus_remove", "Remove a bus and its effects. Its tracks go to the master again.", func(e *edit, a BusArgs) (BusResult, error) {
		s, b, err := e.bus(a.Sequence, a.Bus)
		if err != nil {
			return BusResult{}, err
		}
		r := busResult(s, b)
		for _, t := range s.Tracks {
			if t.Bus == b.ID {
				t.Bus = ""
			}
		}
		s.Buses = slices.DeleteFunc(s.Buses, func(x *project.Bus) bool { return x == b })
		return r, nil
	})
	define("bus_effect_add", "Append an effect to a bus, such as one compressor for all voices. effect_update and effect_remove change it.", func(e *edit, a BusEffectAddArgs) (EffectResult, error) {
		_, b, err := e.bus(a.Sequence, a.Bus)
		if err != nil {
			return EffectResult{}, err
		}
		spec, ok := effects.Lookup(a.Type)
		if !ok || spec.Kind != effects.Audio || spec.Clip {
			return EffectResult{}, errs.New(errs.Validation, "a bus cannot have the effect %q", a.Type).WithHint("see effect list for the audio effects; duck and audio-fade are only for clips")
		}
		if err := spec.CheckParams(a.Params); err != nil {
			return EffectResult{}, err
		}
		if a.ID == "" {
			a.ID = e.P.NewID("effect", nil)
		}
		fx := &project.Effect{ID: a.ID, Type: a.Type, Params: a.Params}
		b.Effects = append(b.Effects, fx)
		return EffectResult{Bus: b.ID, Effect: fx}, nil
	})
}
