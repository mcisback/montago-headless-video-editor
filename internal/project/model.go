// Package project defines the declarative project format.
package project

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
)

const SchemaVersion = 1

type Project struct {
	SchemaVersion int      `json:"schemaVersion"`
	Name          string   `json:"name"`
	Settings      Settings `json:"settings"`
	// Providers are the project's preferred providers by capability.
	Providers map[string]string `json:"providers,omitempty"`
	Assets    []*Asset          `json:"assets"`
	Sequences []*Sequence       `json:"sequences"`
}

type Settings struct {
	Width      int               `json:"width"`
	Height     int               `json:"height"`
	FrameRate  rational.Rational `json:"frameRate"`
	SampleRate int               `json:"sampleRate"`
}

const (
	Video = "video"
	Audio = "audio"
	Image = "image"
)

type Asset struct {
	ID        string     `json:"id"`
	Name      string     `json:"name,omitempty"`
	Path      string     `json:"path"`
	Type      string     `json:"type"`
	Media     *MediaInfo `json:"media,omitempty"`
	Generated *Generated `json:"generated,omitempty"`
}

// Generated says how a synthetic asset was made.
type Generated struct {
	Kind          string        `json:"kind"`
	Key           string        `json:"key"` // identifies the inputs
	Actor         *ActorRef     `json:"actor,omitempty"`
	Provider      string        `json:"provider"`
	Model         string        `json:"model"`
	Seed          int64         `json:"seed,omitempty"`
	Emotion       string        `json:"emotion,omitempty"`
	Deterministic bool          `json:"deterministic"`
	Speech        *SpeechOrigin `json:"speech,omitempty"`
	Audio         string        `json:"audio,omitempty"` // SHA-256 of the recording
	Created       string        `json:"created"`
	Likeness      string        `json:"likeness,omitempty"`
	Restrictions  []string      `json:"restrictions,omitempty"`
	Attribution   string        `json:"attribution,omitempty"`
}

// ActorRef is an actor as it was when footage was generated.
type ActorRef struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Picture string `json:"picture"` // SHA-256 of the reference
}

// SpeechOrigin describes synthesized speech.
type SpeechOrigin struct {
	Provider   string `json:"provider"`
	Model      string `json:"model,omitempty"`
	Voice      string `json:"voice,omitempty"`
	Text       string `json:"text"`
	Characters int    `json:"characters,omitempty"` // sent to a paid service
}

// MediaInfo is probed at import. Rendering probes again, so it is advisory.
type MediaInfo struct {
	Format      string             `json:"format"`
	Duration    *rational.Rational `json:"duration,omitempty"`
	Fingerprint string             `json:"fingerprint,omitempty"`
	Video       *VideoStream       `json:"video,omitempty"`
	Audio       *AudioStream       `json:"audio,omitempty"`
	// Origin is where source time 0 lies, in seconds after the start FFmpeg reports.
	// It is less than a frame, and is not stored because it depends on the FFmpeg
	// version. Nil means 0.
	Origin *big.Rat `json:"-"`
}

type VideoStream struct {
	Index int    `json:"index"`
	Codec string `json:"codec"`
	// Width and Height are display dimensions: rotation and pixel aspect applied.
	Width        int                `json:"width"`
	Height       int                `json:"height"`
	FrameRate    *rational.Rational `json:"frameRate,omitempty"`
	VariableRate bool               `json:"variableFrameRate,omitempty"`
	PixelFormat  string             `json:"pixelFormat,omitempty"`
	BitDepth     int                `json:"bitDepth,omitempty"`
	ColorSpace   string             `json:"colorSpace,omitempty"`
	Transfer     string             `json:"colorTransfer,omitempty"`
	Primaries    string             `json:"colorPrimaries,omitempty"`
}

type AudioStream struct {
	Index      int    `json:"index"`
	Codec      string `json:"codec"`
	SampleRate int    `json:"sampleRate"`
	Channels   int    `json:"channels"`
}

type Sequence struct {
	ID      string    `json:"id"`
	Tracks  []*Track  `json:"tracks"`
	Markers []*Marker `json:"markers,omitempty"`
	// Buses are mixed from tracks, processed, and then added to the master.
	Buses  []*Bus  `json:"buses,omitempty"`
	Master *Master `json:"master,omitempty"`
	// Captions are drawn above all tracks.
	Captions []*CaptionTrack `json:"captions,omitempty"`
}

// How a caption track is rendered.
const (
	CaptionsBurn  = "burn"  // drawn into the picture
	CaptionsEmbed = "embed" // a selectable subtitle stream
	CaptionsOff   = "off"
)

type CaptionTrack struct {
	ID       string     `json:"id"`
	Language string     `json:"language,omitempty"`
	Mode     string     `json:"mode,omitempty"`     // default burn
	Position string     `json:"position,omitempty"` // bottom (default), middle or top
	Style    *TextStyle `json:"style,omitempty"`
	Cues     []*Cue     `json:"cues"`
}

