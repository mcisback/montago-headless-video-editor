package engine

import (
	"path"
	"path/filepath"
	"slices"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

// ClipView is a clip as reported to callers. Ends are exclusive.
type ClipView struct {
	ID        string             `json:"id"`
	Track     string             `json:"track,omitempty"`
	Asset     string             `json:"asset,omitempty"`
	Text      *project.Text      `json:"text,omitempty"`
	Start     int64              `json:"startFrames"`
	End       int64              `json:"endFrames"`
	Duration  int64              `json:"durationFrames"`
	SourceIn  int64              `json:"sourceInFrames"`
	SourceOut int64              `json:"sourceOutFrames"`
	Timecode  string             `json:"timecode"`
	Speed     *rational.Rational `json:"speed,omitempty"`
	Link      string             `json:"link,omitempty"`
	Disabled  bool               `json:"disabled,omitempty"`
	Effects   []*project.Effect  `json:"effects,omitempty"`
}

type ClipsResult struct {
	Clips []ClipView `json:"clips"`
}

func viewClip(p *project.Project, c *project.Clip) ClipView {
	v := ClipView{ID: c.ID, Asset: c.AssetID, Text: c.Text, Start: c.TimelineStartFrames, End: c.End(), Duration: c.DurationFrames,
		SourceIn: c.SourceInFrames, SourceOut: c.SourceOutFrames(), Timecode: rational.Timecode(c.TimelineStartFrames, p.Settings.FrameRate),
		Speed: c.Speed, Link: c.LinkID, Disabled: c.Disabled, Effects: c.Effects}
	if _, t, _ := p.FindClip(c.ID); t != nil {
		v.Track = t.ID
	}
	return v
}

func (e *edit) views(cs []*project.Clip, err error) (ClipsResult, error) {
	r := ClipsResult{Clips: []ClipView{}}
	for _, c := range cs {
		r.Clips = append(r.Clips, viewClip(e.P, c))
	}
	return r, err
}

func (e *edit) frames(s string) (int64, error) {
	return rational.ParseFrames(s, e.P.Settings.FrameRate)
}

// optional parses a time that may be absent.
func (e *edit) optional(s string) (*int64, error) {
	if s == "" {
		return nil, nil
	}
	n, err := e.frames(s)
	return &n, err
}

func findAsset(p *project.Project, ref string) (*project.Asset, error) {
	if a := p.Asset(ref); a != nil {
		return a, nil
	}
	var found *project.Asset
	for _, a := range p.Assets {
		if a.Name == ref || a.Path == filepath.ToSlash(ref) || path.Base(a.Path) == ref {
			if found != nil {
				return nil, errs.New(errs.Conflict, "%q matches assets %s and %s", ref, found.ID, a.ID).WithHint("use the asset id")
			}
			found = a
		}
	}
	if found == nil {
		return nil, errs.New(errs.NotFound, "no asset %q", ref).WithHint("import the file with media import first")
	}
	return found, nil
}

type IDResult struct {
	ID string `json:"id"`
}

type AssetsResult struct {
	Assets []*project.Asset `json:"assets"`
}

type MediaImportArgs struct {
	Paths []string `json:"paths" jsonschema:"media files: video, audio or still images"`
	ID    string   `json:"id,omitempty" jsonschema:"asset id, only when importing one file"`
}

type MediaRelinkArgs struct {
	Asset string `json:"asset" jsonschema:"asset id or file name"`
	Path  string `json:"path,omitempty" jsonschema:"new location; empty re-reads the current file"`
}

type AssetArgs struct {
	Asset string `json:"asset" jsonschema:"asset id or file name"`
}

type SequenceCreateArgs struct {
	ID string `json:"id" jsonschema:"sequence id, such as main"`
}

type TrackAddArgs struct {
	Type     string `json:"type" jsonschema:"video or audio"`
	ID       string `json:"id,omitempty" jsonschema:"track id; default V1, V2, ... or A1, A2, ..."`
	Name     string `json:"name,omitempty" jsonschema:"display name"`
	Sequence string `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type TrackUpdateArgs struct {
	Track    string   `json:"track" jsonschema:"track id"`
	Sequence string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
	Name     *string  `json:"name,omitempty" jsonschema:"display name"`
	Locked   *bool    `json:"locked,omitempty" jsonschema:"refuse edits"`
	Hidden   *bool    `json:"hidden,omitempty" jsonschema:"leave a video track out of the picture"`
	Muted    *bool    `json:"muted,omitempty" jsonschema:"silence an audio track"`
	Solo     *bool    `json:"solo,omitempty" jsonschema:"render only soloed tracks of this type"`
	GainDb   *float64 `json:"gainDb,omitempty" jsonschema:"audio track gain in decibels"`
	Bus      *string  `json:"bus,omitempty" jsonschema:"bus of an audio track; empty for the master"`
}

type TrackArgs struct {
	Track    string `json:"track" jsonschema:"track id"`
	Sequence string `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type ClipAddArgs struct {
	Asset      string `json:"asset" jsonschema:"asset id or file name"`
	Track      string `json:"track" jsonschema:"track id"`
	At         string `json:"at,omitempty" jsonschema:"timeline position such as 2s, 90f or 00:00:02:00; default the end of the track"`
	In         string `json:"in,omitempty" jsonschema:"source in point; default the start"`
	Out        string `json:"out,omitempty" jsonschema:"source out point; default the end of the source"`
	Duration   string `json:"duration,omitempty" jsonschema:"length instead of out; images default to 5s"`
	AudioTrack string `json:"audioTrack,omitempty" jsonschema:"also add the asset's audio to this track, linked so both are edited together"`
	Mode       string `json:"mode,omitempty" jsonschema:"strict (default, fail on overlap), overwrite, or insert (push later clips)"`
	ID         string `json:"id,omitempty" jsonschema:"clip id, useful for referring to the clip later in a transaction"`
	Sequence   string `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type ClipRemoveArgs struct {
	Clip     string `json:"clip" jsonschema:"clip id"`
	Ripple   bool   `json:"ripple,omitempty" jsonschema:"close the gap"`
	Unlinked bool   `json:"unlinked,omitempty" jsonschema:"leave linked clips alone"`
}

type ClipMoveArgs struct {
	Clip     string `json:"clip" jsonschema:"clip id"`
	At       string `json:"at,omitempty" jsonschema:"new timeline position"`
	Track    string `json:"track,omitempty" jsonschema:"new track, of the same type"`
	Mode     string `json:"mode,omitempty" jsonschema:"strict (default), overwrite or insert"`
	Ripple   bool   `json:"ripple,omitempty" jsonschema:"move later clips on the track by the same amount"`
	Unlinked bool   `json:"unlinked,omitempty" jsonschema:"leave linked clips alone"`
}

type ClipTrimArgs struct {
	Clip     string `json:"clip" jsonschema:"clip id"`
	In       string `json:"in,omitempty" jsonschema:"new source in point"`
	Out      string `json:"out,omitempty" jsonschema:"new source out point"`
	Ripple   bool   `json:"ripple,omitempty" jsonschema:"keep the clip's start and shift later clips; otherwise content keeps its timeline position and trimming the head leaves a gap"`
	Unlinked bool   `json:"unlinked,omitempty" jsonschema:"leave linked clips alone"`
}

type ClipSplitArgs struct {
	Clip     string `json:"clip" jsonschema:"clip id"`
	At       string `json:"at" jsonschema:"timeline position inside the clip"`
	Unlinked bool   `json:"unlinked,omitempty" jsonschema:"leave linked clips alone"`
}

type ClipSplitResult struct {
	Left  []ClipView `json:"left"`
	Right []ClipView `json:"right"`
}

type ClipDuplicateArgs struct {
	Clip  string `json:"clip" jsonschema:"clip id"`
	At    string `json:"at,omitempty" jsonschema:"timeline position of the copy; default directly after the clip"`
	Track string `json:"track,omitempty" jsonschema:"track for the copy; default the same"`
	Mode  string `json:"mode,omitempty" jsonschema:"strict (default), overwrite or insert"`
}

type ClipByArgs struct {
	Clip     string `json:"clip" jsonschema:"clip id"`
	By       string `json:"by" jsonschema:"signed amount, such as 10f or -0.5s"`
	Unlinked bool   `json:"unlinked,omitempty" jsonschema:"leave linked clips alone"`
}

type ClipSlideArgs struct {
	Clip string `json:"clip" jsonschema:"clip id"`
	By   string `json:"by" jsonschema:"signed amount, such as 10f or -0.5s"`
}

type ClipSpeedArgs struct {
	Clip     string `json:"clip" jsonschema:"clip id"`
	Speed    string `json:"speed" jsonschema:"factor from 0.1 to 10, such as 2, 0.5 or 24000/25025"`
	Ripple   bool   `json:"ripple,omitempty" jsonschema:"shift later clips to follow the new end"`
	Unlinked bool   `json:"unlinked,omitempty" jsonschema:"leave linked clips alone"`
}

type ClipUpdateArgs struct {
	Clip     string `json:"clip" jsonschema:"clip id"`
	Disabled *bool  `json:"disabled,omitempty" jsonschema:"keep the clip on the timeline but do not render it"`
}

type ClipLinkArgs struct {
	Clips []string `json:"clips" jsonschema:"two or more clip ids to edit together"`
}

type ClipArgs struct {
	Clip string `json:"clip" jsonschema:"clip id"`
}

type EffectAddArgs struct {
	Clip   string         `json:"clip" jsonschema:"clip id"`
	Type   string         `json:"type" jsonschema:"effect type from the effect list"`
	Params map[string]any `json:"params,omitempty" jsonschema:"parameters; missing ones use defaults"`
	ID     string         `json:"id,omitempty" jsonschema:"effect id"`
}

type EffectUpdateArgs struct {
	Effect string         `json:"effect" jsonschema:"effect id"`
	Params map[string]any `json:"params" jsonschema:"parameters to change; null resets one to its default"`
}

type EffectArgs struct {
	Effect string `json:"effect" jsonschema:"effect id"`
}

type EffectResult struct {
	Clip   string          `json:"clip,omitempty"`
	Bus    string          `json:"bus,omitempty"`
	Effect *project.Effect `json:"effect"`
}

type TransitionAddArgs struct {
	From      string `json:"from" jsonschema:"outgoing clip id"`
	To        string `json:"to" jsonschema:"incoming clip id; must start where the outgoing clip ends"`
	Type      string `json:"type" jsonschema:"dissolve, fade-black, wipe-left, ... for video; crossfade for audio"`
	Duration  string `json:"duration" jsonschema:"length, such as 500ms or 15f"`
	Alignment string `json:"alignment,omitempty" jsonschema:"center (default), start or end, relative to the cut; needs unused source media beyond the trimmed ends"`
	ID        string `json:"id,omitempty" jsonschema:"transition id"`
}

type TransitionArgs struct {
	Transition string `json:"transition" jsonschema:"transition id"`
}

type AudioNormalizeArgs struct {
	TargetLufs *float64 `json:"targetLufs,omitempty" jsonschema:"integrated loudness, -60 to -5; default -14"`
	PeakDb     *float64 `json:"peakDb,omitempty" jsonschema:"true-peak ceiling in dBTP, -20 to 0; default -1"`
	Off        bool     `json:"off,omitempty" jsonschema:"disable normalization"`
	Sequence   string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type AudioLimitArgs struct {
	PeakDb   *float64 `json:"peakDb,omitempty" jsonschema:"true-peak ceiling in dBTP, -20 to 0; default -1"`
	Off      bool     `json:"off,omitempty" jsonschema:"remove the limiter"`
	Sequence string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type MasterGainArgs struct {
	GainDb   float64 `json:"gainDb" jsonschema:"master gain in decibels"`
	Sequence string  `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type MarkerAddArgs struct {
	At       string `json:"at" jsonschema:"timeline position"`
	Label    string `json:"label,omitempty" jsonschema:"text"`
	ID       string `json:"id,omitempty" jsonschema:"marker id"`
	Sequence string `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type MarkerArgs struct {
	Marker string `json:"marker" jsonschema:"marker id"`
}

type GapsResult struct {
	Closed []timeline.Gap `json:"closed"`
}

// probeAsset fills an asset from a file.
func (e *edit) probeAsset(a *project.Asset, abs string) error {
	info, typ, err := media.Probe(e.ctx, e.eng.Tools, abs)
	if err != nil {
		return err
	}
	a.Path, a.Type, a.Media = abs, typ, info
	if rel, err := filepath.Rel(filepath.Dir(e.store.Path), abs); err == nil {
		a.Path = rel
	}
	a.Path = filepath.ToSlash(a.Path)
	return nil
}

func (e *edit) effect(id string) (list *[]*project.Effect, i int, owner EffectResult, err error) {
	at := func(l []*project.Effect) int {
		return slices.IndexFunc(l, func(x *project.Effect) bool { return x.ID == id })
	}
	for _, s := range e.P.Sequences {
		for _, b := range s.Buses {
			if i := at(b.Effects); i >= 0 {
				return &b.Effects, i, EffectResult{Bus: b.ID}, nil
			}
		}
		for _, t := range s.Tracks {
			for _, c := range t.Clips {
				if i := at(c.Effects); i >= 0 {
					if t.Locked {
						return nil, 0, owner, errs.New(errs.Conflict, "track %s is locked", t.ID)
					}
					return &c.Effects, i, EffectResult{Clip: c.ID}, nil
				}
			}
		}
	}
	return nil, 0, owner, errs.New(errs.NotFound, "no effect %q", id)
}

func (e *edit) unlockedClip(id string) (*project.Track, *project.Clip, error) {
	_, t, c, err := e.Clip(id)
	if err == nil && t.Locked {
		err = errs.New(errs.Conflict, "track %s is locked", t.ID)
	}
	return t, c, err
}

func init() {
	define("media_import", "Add media files to the project's asset catalogue.", func(e *edit, a MediaImportArgs) (AssetsResult, error) {
		var r AssetsResult
		if len(a.Paths) == 0 || a.ID != "" && len(a.Paths) > 1 {
			return r, errs.New(errs.Usage, "give at least one path, and an id only with a single path")
		}
		for _, p := range a.Paths {
			abs, err := e.eng.Path(p)
			if err != nil {
				return r, err
			}
			as := &project.Asset{ID: a.ID}
			if err := e.probeAsset(as, abs); err != nil {
				return r, err
			}
			if i := slices.IndexFunc(e.P.Assets, func(x *project.Asset) bool { return x.Path == as.Path }); i >= 0 {
				return r, errs.New(errs.Conflict, "%s is already imported as %s", p, e.P.Assets[i].ID).WithHint("use media relink to refresh it")
			}
			if as.ID == "" {
				as.ID = e.P.NewID("asset", nil)
			} else if !project.ValidID(as.ID) || e.P.Asset(as.ID) != nil {
				return r, errs.New(errs.Conflict, "asset id %q is invalid or taken", as.ID)
			}
			e.P.Assets = append(e.P.Assets, as)
			r.Assets = append(r.Assets, as)
		}
		return r, nil
	})
	define("media_relink", "Point an asset at a new file, or refresh its metadata.", func(e *edit, a MediaRelinkArgs) (AssetsResult, error) {
		as, err := findAsset(e.P, a.Asset)
		if err != nil {
			return AssetsResult{}, err
		}
		var abs string
		if a.Path == "" {
			abs, err = e.eng.assetPath(e.store, as)
		} else {
			abs, err = e.eng.Path(a.Path)
		}
		if err != nil {
			return AssetsResult{}, err
		}
		old := as.Media
		if err := e.probeAsset(as, abs); err != nil {
			return AssetsResult{}, err
		}
		if as.Generated != nil && (old == nil || old.Fingerprint != as.Media.Fingerprint) {
			as.Generated = nil // it described another file
		}
		return AssetsResult{[]*project.Asset{as}}, nil
	})
	define("media_remove", "Remove an unused asset from the catalogue. The file is not deleted.", func(e *edit, a AssetArgs) (IDResult, error) {
		as, err := findAsset(e.P, a.Asset)
		if err != nil {
			return IDResult{}, err
		}
		for _, s := range e.P.Sequences {
			for _, t := range s.Tracks {
				for _, c := range t.Clips {
					if c.AssetID == as.ID {
						return IDResult{}, errs.New(errs.Conflict, "asset %s is used by clip %s", as.ID, c.ID)
					}
				}
			}
		}
		e.P.Assets = slices.DeleteFunc(e.P.Assets, func(x *project.Asset) bool { return x == as })
		return IDResult{as.ID}, nil
	})

	define("sequence_create", "Create an empty sequence (timeline).", func(e *edit, a SequenceCreateArgs) (IDResult, error) {
		s, err := e.AddSequence(a.ID)
		if err != nil {
			return IDResult{}, err
		}
		return IDResult{s.ID}, nil
	})
	define("track_add", "Add a track. Later video tracks are drawn on top.", func(e *edit, a TrackAddArgs) (IDResult, error) {
		t, err := e.AddTrack(a.Sequence, a.Type, a.ID, a.Name)
		if err != nil {
			return IDResult{}, err
		}
		return IDResult{t.ID}, nil
	})
	define("track_update", "Change a track's name, lock, visibility, mute, solo, gain or bus.", func(e *edit, a TrackUpdateArgs) (IDResult, error) {
		s, t, err := e.Track(a.Sequence, a.Track)
		if err != nil {
			return IDResult{}, err
		}
		if a.Bus != nil && *a.Bus != "" {
			if _, err := busOf(s, *a.Bus); err != nil {
				return IDResult{}, err
			}
		}
		if t.Type == project.Video && (a.Muted != nil || a.GainDb != nil || a.Bus != nil) || t.Type == project.Audio && a.Hidden != nil {
			return IDResult{}, errs.New(errs.Usage, "muted, gainDb and bus apply to audio tracks, hidden to video tracks")
		}
		set(&t.Name, a.Name)
		set(&t.Locked, a.Locked)
		set(&t.Hidden, a.Hidden)
		set(&t.Muted, a.Muted)
		set(&t.Solo, a.Solo)
		set(&t.GainDb, a.GainDb)
		set(&t.Bus, a.Bus)
		return IDResult{t.ID}, nil
	})
	define("track_remove", "Remove a track and its clips.", func(e *edit, a TrackArgs) (IDResult, error) {
		return IDResult{a.Track}, e.RemoveTrack(a.Sequence, a.Track)
	})
	define("track_close_gaps", "Move clips left so the track has no gaps.", func(e *edit, a TrackArgs) (GapsResult, error) {
		g, err := e.CloseGaps(a.Sequence, a.Track)
		return GapsResult{g}, err
	})

	define("clip_add", "Place an asset, or part of it, on a track.", func(e *edit, a ClipAddArgs) (ClipsResult, error) {
		as, err := findAsset(e.P, a.Asset)
		if err != nil {
			return ClipsResult{}, err
		}
		n := timeline.NewClip{ID: a.ID, AssetID: as.ID, Sequence: a.Sequence, Track: a.Track, AudioTrack: a.AudioTrack, Mode: a.Mode, End: a.At == ""}
		if a.At != "" {
			if n.At, err = e.frames(a.At); err != nil {
				return ClipsResult{}, err
			}
		}
		if a.In != "" {
			if n.In, err = e.frames(a.In); err != nil {
				return ClipsResult{}, err
			}
		}
		if a.Out != "" && a.Duration != "" {
			return ClipsResult{}, errs.New(errs.Usage, "give out or duration, not both")
		}
		if a.Out != "" || a.Duration != "" {
			if n.Duration, err = e.frames(a.Out + a.Duration); err != nil {
				return ClipsResult{}, err
			}
			if a.Out != "" {
				n.Duration -= n.In
			}
			if n.Duration < 1 {
				return ClipsResult{}, errs.New(errs.Validation, "the clip would have no duration")
			}
		}
		if a.AudioTrack == "" && as.Type == project.Video && as.Media != nil && as.Media.Audio != nil {
			if _, t, err := e.Track(a.Sequence, a.Track); err == nil && t.Type == project.Video {
				e.Warnings = append(e.Warnings, "only the picture was added; set audioTrack to add the asset's audio too")
			}
		}
		return e.views(e.AddClip(n))
	})
	define("clip_trim", "Set a clip's source in and out points.", func(e *edit, a ClipTrimArgs) (ClipsResult, error) {
		in, err := e.optional(a.In)
		if err != nil {
			return ClipsResult{}, err
		}
		out, err := e.optional(a.Out)
		if err != nil {
			return ClipsResult{}, err
		}
		return e.views(e.TrimClip(a.Clip, in, out, a.Ripple, a.Unlinked))
	})
	define("clip_split", "Cut a clip in two at a timeline position.", func(e *edit, a ClipSplitArgs) (ClipSplitResult, error) {
		at, err := e.frames(a.At)
		if err != nil {
			return ClipSplitResult{}, err
		}
		l, r, err := e.SplitClip(a.Clip, at, a.Unlinked)
		if err != nil {
			return ClipSplitResult{}, err
		}
		lv, _ := e.views(l, nil)
		rv, _ := e.views(r, nil)
		return ClipSplitResult{lv.Clips, rv.Clips}, nil
	})
	define("clip_move", "Move a clip in time or to another track.", func(e *edit, a ClipMoveArgs) (ClipsResult, error) {
		at, err := e.optional(a.At)
		if err != nil {
			return ClipsResult{}, err
		}
		if at == nil && a.Track == "" {
			return ClipsResult{}, errs.New(errs.Usage, "give a position, a track, or both")
		}
		return e.views(e.MoveClip(a.Clip, at, a.Track, a.Mode, a.Ripple, a.Unlinked))
	})
	define("clip_remove", "Remove a clip from the timeline.", func(e *edit, a ClipRemoveArgs) (ClipsResult, error) {
		return e.views(e.RemoveClip(a.Clip, a.Ripple, a.Unlinked))
	})
	define("clip_duplicate", "Copy a clip with its effects.", func(e *edit, a ClipDuplicateArgs) (ClipsResult, error) {
		at, err := e.optional(a.At)
		if err != nil {
			return ClipsResult{}, err
		}
		c, err := e.DuplicateClip(a.Clip, at, a.Track, a.Mode)
		if err != nil {
			return ClipsResult{}, err
		}
		return e.views([]*project.Clip{c}, nil)
	})
	by := func(f func(*edit, string, int64, bool) ([]*project.Clip, error)) func(*edit, ClipByArgs) (ClipsResult, error) {
		return func(e *edit, a ClipByArgs) (ClipsResult, error) {
			n, err := e.frames(a.By)
			if err != nil {
				return ClipsResult{}, err
			}
			return e.views(f(e, a.Clip, n, a.Unlinked))
		}
	}
	define("clip_slip", "Show a different part of the source without moving the clip.", by(func(e *edit, id string, n int64, u bool) ([]*project.Clip, error) {
		return e.SlipClip(id, n, u)
	}))
	define("clip_roll", "Move the cut between a clip and the next one.", by(func(e *edit, id string, n int64, u bool) ([]*project.Clip, error) {
		return e.RollClip(id, n, u)
	}))
	define("clip_slide", "Move a clip between its neighbours, which are trimmed to fit.", func(e *edit, a ClipSlideArgs) (ClipsResult, error) {
		n, err := e.frames(a.By)
		if err != nil {
			return ClipsResult{}, err
		}
		return e.views(e.SlideClip(a.Clip, n))
	})
	define("clip_speed", "Change a clip's playback speed; audio keeps its pitch.", func(e *edit, a ClipSpeedArgs) (ClipsResult, error) {
		s, err := rational.Parse(a.Speed)
		if err != nil {
			return ClipsResult{}, err
		}
		if !s.Valid() || s.Float() < 0.1 || s.Float() > 10 {
			return ClipsResult{}, errs.New(errs.Validation, "speed must be within 0.1..10")
		}
		return e.views(e.SetSpeed(a.Clip, s, a.Ripple, a.Unlinked))
	})
	define("clip_update", "Enable or disable a clip.", func(e *edit, a ClipUpdateArgs) (ClipsResult, error) {
		_, c, err := e.unlockedClip(a.Clip)
		if err != nil {
			return ClipsResult{}, err
		}
		set(&c.Disabled, a.Disabled)
		return e.views([]*project.Clip{c}, nil)
	})
	define("clip_link", "Link clips so they are edited together.", func(e *edit, a ClipLinkArgs) (IDResult, error) {
		id, err := e.Link(a.Clips)
		return IDResult{id}, err
	})
	define("clip_unlink", "Dissolve the link a clip belongs to.", func(e *edit, a ClipArgs) (IDResult, error) {
		return IDResult{a.Clip}, e.Unlink(a.Clip)
	})

	define("effect_add", "Append an effect to a clip's stack.", func(e *edit, a EffectAddArgs) (EffectResult, error) {
		t, c, err := e.unlockedClip(a.Clip)
		if err != nil {
			return EffectResult{}, err
		}
		spec, ok := effects.Lookup(a.Type)
		if !ok || spec.Kind != t.Type {
			return EffectResult{}, errs.New(errs.Validation, "no %s effect %q", t.Type, a.Type).WithHint("available: %s", effects.Names(effects.List(), t.Type))
		}
		if err := spec.CheckParams(a.Params); err != nil {
			return EffectResult{}, err
		}
		if err := e.importFiles(spec, a.Params, a.Params); err != nil {
			return EffectResult{}, err
		}
		if spec.Unique && slices.ContainsFunc(c.Effects, func(x *project.Effect) bool { return x.Type == a.Type }) {
			return EffectResult{}, errs.New(errs.Conflict, "clip %s already has a %s effect", c.ID, a.Type).WithHint("change it with effect update")
		}
		if a.ID == "" {
			a.ID = e.P.NewID("effect", nil)
		}
		fx := &project.Effect{ID: a.ID, Type: a.Type, Params: a.Params}
		c.Effects = append(c.Effects, fx)
		return EffectResult{Clip: c.ID, Effect: fx}, nil
	})
	define("effect_update", "Change parameters of an effect.", func(e *edit, a EffectUpdateArgs) (EffectResult, error) {
		list, i, r, err := e.effect(a.Effect)
		if err != nil {
			return EffectResult{}, err
		}
		fx := (*list)[i]
		r.Effect = fx
		if fx.Params == nil {
			fx.Params = map[string]any{}
		}
		for k, v := range a.Params {
			if v == nil {
				delete(fx.Params, k)
			} else {
				fx.Params[k] = v
			}
		}
		spec, _ := effects.Lookup(fx.Type)
		if err := spec.CheckParams(fx.Params); err != nil {
			return EffectResult{}, err
		}
		return r, e.importFiles(spec, fx.Params, a.Params)
	})
	define("effect_remove", "Remove an effect.", func(e *edit, a EffectArgs) (EffectResult, error) {
		list, i, r, err := e.effect(a.Effect)
		if err != nil {
			return EffectResult{}, err
		}
		r.Effect = (*list)[i]
		*list = slices.Delete(*list, i, i+1)
		return r, nil
	})

	define("transition_add", "Join two adjacent clips with a transition.", func(e *edit, a TransitionAddArgs) (*project.Transition, error) {
		n, err := e.frames(a.Duration)
		if err != nil {
			return nil, err
		}
		return e.AddTransition(a.ID, a.From, a.To, a.Type, a.Alignment, n)
	})
	define("transition_remove", "Remove a transition.", func(e *edit, a TransitionArgs) (IDResult, error) {
		return IDResult{a.Transition}, e.RemoveTransition(a.Transition)
	})

	define("audio_normalize", "Normalize the mix to a target loudness when rendering: one constant gain, then a true-peak limiter.", func(e *edit, a AudioNormalizeArgs) (*project.Master, error) {
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return nil, err
		}
		if s.Master == nil {
			s.Master = &project.Master{}
		}
		s.Master.Loudness = nil
		if !a.Off {
			l := &project.Loudness{TargetLufs: -14, PeakDb: -1}
			set(&l.TargetLufs, a.TargetLufs)
			set(&l.PeakDb, a.PeakDb)
			s.Master.Loudness = l
		}
		return s.Master, nil
	})
	define("audio_limit", "Keep the peaks of the mix below a ceiling, without changing its loudness otherwise. audio_normalize includes a limiter.", func(e *edit, a AudioLimitArgs) (*project.Master, error) {
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return nil, err
		}
		if s.Master == nil {
			s.Master = &project.Master{}
		}
		s.Master.LimitDb = nil
		if !a.Off {
			db := -1.0
			set(&db, a.PeakDb)
			if db < -20 || db > 0 {
				return nil, errs.New(errs.Usage, "peakDb must be between -20 and 0")
			}
			s.Master.LimitDb = &db
		}
		return s.Master, nil
	})
	define("audio_master_gain", "Set the gain of the whole mix.", func(e *edit, a MasterGainArgs) (*project.Master, error) {
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return nil, err
		}
		if s.Master == nil {
			s.Master = &project.Master{}
		}
		s.Master.GainDb = a.GainDb
		return s.Master, nil
	})

	define("marker_add", "Add a timeline marker.", func(e *edit, a MarkerAddArgs) (*project.Marker, error) {
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return nil, err
		}
		n, err := e.frames(a.At)
		if err != nil {
			return nil, err
		}
		if a.ID == "" {
			a.ID = e.P.NewID("marker", nil)
		}
		m := &project.Marker{ID: a.ID, Frame: n, Label: a.Label}
		s.Markers = append(s.Markers, m)
		slices.SortStableFunc(s.Markers, func(x, y *project.Marker) int { return int(x.Frame - y.Frame) })
		return m, nil
	})
	define("marker_remove", "Remove a marker.", func(e *edit, a MarkerArgs) (IDResult, error) {
		for _, s := range e.P.Sequences {
			if i := slices.IndexFunc(s.Markers, func(m *project.Marker) bool { return m.ID == a.Marker }); i >= 0 {
				s.Markers = slices.Delete(s.Markers, i, i+1)
				return IDResult{a.Marker}, nil
			}
		}
		return IDResult{}, errs.New(errs.NotFound, "no marker %q", a.Marker)
	})
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

// importFiles makes the file parameters named in given relative to the project,
// and checks that the files can be used.
func (e *edit) importFiles(spec effects.Spec, params, given map[string]any) error {
	for _, p := range spec.Params {
		path, ok := given[p.Name].(string)
		if p.Type != "file" || !ok {
			continue
		}
		abs, err := e.eng.Path(path)
		if err != nil {
			return err
		}
		if _, err := render.ReadLUT(abs); err != nil {
			return err
		}
		params[p.Name] = e.relative(abs)
	}
	return nil
}
