package project

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/schemas"
)

var compiled = sync.OnceValues(func() (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemas.ProjectV1))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("project.json", doc); err != nil {
		return nil, err
	}
	return c.Compile("project.json")
})

// checkSchema validates raw JSON against the published schema.
func checkSchema(data []byte) error {
	s, err := compiled()
	if err != nil {
		return err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return errs.New(errs.Validation, "project is not valid JSON: %s", err)
	}
	var ve *jsonschema.ValidationError
	if err := s.Validate(doc); errors.As(err, &ve) {
		e := errs.New(errs.Validation, "project does not match the schema")
		p := message.NewPrinter(language.English)
		var walk func(*jsonschema.ValidationError)
		walk = func(v *jsonschema.ValidationError) {
			if len(v.Causes) == 0 {
				e.Details = append(e.Details, "/"+strings.Join(v.InstanceLocation, "/")+": "+v.ErrorKind.LocalizedString(p))
			}
			for _, c := range v.Causes {
				walk(c)
			}
		}
		walk(ve)
		return e
	} else if err != nil {
		return err
	}
	return nil
}

var idRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidID reports whether s may be used as an identifier.
func ValidID(s string) bool { return idRE.MatchString(s) }

// Problems checks every invariant the schema cannot express.
func (p *Project) Problems() []string {
	var out []string
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }

	seen := map[string]bool{}
	p.EachID(func(kind, id string) {
		if kind == "link" || kind == "bus" || id == "" { // buses are named within a sequence
			return
		}
		if seen[kind+id] {
			add("duplicate %s id %q", kind, id)
		}
		seen[kind+id] = true
	})
	if !p.Settings.FrameRate.Valid() || p.Settings.FrameRate.Float() > 240 || p.Settings.FrameRate.Float() < 1 {
		add("frame rate %s is outside 1..240", p.Settings.FrameRate)
		return out
	}
	for _, s := range p.Sequences {
		for _, t := range s.Captions {
			for i, c := range t.Cues {
				if c.EndFrames <= c.StartFrames {
					add("caption %s: cue %s ends before it starts", t.ID, c.ID)
				}
				if i > 0 && c.StartFrames < t.Cues[i-1].StartFrames {
					add("caption %s: cue %s is out of order", t.ID, c.ID)
				}
			}
		}
		buses := map[string]bool{}
		for _, b := range s.Buses {
			if buses[b.ID] {
				add("sequence %s: duplicate bus id %q", s.ID, b.ID)
			}
			buses[b.ID] = true
			checkEffects("bus "+b.ID, Audio, b.Effects, add)
			for _, e := range b.Effects {
				if spec, ok := effects.Lookup(e.Type); ok && (spec.Clip || len(e.Keyframes) > 0) {
					add("bus %s: effect %s depends on the time in a clip", b.ID, e.Type)
				}
			}
		}
		tracks := map[string]bool{}
		for _, t := range s.Tracks {
			if tracks[t.ID] {
				add("sequence %s: duplicate track id %q", s.ID, t.ID)
			}
			tracks[t.ID] = true
			if t.Bus != "" && t.Type != Audio {
				add("track %s: only audio tracks go to a bus", t.ID)
			} else if t.Bus != "" && s.Bus(t.Bus) == nil {
				add("track %s refers to unknown bus %q", t.ID, t.Bus)
			}
			for i, c := range t.Clips {
				p.checkClip(t, c, add)
				if i > 0 && c.TimelineStartFrames < t.Clips[i-1].End() {
					add("track %s: clip %s overlaps %s or is out of order", t.ID, c.ID, t.Clips[i-1].ID)
				}
			}
			for _, x := range t.Transitions {
				if err := p.CheckTransition(t, x); err != nil {
					add("transition %s: %s", x.ID, err)
				}
			}
		}
	}
	return out
}

func (p *Project) checkClip(t *Track, c *Clip, add func(string, ...any)) {
	a := p.Asset(c.AssetID)
	if c.Text != nil {
		if t.Type != Video {
			add("clip %s: a title cannot go on an audio track", c.ID)
		}
		if c.Speed != nil {
			add("clip %s: a title has no speed", c.ID)
		}
	} else if a == nil {
		add("clip %s refers to unknown asset %q", c.ID, c.AssetID)
		return
	} else if err := Compatible(a, t.Type); err != nil {
		add("clip %s: %s", c.ID, err)
	}
	if c.TimelineStartFrames < 0 || c.SourceInFrames < 0 || c.DurationFrames < 1 {
		add("clip %s has a negative position or no duration", c.ID)
	}
	if c.Speed != nil && (!c.Speed.Valid() || c.Speed.Float() < 0.1 || c.Speed.Float() > 10) {
		add("clip %s: speed %s is outside 0.1..10", c.ID, c.Speed)
		return
	}
	if limit, ok := p.SourceLimit(a); ok && c.SourceOutFrames() > limit {
		add("clip %s uses source frames up to %d but asset %s has %d", c.ID, c.SourceOutFrames(), a.ID, limit)
	}
	checkEffects("clip "+c.ID, t.Type, c.Effects, add)
}