type Cue struct {
	ID          string `json:"id"`
	StartFrames int64  `json:"startFrames"`
	EndFrames   int64  `json:"endFrames"`
	Text        string `json:"text"`
}

// Text is the content of a title clip.
type Text struct {
	Content string     `json:"content"`
	Style   *TextStyle `json:"style,omitempty"`
}

// TextStyle uses project pixels; zero values mean the defaults noted. Colors are
// #rrggbb or #rrggbbaa.
type TextStyle struct {
	Font         string  `json:"font,omitempty"` // TTF, OTF or TTC file, relative to the project; default the built-in Go font
	Bold         bool    `json:"bold,omitempty"` // built-in font only
	Size         float64 `json:"size,omitempty"` // default 1/18 of the project height
	Color        string  `json:"color,omitempty"`
	Align        string  `json:"align,omitempty"`       // left, center (default) or right
	MaxWidth     float64 `json:"maxWidth,omitempty"`    // wrap at this fraction of the project width; default 0.9
	LineSpacing  float64 `json:"lineSpacing,omitempty"` // default 1.2
	OutlineColor string  `json:"outlineColor,omitempty"`
	OutlineWidth float64 `json:"outlineWidth,omitempty"`
	Background   string  `json:"background,omitempty"`
	Padding      float64 `json:"padding,omitempty"`
	ShadowColor  string  `json:"shadowColor,omitempty"`
	ShadowX      float64 `json:"shadowX,omitempty"`
	ShadowY      float64 `json:"shadowY,omitempty"`
	ShadowBlur   float64 `json:"shadowBlur,omitempty"`
}

// Bus processes the sound of several tracks together.
type Bus struct {
	ID      string    `json:"id"`
	Name    string    `json:"name,omitempty"`
	GainDb  float64   `json:"gainDb,omitempty"`
	Muted   bool      `json:"muted,omitempty"`
	Effects []*Effect `json:"effects,omitempty"`
}

// Bus returns a bus of the sequence, or nil.
func (s *Sequence) Bus(id string) *Bus {
	for _, b := range s.Buses {
		if b.ID == id {
			return b
		}
	}
	return nil
}

// Silent reports whether an audio track is muted, itself or by its bus.
func (s *Sequence) Silent(t *Track) bool {
	b := s.Bus(t.Bus)
	return t.Muted || b != nil && b.Muted
}

// Master holds sequence-wide audio settings.
type Master struct {
	GainDb   float64   `json:"gainDb,omitempty"`
	Loudness *Loudness `json:"loudness,omitempty"`
	// LimitDb is a true-peak ceiling that applies without loudness normalization.
	LimitDb *float64 `json:"limitDb,omitempty"`
}

// Loudness asks the renderer to measure the mix and apply one constant gain.
type Loudness struct {
	TargetLufs float64 `json:"targetLufs"`
	PeakDb     float64 `json:"peakDb"`
}

type Marker struct {
	ID    string `json:"id"`
	Frame int64  `json:"frame"`
	Label string `json:"label,omitempty"`
}

// Track order is compositing order: later video tracks are drawn on top.
type Track struct {
	ID          string        `json:"id"`
	Type        string        `json:"type"`
	Name        string        `json:"name,omitempty"`
	Locked      bool          `json:"locked,omitempty"`
	Hidden      bool          `json:"hidden,omitempty"`
	Muted       bool          `json:"muted,omitempty"`
	Bus         string        `json:"bus,omitempty"` // of an audio track; empty for the master
	Solo        bool          `json:"solo,omitempty"`
	GainDb      float64       `json:"gainDb,omitempty"`
	Clips       []*Clip       `json:"clips"`
	Transitions []*Transition `json:"transitions,omitempty"`
}

// Clip places part of an asset on a track. All values are frames at the project
// frame rate, including SourceInFrames. Speed scales source time only.
type Clip struct {
	ID                  string             `json:"id"`
	AssetID             string             `json:"assetId,omitempty"` // exactly one of AssetID and Text
	Text                *Text              `json:"text,omitempty"`
	LinkID              string             `json:"linkId,omitempty"`
	TimelineStartFrames int64              `json:"timelineStartFrames"`
	SourceInFrames      int64              `json:"sourceInFrames"`
	DurationFrames      int64              `json:"durationFrames"`
	Speed               *rational.Rational `json:"speed,omitempty"`
	Disabled            bool               `json:"disabled,omitempty"`
	Effects             []*Effect          `json:"effects,omitempty"`
}

type Effect struct {
	ID     string         `json:"id,omitempty"`
	Type   string         `json:"type"`
	Params map[string]any `json:"params,omitempty"`
	// Keyframes replace the parameters they name.
	Keyframes map[string][]*effects.Keyframe `json:"keyframes,omitempty"`
}

const (
	AlignCenter = "center"
	AlignStart  = "start"
	AlignEnd    = "end"
)

