package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/captions"
	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/text"
)

// StyleArgs change a text style; absent fields keep their value.
type StyleArgs struct {
	Font         *string  `json:"font,omitempty" jsonschema:"TTF, OTF or TTC file; empty for the built-in font (Latin, Greek, Cyrillic)"`
	Bold         *bool    `json:"bold,omitempty" jsonschema:"bold built-in font"`
	Size         *float64 `json:"size,omitempty" jsonschema:"font size in project pixels"`
	Color        *string  `json:"color,omitempty" jsonschema:"#rrggbb or #rrggbbaa"`
	Align        *string  `json:"align,omitempty" jsonschema:"left, center or right, for multiple lines"`
	MaxWidth     *float64 `json:"maxWidth,omitempty" jsonschema:"wrap at this fraction of the picture width"`
	LineSpacing  *float64 `json:"lineSpacing,omitempty" jsonschema:"multiple of the font size"`
	OutlineColor *string  `json:"outlineColor,omitempty" jsonschema:"outline color; needs outlineWidth"`
	OutlineWidth *float64 `json:"outlineWidth,omitempty" jsonschema:"outline width in pixels"`
	Background   *string  `json:"background,omitempty" jsonschema:"color of a box behind the text"`
	Padding      *float64 `json:"padding,omitempty" jsonschema:"space between text and box edge in pixels"`
	ShadowColor  *string  `json:"shadowColor,omitempty" jsonschema:"drop shadow color"`
	ShadowX      *float64 `json:"shadowX,omitempty" jsonschema:"shadow offset in pixels"`
	ShadowY      *float64 `json:"shadowY,omitempty" jsonschema:"shadow offset in pixels"`
	ShadowBlur   *float64 `json:"shadowBlur,omitempty" jsonschema:"shadow softness in pixels"`
}

func (a StyleArgs) empty() bool { return a == StyleArgs{} }

// apply changes a style. Fonts are stored relative to the project, like assets.
func (e *edit) applyStyle(s *project.TextStyle, a StyleArgs) error {
	if a.Font != nil && *a.Font != "" {
		abs, err := e.eng.Path(*a.Font)
		if err != nil {
			return err
		}
		s.Font = e.relative(abs)
	} else if a.Font != nil {
		s.Font = ""
	}
	set(&s.Bold, a.Bold)
	set(&s.Size, a.Size)
	set(&s.Color, a.Color)
	set(&s.Align, a.Align)
	set(&s.MaxWidth, a.MaxWidth)
	set(&s.LineSpacing, a.LineSpacing)
	set(&s.OutlineColor, a.OutlineColor)
	set(&s.OutlineWidth, a.OutlineWidth)
	set(&s.Background, a.Background)
	set(&s.Padding, a.Padding)
	set(&s.ShadowColor, a.ShadowColor)
	set(&s.ShadowX, a.ShadowX)
	set(&s.ShadowY, a.ShadowY)
	set(&s.ShadowBlur, a.ShadowBlur)
	return nil
}

func (e *edit) relative(abs string) string {
	if rel, err := filepath.Rel(filepath.Dir(e.store.Path), abs); err == nil {
		abs = rel
	}
	return filepath.ToSlash(abs)
}

// checkText fails early on text the renderer could not draw.
func (e *edit) checkText(content string, s *project.TextStyle) error {
	st := project.TextStyle{}
	if s != nil {
		st = *s
	}
	if st.Font != "" {
		abs, err := e.eng.within(filepath.Dir(e.store.Path), filepath.FromSlash(st.Font))
		if err != nil {
			return err
		}
		st.Font = abs
	}
	return e.fonts.Check(content, st)
}