// checkEffects checks the effects of a clip or bus, named by owner.
func checkEffects(owner, kind string, list []*Effect, add func(string, ...any)) {
	unique := map[string]bool{}
	for _, e := range list {
		spec, ok := effects.Lookup(e.Type)
		switch {
		case !ok:
			add("%s: unknown effect %q", owner, e.Type)
			continue
		case spec.Kind != kind:
			add("%s: %s effect %s on a %s track", owner, spec.Kind, e.Type, kind)
		case spec.Unique && unique[e.Type]:
			add("%s: effect %s may be used once", owner, e.Type)
		}
		unique[e.Type] = true
		if err := spec.CheckParams(e.Params); err != nil {
			add("%s: %s", owner, err)
		}
		if err := spec.CheckKeyframes(e.Keyframes); err != nil {
			add("%s: %s", owner, err)
		}
		if e.Type == "crop" {
			v := spec.Values(e.Params)
			if v.Num("left")+v.Num("right") > 0.95 || v.Num("top")+v.Num("bottom") > 0.95 {
				add("%s: crop removes more than 95%% of the picture", owner)
			}
		}
	}
}

// Compatible reports whether an asset can be used on a track type.
func Compatible(a *Asset, trackType string) error {
	switch {
	case trackType == Video && a.Type == Audio:
		return errs.New(errs.Validation, "asset %s has no picture and cannot go on a video track", a.ID)
	case trackType == Audio && (a.Type == Image || a.Media != nil && a.Media.Audio == nil):
		return errs.New(errs.Validation, "asset %s has no audio and cannot go on an audio track", a.ID)
	}
	return nil
}

// CheckTransition verifies adjacency, length and source handles.
func (p *Project) CheckTransition(t *Track, x *Transition) error {
	spec, ok := effects.LookupTransition(x.Type)
	if !ok || spec.Kind != t.Type {
		return errs.New(errs.Validation, "%q is not a %s transition", x.Type, t.Type).
			WithHint("available: %s", effects.Names(effects.Transitions(), t.Type))
	}
	var from, to *Clip
	for i, c := range t.Clips {
		if c.ID == x.FromClipID && i+1 < len(t.Clips) && t.Clips[i+1].ID == x.ToClipID {
			from, to = c, t.Clips[i+1]
		}
	}
	if from == nil || from.End() != to.TimelineStartFrames {
		return errs.New(errs.Validation, "clips %s and %s are not adjacent on track %s", x.FromClipID, x.ToClipID, t.ID).
			WithHint("the second clip must start on the frame where the first ends")
	}
	if x.DurationFrames < 1 {
		return errs.New(errs.Validation, "duration must be at least one frame")
	}
	before, after := x.Split()
	if limit, ok := p.SourceLimit(p.Asset(from.AssetID)); ok {
		if need := from.SourceInFrames + from.SourceFrames(from.DurationFrames+after); need > limit {
			return errs.New(errs.Validation, "clip %s needs %d more source frames after its out point, %d available",
				from.ID, need-from.SourceOutFrames(), limit-from.SourceOutFrames()).
				WithHint("trim the clip's end, shorten the transition, or use alignment \"end\"")
		}
	}
	if a := p.Asset(to.AssetID); a != nil && a.Type != Image {
		if need := to.SourceFrames(before); need > to.SourceInFrames {
			return errs.New(errs.Validation, "clip %s needs %d source frames before its in point, %d available", to.ID, need, to.SourceInFrames).
				WithHint("trim the clip's start, shorten the transition, or use alignment \"start\"")
		}
	}
	// Transitions at both ends of a clip must not run into each other.
	for _, c := range []*Clip{from, to} {
		var used int64
		others := slices.DeleteFunc(slices.Clone(t.Transitions), func(y *Transition) bool { return y == x })
		for _, y := range append(others, x) {
			b, a := y.Split()
			if y.FromClipID == c.ID {
				used += b
			}
			if y.ToClipID == c.ID {
				used += a
			}
			if y != x && y.FromClipID == x.FromClipID {
				return errs.New(errs.Conflict, "transition %s already joins %s and %s", y.ID, x.FromClipID, x.ToClipID)
			}
		}
		if used > c.DurationFrames {
			return errs.New(errs.Validation, "transitions cover %d frames of clip %s, which lasts %d", used, c.ID, c.DurationFrames)
		}
	}
	return nil
}

// Validate returns a structured error listing all problems.
func (p *Project) Validate() error {
	if ps := p.Problems(); len(ps) > 0 {
		e := errs.New(errs.Validation, "project is invalid: %s", ps[0])
		if len(ps) > 1 {
			e.Details = ps
		}
		return e
	}
	return nil
}

// Encode serializes deterministically: fixed field order, sorted parameters.
func (p *Project) Encode() ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(p)
	return b.Bytes(), err
}

// Decode checks the version and schema, then decodes. It does not run Problems,
// so that a project with semantic errors can still be inspected.
func Decode(data []byte) (*Project, error) {
	var head struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, errs.New(errs.Validation, "project is not valid JSON: %s", err)
	}
	if head.SchemaVersion > SchemaVersion {
		return nil, errs.New(errs.Unsupported, "project uses schema version %d; this build supports up to %d", head.SchemaVersion, SchemaVersion).
			WithHint("upgrade montago")
	}
	// Migrations from older versions run here once version 2 exists.
	if err := checkSchema(data); err != nil {
		return nil, err
	}
	p := &Project{}
	if err := json.Unmarshal(data, p); err != nil {
		return nil, errs.New(errs.Validation, "cannot decode project: %s", err)
	}
	return p, nil
}