// Transition overlaps two adjacent clips around their cut, using source media
// beyond the clips' trimmed ends (handles). Clip positions do not change.
type Transition struct {
	ID             string `json:"id"`
	Type           string `json:"type"`
	FromClipID     string `json:"fromClipId"`
	ToClipID       string `json:"toClipId"`
	DurationFrames int64  `json:"durationFrames"`
	Alignment      string `json:"alignment,omitempty"`
}

// Split returns how many frames lie before and after the cut.
func (t *Transition) Split() (before, after int64) {
	switch t.Alignment {
	case AlignStart:
		return 0, t.DurationFrames
	case AlignEnd:
		return t.DurationFrames, 0
	}
	before = t.DurationFrames / 2
	return before, t.DurationFrames - before
}

func (c *Clip) End() int64 { return c.TimelineStartFrames + c.DurationFrames }

// Unbounded reports whether a clip has no source timeline: titles and stills.
func (p *Project) Unbounded(c *Clip) bool {
	a := p.Asset(c.AssetID)
	return c.Text != nil || a != nil && a.Type == Image
}

// ShiftKeyframes moves all animation relative to the clip's start.
func (c *Clip) ShiftKeyframes(by int64) {
	for _, e := range c.Effects {
		for _, keys := range e.Keyframes {
			for _, k := range keys {
				k.Frame += by
			}
		}
	}
}

func (c *Clip) SpeedRat() *big.Rat {
	if c.Speed == nil {
		return rational.Int(1)
	}
	return c.Speed.Rat()
}

// SourceFrames converts clip frames to source frames, rounded to nearest.
func (c *Clip) SourceFrames(n int64) int64 {
	return rational.Round(rational.Mul(rational.Int(n), c.SpeedRat()))
}

// SourceOutFrames is the exclusive end of the used source range.
func (c *Clip) SourceOutFrames() int64 { return c.SourceInFrames + c.SourceFrames(c.DurationFrames) }

func (s *Sequence) Duration() int64 {
	var end int64
	for _, t := range s.Tracks {
		if n := len(t.Clips); n > 0 {
			end = max(end, t.Clips[n-1].End())
		}
	}
	return end
}

func (s *Sequence) Track(id string) *Track {
	for _, t := range s.Tracks {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func (p *Project) Asset(id string) *Asset {
	for _, a := range p.Assets {
		if a.ID == id {
			return a
		}
	}
	return nil
}

func (p *Project) Sequence(id string) *Sequence {
	for _, s := range p.Sequences {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// FindClip locates a clip; clip IDs are unique within a project.
func (p *Project) FindClip(id string) (*Sequence, *Track, *Clip) {
	for _, s := range p.Sequences {
		for _, t := range s.Tracks {
			for _, c := range t.Clips {
				if c.ID == id {
					return s, t, c
				}
			}
		}
	}
	return nil, nil, nil
}

// SourceLimit is the asset length in project frames; ok is false when unbounded
// (images) or unknown (not probed).
func (p *Project) SourceLimit(a *Asset) (frames int64, ok bool) {
	if a == nil || a.Type == Image || a.Media == nil || a.Media.Duration == nil {
		return 0, false
	}
	// Containers round durations; a millisecond must not cost a frame.
	d := rational.Add(a.Media.Duration.Rat(), big.NewRat(1, 1000))
	return rational.Floor(rational.Mul(d, p.Settings.FrameRate.Rat())), true
}

// EachID visits every identifier in the project.
func (p *Project) EachID(f func(kind, id string)) {
	for _, a := range p.Assets {
		f("asset", a.ID)
	}
	for _, s := range p.Sequences {
		f("sequence", s.ID)
		for _, m := range s.Markers {
			f("marker", m.ID)
		}
		for _, b := range s.Buses {
			f("bus", b.ID)
			for _, e := range b.Effects {
				f("effect", e.ID)
			}
		}
		for _, t := range s.Captions {
			f("caption", t.ID)
			for _, c := range t.Cues {
				f("cue", c.ID)
			}
		}
		for _, t := range s.Tracks {
			for _, c := range t.Clips {
				f("clip", c.ID)
				f("link", c.LinkID)
				for _, e := range c.Effects {
					f("effect", e.ID)
				}
			}
			for _, x := range t.Transitions {
				f("transition", x.ID)
			}
		}
	}
}

// NewID returns the next free "<prefix>_NNN" identifier for a kind, also avoiding
// the reserved ids.
func (p *Project) NewID(kind string, reserved map[string]bool) string {
	prefix := map[string]string{"effect": "fx", "transition": "tr"}[kind]
	if prefix == "" {
		prefix = kind
	}
	top := 0
	p.EachID(func(k, id string) {
		var n int
		if rest, ok := strings.CutPrefix(id, prefix+"_"); ok && k == kind {
			if _, err := fmt.Sscanf(rest, "%d", &n); err == nil {
				top = max(top, n)
			}
		}
	})
	for {
		top++
		if id := fmt.Sprintf("%s_%03d", prefix, top); !reserved[id] {
			return id
		}
	}
}