type TitleAddArgs struct {
	Text     string   `json:"text" jsonschema:"content; line breaks are kept and long lines wrap"`
	Track    string   `json:"track" jsonschema:"video track id"`
	At       string   `json:"at,omitempty" jsonschema:"timeline position; default the end of the track"`
	Duration string   `json:"duration,omitempty" jsonschema:"default 5s"`
	X        *float64 `json:"x,omitempty" jsonschema:"offset of the text's centre from the picture's centre, pixels, right is positive"`
	Y        *float64 `json:"y,omitempty" jsonschema:"offset of the text's centre from the picture's centre, pixels, down is positive"`
	StyleArgs
	Mode     string `json:"mode,omitempty" jsonschema:"strict (default), overwrite or insert"`
	ID       string `json:"id,omitempty" jsonschema:"clip id"`
	Sequence string `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type TitleUpdateArgs struct {
	Clip string  `json:"clip" jsonschema:"title clip id"`
	Text *string `json:"text,omitempty" jsonschema:"new content"`
	StyleArgs
}

type KeyframeAddArgs struct {
	Clip   string  `json:"clip" jsonschema:"clip id"`
	Param  string  `json:"param" jsonschema:"parameter, such as opacity, x, y, scale, rotation, or db for audio gain; effect list marks animatable ones"`
	At     string  `json:"at" jsonschema:"time from the clip's start"`
	Value  float64 `json:"value" jsonschema:"value at that time"`
	Easing string  `json:"easing,omitempty" jsonschema:"toward the next keyframe: linear (default), hold, ease-in, ease-out, ease-in-out or cubic-bezier(x1,y1,x2,y2)"`
	Effect string  `json:"effect,omitempty" jsonschema:"effect id, needed only if several effects of the clip have the parameter; a missing transform, color-correction, blur or gain is added"`
}

type KeyframeRemoveArgs struct {
	Clip   string `json:"clip" jsonschema:"clip id"`
	Param  string `json:"param" jsonschema:"parameter"`
	At     string `json:"at,omitempty" jsonschema:"time from the clip's start; default all of the parameter's keyframes"`
	Effect string `json:"effect,omitempty" jsonschema:"effect id, if ambiguous"`
}

type KeyframeCopyArgs struct {
	From   string `json:"from" jsonschema:"clip to copy animation from"`
	To     string `json:"to" jsonschema:"clip to copy animation to; its keyframes of the same parameters are replaced"`
	Param  string `json:"param,omitempty" jsonschema:"only this parameter"`
	Offset string `json:"offset,omitempty" jsonschema:"shift the copied keyframes in time"`
}

type CaptionTrackResult struct {
	Track string `json:"track"`
	Cues  int    `json:"cues"`
}

type CaptionImportArgs struct {
	Path     string `json:"path" jsonschema:"SRT or WebVTT file, UTF-8"`
	ID       string `json:"id,omitempty" jsonschema:"caption track id; default caption_001, ..."`
	Language string `json:"language,omitempty" jsonschema:"language code such as en or por"`
	Offset   string `json:"offset,omitempty" jsonschema:"shift all cues, such as 2s or -500ms"`
	Mode     string `json:"mode,omitempty" jsonschema:"burn (default) draws into the picture, embed adds a selectable stream, off renders nothing"`
	Sequence string `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type CaptionAddArgs struct {
	Track    string `json:"track,omitempty" jsonschema:"caption track id; default the first, created if missing"`
	Start    string `json:"start" jsonschema:"timeline position"`
	End      string `json:"end" jsonschema:"timeline position, exclusive"`
	Text     string `json:"text" jsonschema:"caption text"`
	Sequence string `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type CaptionUpdateArgs struct {
	Cue   string  `json:"cue" jsonschema:"cue id"`
	Start string  `json:"start,omitempty" jsonschema:"new start"`
	End   string  `json:"end,omitempty" jsonschema:"new end"`
	Text  *string `json:"text,omitempty" jsonschema:"new text"`
}

type CueArgs struct {
	Cue string `json:"cue" jsonschema:"cue id"`
}

type CaptionStyleArgs struct {
	Track    string  `json:"track" jsonschema:"caption track id"`
	Mode     *string `json:"mode,omitempty" jsonschema:"burn, embed or off"`
	Position *string `json:"position,omitempty" jsonschema:"bottom, middle or top"`
	Language *string `json:"language,omitempty" jsonschema:"language code"`
	StyleArgs
}

type CaptionTrackArgs struct {
	Track string `json:"track" jsonschema:"caption track id"`
}

func findCaptions(p *project.Project, id string) (*project.Sequence, *project.CaptionTrack, error) {
	for _, s := range p.Sequences {
		for _, t := range s.Captions {
			if t.ID == id || id == "" {
				return s, t, nil
			}
		}
	}
	if id == "" {
		return nil, nil, errs.New(errs.NotFound, "the project has no captions")
	}
	return nil, nil, errs.New(errs.NotFound, "no caption track %q", id)
}

func findCue(p *project.Project, id string) (*project.CaptionTrack, int, error) {
	for _, s := range p.Sequences {
		for _, t := range s.Captions {
			for i, c := range t.Cues {
				if c.ID == id {
					return t, i, nil
				}
			}
		}
	}
	return nil, 0, errs.New(errs.NotFound, "no cue %q", id)
}

func sortCues(t *project.CaptionTrack) {
	slices.SortStableFunc(t.Cues, func(a, b *project.Cue) int { return int(a.StartFrames - b.StartFrames) })
}

// animated finds the effect of a clip that owns a parameter.
func (e *edit) animated(clip, param, effect string, create bool) (*project.Clip, *project.Effect, error) {
	t, c, err := e.unlockedClip(clip)
	if err != nil {
		return nil, nil, err
	}
	var found []*project.Effect
	for _, fx := range c.Effects {
		if fx.Type == "duck" && effect == "" {
			continue // audio_duck writes it, and would replace manual changes
		}
		spec, _ := effects.Lookup(fx.Type)
		has := slices.ContainsFunc(spec.Params, func(p effects.Param) bool { return p.Name == param && p.Animatable })
		if effect == fx.ID || effect == "" && has {
			found = append(found, fx)
		}
	}
	switch {
	case len(found) == 1:
		return c, found[0], nil
	case len(found) > 1:
		return nil, nil, errs.New(errs.Conflict, "clip %s has several effects with %q", clip, param).WithHint("name one: %s or %s", found[0].ID, found[1].ID)
	case effect != "":
		return nil, nil, errs.New(errs.NotFound, "clip %s has no effect %q", clip, effect)
	case !create:
		return nil, nil, errs.New(errs.NotFound, "clip %s has no animated %q", clip, param)
	}
	spec, ok := effects.AnimatableOwner(t.Type, param)
	if !ok {
		return nil, nil, errs.New(errs.Validation, "no %s effect has an animatable parameter %q", t.Type, param).WithHint("see effect list")
	}
	fx := &project.Effect{ID: e.P.NewID("effect", nil), Type: spec.Type}
	c.Effects = append(c.Effects, fx)
	return c, fx, nil
}

func init() {
	define("title_add", "Place text on a video track. Move, fade or animate it like any clip.", func(e *edit, a TitleAddArgs) (ClipsResult, error) {
		t := &project.Text{Content: a.Text}
		if !a.StyleArgs.empty() {
			t.Style = &project.TextStyle{}
			if err := e.applyStyle(t.Style, a.StyleArgs); err != nil {
				return ClipsResult{}, err
			}
		}
		if strings.TrimSpace(a.Text) == "" {
			return ClipsResult{}, errs.New(errs.Usage, "the text is empty")
		}
		if err := e.checkText(a.Text, t.Style); err != nil {
			return ClipsResult{}, err
		}
		at, err := e.optional(a.At)
		if err != nil {
			return ClipsResult{}, err
		}
		if a.Duration == "" {
			a.Duration = "5s"
		}
		n, err := e.frames(a.Duration)
		if err != nil {
			return ClipsResult{}, err
		}
		c, err := e.AddTitle(a.ID, a.Sequence, a.Track, t, at, n, a.Mode)
		if err != nil {
			return ClipsResult{}, err
		}
		if a.X != nil || a.Y != nil {
			params := map[string]any{}
			if a.X != nil {
				params["x"] = *a.X
			}
			if a.Y != nil {
				params["y"] = *a.Y
			}
			c.Effects = append(c.Effects, &project.Effect{ID: e.P.NewID("effect", nil), Type: "transform", Params: params})
		}
		return e.views([]*project.Clip{c}, nil)
	})
	define("title_update", "Change a title's text or style.", func(e *edit, a TitleUpdateArgs) (ClipsResult, error) {
		_, c, err := e.unlockedClip(a.Clip)
		if err != nil {
			return ClipsResult{}, err
		}
		if c.Text == nil {
			return ClipsResult{}, errs.New(errs.Validation, "clip %s is not a title", c.ID)
		}
		set(&c.Text.Content, a.Text)
		if !a.StyleArgs.empty() {
			if c.Text.Style == nil {
				c.Text.Style = &project.TextStyle{}
			}
			if err := e.applyStyle(c.Text.Style, a.StyleArgs); err != nil {
				return ClipsResult{}, err
			}
		}
		if err := e.checkText(c.Text.Content, c.Text.Style); err != nil {
			return ClipsResult{}, err
		}
		return e.views([]*project.Clip{c}, nil)
	})

	define("keyframe_add", "Animate a parameter: set its value at a time within a clip. Replaces a keyframe at the same frame.", func(e *edit, a KeyframeAddArgs) (EffectResult, error) {
		n, err := e.frames(a.At)
		if err != nil {
			return EffectResult{}, err
		}
		c, fx, err := e.animated(a.Clip, a.Param, a.Effect, true)
		if err != nil {
			return EffectResult{}, err
		}
		if a.Easing == "linear" {
			a.Easing = ""
		}
		if n < 0 || n > c.DurationFrames {
			e.Warnings = append(e.Warnings, "the keyframe lies outside the clip")
		}
		if fx.Keyframes == nil {
			fx.Keyframes = map[string][]*effects.Keyframe{}
		}
		keys := slices.DeleteFunc(fx.Keyframes[a.Param], func(k *effects.Keyframe) bool { return k.Frame == n })
		keys = append(keys, &effects.Keyframe{Frame: n, Value: a.Value, Easing: a.Easing})
		slices.SortFunc(keys, func(x, y *effects.Keyframe) int { return int(x.Frame - y.Frame) })
		fx.Keyframes[a.Param] = keys
		spec, _ := effects.Lookup(fx.Type)
		return EffectResult{Clip: c.ID, Effect: fx}, spec.CheckKeyframes(fx.Keyframes)
	})
	define("keyframe_remove", "Remove one keyframe, or all of a parameter.", func(e *edit, a KeyframeRemoveArgs) (EffectResult, error) {
		at, err := e.optional(a.At)
		if err != nil {
			return EffectResult{}, err
		}
		c, fx, err := e.animated(a.Clip, a.Param, a.Effect, false)
		if err != nil {
			return EffectResult{}, err
		}
		before := len(fx.Keyframes[a.Param])
		keys := slices.DeleteFunc(fx.Keyframes[a.Param], func(k *effects.Keyframe) bool { return at == nil || k.Frame == *at })
		if len(keys) == before {
			return EffectResult{}, errs.New(errs.NotFound, "clip %s has no such keyframe of %q", c.ID, a.Param)
		}
		if fx.Keyframes[a.Param] = keys; len(keys) == 0 {
			delete(fx.Keyframes, a.Param)
		}
		return EffectResult{Clip: c.ID, Effect: fx}, nil
	})
	define("keyframe_copy", "Copy animation from one clip to another.", func(e *edit, a KeyframeCopyArgs) (ClipsResult, error) {
		_, src, err := e.unlockedClip(a.From)
		if err != nil {
			return ClipsResult{}, err
		}
		var offset int64
		if a.Offset != "" {
			if offset, err = e.frames(a.Offset); err != nil {
				return ClipsResult{}, err
			}
		}
		_, dst, err := e.unlockedClip(a.To)
		if err != nil {
			return ClipsResult{}, err
		}
		if src == dst {
			return ClipsResult{}, errs.New(errs.Usage, "from and to are the same clip")
		}
		copied := false
		for _, fx := range src.Effects {
			if fx.Type == "duck" {
				continue // it belongs to the clip's position on the timeline
			}
			names := make([]string, 0, len(fx.Keyframes))
			for name := range fx.Keyframes {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				if a.Param != "" && a.Param != name {
					continue
				}
				_, to, err := e.animated(a.To, name, "", true)
				if err != nil {
					return ClipsResult{}, err
				}
				if to.Keyframes == nil {
					to.Keyframes = map[string][]*effects.Keyframe{}
				}
				var keys []*effects.Keyframe
				for _, k := range fx.Keyframes[name] {
					keys = append(keys, &effects.Keyframe{Frame: k.Frame + offset, Value: k.Value, Easing: k.Easing})
				}
				to.Keyframes[name] = keys
				copied = true
			}
		}
		if !copied {
			return ClipsResult{}, errs.New(errs.NotFound, "clip %s has no matching keyframes", a.From)
		}
		return e.views([]*project.Clip{dst}, nil)
	})

	define("caption_import", "Import captions from an SRT or WebVTT file as a new caption track.", func(e *edit, a CaptionImportArgs) (CaptionTrackResult, error) {
		var none CaptionTrackResult
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return none, err
		}
		abs, err := e.eng.Path(a.Path)
		if err != nil {
			return none, err
		}
		st, err := os.Stat(abs)
		if err != nil || !st.Mode().IsRegular() {
			return none, errs.New(errs.NotFound, "caption file %s does not exist", abs)
		}
		if st.Size() > 16<<20 {
			return none, errs.New(errs.Media, "caption file %s is larger than 16 MiB", abs)
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return none, err
		}
		cues, err := captions.Parse(data)
		if err != nil {
			return none, err
		}
		var offset int64
		if a.Offset != "" {
			if offset, err = e.frames(a.Offset); err != nil {
				return none, err
			}
		}
		t := &project.CaptionTrack{ID: a.ID, Language: a.Language, Mode: a.Mode, Cues: []*project.Cue{}}
		if t.ID == "" {
			t.ID = e.P.NewID("caption", nil)
		}
		fps := e.P.Settings.FrameRate.Rat()
		frame := func(ms int64) int64 {
			return rational.Round(rational.Mul(rational.Quo(rational.Int(ms), rational.Int(1000)), fps)) + offset
		}
		reserved := map[string]bool{}
		dropped := 0
		for _, c := range cues {
			q := &project.Cue{StartFrames: max(0, frame(c.Start)), EndFrames: frame(c.End), Text: c.Text}
			if q.EndFrames <= 0 {
				dropped++
				continue
			}
			q.EndFrames = max(q.EndFrames, q.StartFrames+1)
			if err := e.checkText(q.Text, nil); err != nil {
				if t.Mode != project.CaptionsEmbed && len(reserved) == 0 || errs.From(err).Code == errs.Internal {
					e.Warnings = append(e.Warnings, "captions cannot be burned in with the built-in font: "+err.Error())
					reserved[""] = true // warn once
				}
			}
			q.ID = e.P.NewID("cue", reserved)
			reserved[q.ID] = true
			t.Cues = append(t.Cues, q)
		}
		if dropped > 0 {
			e.Warnings = append(e.Warnings, "captions before the start of the timeline were dropped")
		}
		sortCues(t)
		s.Captions = append(s.Captions, t)
		return CaptionTrackResult{t.ID, len(t.Cues)}, nil
	})
	define("caption_add", "Add a caption.", func(e *edit, a CaptionAddArgs) (*project.Cue, error) {
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return nil, err
		}
		q := &project.Cue{ID: e.P.NewID("cue", nil), Text: a.Text}
		if q.StartFrames, err = e.frames(a.Start); err != nil {
			return nil, err
		}
		if q.EndFrames, err = e.frames(a.End); err != nil {
			return nil, err
		}
		var t *project.CaptionTrack
		if a.Track != "" {
			if _, t, err = findCaptions(e.P, a.Track); err != nil {
				return nil, err
			}
		} else if len(s.Captions) > 0 {
			t = s.Captions[0]
		} else {
			t = &project.CaptionTrack{ID: e.P.NewID("caption", nil), Cues: []*project.Cue{}}
			s.Captions = append(s.Captions, t)
		}
		if t.Mode == "" || t.Mode == project.CaptionsBurn {
			if err := e.checkText(q.Text, t.Style); err != nil {
				return nil, err
			}
		}
		t.Cues = append(t.Cues, q)
		sortCues(t)
		return q, nil
	})
	define("caption_update", "Change a caption's text or timing.", func(e *edit, a CaptionUpdateArgs) (*project.Cue, error) {
		t, i, err := findCue(e.P, a.Cue)
		if err != nil {
			return nil, err
		}
		q := t.Cues[i]
		start, err := e.optional(a.Start)
		if err != nil {
			return nil, err
		}
		end, err := e.optional(a.End)
		if err != nil {
			return nil, err
		}
		set(&q.StartFrames, start)
		set(&q.EndFrames, end)
		set(&q.Text, a.Text)
		if t.Mode == "" || t.Mode == project.CaptionsBurn {
			if err := e.checkText(q.Text, t.Style); err != nil {
				return nil, err
			}
		}
		sortCues(t)
		return q, nil
	})
	define("caption_remove", "Remove a caption.", func(e *edit, a CueArgs) (IDResult, error) {
		t, i, err := findCue(e.P, a.Cue)
		if err != nil {
			return IDResult{}, err
		}
		t.Cues = slices.Delete(t.Cues, i, i+1)
		return IDResult{a.Cue}, nil
	})
	define("caption_style", "Change how a caption track looks and is rendered. The first style change starts from the default look.", func(e *edit, a CaptionStyleArgs) (CaptionTrackResult, error) {
		_, t, err := findCaptions(e.P, a.Track)
		if err != nil {
			return CaptionTrackResult{}, err
		}
		set(&t.Mode, a.Mode)
		set(&t.Position, a.Position)
		set(&t.Language, a.Language)
		if !a.StyleArgs.empty() {
			if t.Style == nil {
				st := text.CaptionStyle(e.P.Settings.Height)
				t.Style = &st
			}
			if err := e.applyStyle(t.Style, a.StyleArgs); err != nil {
				return CaptionTrackResult{}, err
			}
		}
		if t.Mode == "" || t.Mode == project.CaptionsBurn {
			for _, q := range t.Cues {
				if err := e.checkText(q.Text, t.Style); err != nil {
					return CaptionTrackResult{}, err
				}
			}
		}
		return CaptionTrackResult{t.ID, len(t.Cues)}, nil
	})
	define("caption_track_remove", "Remove a caption track.", func(e *edit, a CaptionTrackArgs) (IDResult, error) {
		s, t, err := findCaptions(e.P, a.Track)
		if err != nil {
			return IDResult{}, err
		}
		s.Captions = slices.DeleteFunc(s.Captions, func(x *project.CaptionTrack) bool { return x == t })
		return IDResult{t.ID}, nil
	})
}

// Captions returns a caption track; an empty id means the first.
func (e *Engine) Captions(path, track string) (*project.CaptionTrack, error) {
	p, _, err := e.Load(path)
	if err != nil {
		return nil, err
	}
	_, t, err := findCaptions(p, track)
	return t, err
}

// ExportResult reports a written caption file.
type ExportResult struct {
	Path string `json:"path"`
	Cues int    `json:"cues"`
}

// ExportCaptions writes a caption track as .srt or .vtt.
func (e *Engine) ExportCaptions(_ context.Context, path, track, output string, overwrite bool) (*ExportResult, error) {
	p, _, err := e.Load(path)
	if err != nil {
		return nil, err
	}
	_, t, err := findCaptions(p, track)
	if err != nil {
		return nil, err
	}
	format := strings.ToLower(strings.TrimPrefix(filepath.Ext(output), "."))
	if format != "srt" && format != "vtt" {
		return nil, errs.New(errs.Usage, "captions are written as .srt or .vtt, not %q", output)
	}
	abs, err := e.Path(output)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(abs); err == nil && !overwrite {
		return nil, errs.New(errs.Conflict, "%s already exists", abs).WithHint("set overwrite to replace it")
	}
	ms := func(f int64) int64 {
		return rational.Round(rational.Mul(rational.Seconds(f, p.Settings.FrameRate), rational.Int(1000)))
	}
	var cues []captions.Cue
	for _, c := range t.Cues {
		cues = append(cues, captions.Cue{Start: ms(c.StartFrames), End: ms(c.EndFrames), Text: c.Text})
	}
	return &ExportResult{abs, len(cues)}, project.WriteAtomic(abs, captions.Format(cues, format))
}
