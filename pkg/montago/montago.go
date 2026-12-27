// Package montago embeds the Montago editing engine in Go programs.
//
// A Project is a handle to a project file. Every edit is saved atomically as one
// undoable revision; use Apply for several edits in one revision.
package montago

import (
	"context"
	"encoding/json"

	"github.com/mcisback/montago-headless-video-editor/internal/actor"
	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/engine"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
)

type (
	// Rational is an exact fraction, used for frame rates and speeds.
	Rational = rational.Rational
	// Error carries a stable Code. Retrieve it with errors.As.
	Error = errs.Error
	Code  = errs.Code

	Document         = project.Project // the project file's content
	Asset            = project.Asset
	MediaInfo        = project.MediaInfo
	Timeline         = engine.SequenceView
	Clip             = engine.ClipView
	Transition       = project.Transition
	Effect           = project.Effect
	ValidationReport = engine.ValidationReport
	ApplyResult      = engine.ApplyResult
	StepResult       = engine.StepResult

	// Operation is one edit in a transaction; see Op.
	Operation = engine.Call

	MediaImport    = engine.MediaImportArgs
	TrackAdd       = engine.TrackAddArgs
	TrackUpdate    = engine.TrackUpdateArgs
	ClipAdd        = engine.ClipAddArgs
	ClipTrim       = engine.ClipTrimArgs
	ClipSplit      = engine.ClipSplitArgs
	ClipMove       = engine.ClipMoveArgs
	ClipRemove     = engine.ClipRemoveArgs
	EffectAdd      = engine.EffectAddArgs
	TransitionAdd  = engine.TransitionAddArgs
	AudioNormalize = engine.AudioNormalizeArgs

	RemoveRanges      = engine.RemoveRangesArgs
	RemoveSilence     = engine.RemoveSilenceArgs
	AudioDuck         = engine.AudioDuckArgs
	AnimationAdd      = engine.AnimationAddArgs
	BusAdd            = engine.BusAddArgs
	BusEffectAdd      = engine.BusEffectAddArgs
	Bus               = engine.BusResult
	AudioLimit        = engine.AudioLimitArgs
	Ducked            = engine.AudioDuckResult
	RemoveWords       = engine.RemoveWordsArgs
	CaptionFromSpeech = engine.CaptionFromSpeechArgs
	Removed           = engine.RemovedResult

	TranscribeResult = engine.TranscribeResult
	Transcript       = engine.TranscriptView
	ContactSheet     = engine.SheetResult
	CheckReport      = engine.CheckReport
	Finding          = engine.Finding

	Actor        = engine.ActorView
	ActorAdd     = engine.ActorAdd
	ActorChanges = engine.ActorChanges
	Picture      = engine.PictureRequest
	Voice        = actor.Voice
	SpeakRequest = engine.SpeakRequest
	SpeechPlan   = engine.SpeechPlan
	SpeakResult  = engine.SpeakResult
	ProviderList = engine.ProviderList

	Analysis       = media.Analysis
	AnalyzeOptions = media.AnalyzeOptions
	Plan           = render.Plan
	Output         = render.Output
	Progress       = render.Progress
	RenderResult   = render.Result
	EffectSpec     = effects.Spec
	Preset         = render.Preset
)

// Error codes.
const (
	ErrUsage       = errs.Usage
	ErrValidation  = errs.Validation
	ErrNotFound    = errs.NotFound
	ErrConflict    = errs.Conflict
	ErrMedia       = errs.Media
	ErrRender      = errs.Render
	ErrUnsupported = errs.Unsupported
	ErrForbidden   = errs.Forbidden
	ErrCanceled    = errs.Canceled
)

// Project is a handle to a project file. It is safe for concurrent use.
type Project struct {
	eng  *engine.Engine
	path string
}

// ProjectOptions configures NewProject. Zero values mean 1920x1080, 30 fps,
// 48 kHz and ./montago.json.
type ProjectOptions struct {
	Path          string
	Name          string
	Width, Height int
	FPS           Rational
	SampleRate    int
}

// NewProject creates a project file. It fails if the file exists.
func NewProject(o ProjectOptions) (*Project, error) {
	eng, err := engine.New(".")
	if err != nil {
		return nil, err
	}
	_, path, err := eng.Create(engine.CreateOptions{Name: o.Name, Path: o.Path, Width: o.Width, Height: o.Height, FrameRate: o.FPS, SampleRate: o.SampleRate})
	if err != nil {
		return nil, err
	}
	return &Project{eng, path}, nil
}

// Open opens an existing project file or directory.
func Open(path string) (*Project, error) {
	eng, err := engine.New(".")
	if err != nil {
		return nil, err
	}
	_, s, err := eng.Load(path)
	if err != nil {
		return nil, err
	}
	return &Project{eng, s.Path}, nil
}

// Path is the absolute path of the project file.
func (p *Project) Path() string { return p.path }

// Document returns a copy of the current project content.
func (p *Project) Document() (*Document, error) {
	d, _, err := p.eng.Load(p.path)
	return d, err
}

// Timeline describes a sequence; an empty id means the first.
func (p *Project) Timeline(sequence string) (*Timeline, error) {
	return p.eng.Timeline(p.path, sequence)
}

func (p *Project) Validate(ctx context.Context) (*ValidationReport, error) {
	return p.eng.Validate(ctx, p.path)
}

// Op builds an operation for Apply from a name such as "clip_add" and its
// argument struct or a map.
func Op(name string, args any) (Operation, error) { return engine.NewCall(name, args) }

// Apply runs operations atomically as one revision.
func (p *Project) Apply(ctx context.Context, ops ...Operation) (*ApplyResult, error) {
	return p.eng.Apply(ctx, p.path, ops, false)
}

// DryRun is Apply without saving.
func (p *Project) DryRun(ctx context.Context, ops ...Operation) (*ApplyResult, error) {
	return p.eng.Apply(ctx, p.path, ops, true)
}

func one[R any](ctx context.Context, p *Project, name string, args any) (R, error) {
	var zero R
	op, err := Op(name, args)
	if err != nil {
		return zero, err
	}
	r, err := p.Apply(ctx, op)
	if err != nil {
		return zero, err
	}
	return r.Results[0].(R), nil
}

func (p *Project) clips(ctx context.Context, name string, args any) ([]Clip, error) {
	r, err := one[engine.ClipsResult](ctx, p, name, args)
	return r.Clips, err
}

// ImportMedia adds files to the catalogue.
func (p *Project) ImportMedia(ctx context.Context, paths ...string) ([]*Asset, error) {
	r, err := one[engine.AssetsResult](ctx, p, "media_import", MediaImport{Paths: paths})
	return r.Assets, err
}

// AddTrack returns the new track's id.
func (p *Project) AddTrack(ctx context.Context, a TrackAdd) (string, error) {
	r, err := one[engine.IDResult](ctx, p, "track_add", a)
	return r.ID, err
}

// AddClip returns the clip, followed by its linked audio clip if any.
func (p *Project) AddClip(ctx context.Context, a ClipAdd) ([]Clip, error) {
	return p.clips(ctx, "clip_add", a)
}
func (p *Project) TrimClip(ctx context.Context, a ClipTrim) ([]Clip, error) {
	return p.clips(ctx, "clip_trim", a)
}
func (p *Project) MoveClip(ctx context.Context, a ClipMove) ([]Clip, error) {
	return p.clips(ctx, "clip_move", a)
}
func (p *Project) RemoveClip(ctx context.Context, a ClipRemove) ([]Clip, error) {
	return p.clips(ctx, "clip_remove", a)
}

// SplitClip returns the parts before and after the cut, including linked clips.
func (p *Project) SplitClip(ctx context.Context, a ClipSplit) (left, right []Clip, err error) {
	r, err := one[engine.ClipSplitResult](ctx, p, "clip_split", a)
	return r.Left, r.Right, err
}

func (p *Project) AddEffect(ctx context.Context, a EffectAdd) (*Effect, error) {
	r, err := one[engine.EffectResult](ctx, p, "effect_add", a)
	return r.Effect, err
}

// AddAnimation animates a clip by a preset. It writes keyframes on the clip's transform.
func (p *Project) AddAnimation(ctx context.Context, a AnimationAdd) (*Effect, error) {
	r, err := one[engine.EffectResult](ctx, p, "animation_add", a)
	return r.Effect, err
}

func (p *Project) AddTransition(ctx context.Context, a TransitionAdd) (*Transition, error) {
	return one[*project.Transition](ctx, p, "transition_add", a)
}

// AddBus sends audio tracks to a new bus, which processes them together.
func (p *Project) AddBus(ctx context.Context, a BusAdd) (Bus, error) {
	return one[Bus](ctx, p, "bus_add", a)
}

func (p *Project) AddBusEffect(ctx context.Context, a BusEffectAdd) (*Effect, error) {
	r, err := one[engine.EffectResult](ctx, p, "bus_effect_add", a)
	return r.Effect, err
}

// LimitAudio keeps the true peaks of the mix below a ceiling.
func (p *Project) LimitAudio(ctx context.Context, a AudioLimit) error {
	_, err := one[*project.Master](ctx, p, "audio_limit", a)
	return err
}

func (p *Project) NormalizeAudio(ctx context.Context, a AudioNormalize) error {
	_, err := one[*project.Master](ctx, p, "audio_normalize", a)
	return err
}

// DuckAudio lowers music while there is a voice. Repeat it after changing either.
func (p *Project) DuckAudio(ctx context.Context, a AudioDuck) (Ducked, error) {
	return one[Ducked](ctx, p, "audio_duck", a)
}

func (p *Project) Undo() (*StepResult, error) { return p.eng.Undo(p.path) }
func (p *Project) Redo() (*StepResult, error) { return p.eng.Redo(p.path) }

// Analyze runs detectors on an asset, by id or name.
func (p *Project) Analyze(ctx context.Context, asset string, o AnalyzeOptions) (*Analysis, error) {
	return p.eng.Analyze(ctx, p.path, asset, o)
}

// RemoveRanges cuts time out of the whole sequence and closes the gaps.
func (p *Project) RemoveRanges(ctx context.Context, a RemoveRanges) (Removed, error) {
	return one[Removed](ctx, p, "timeline_remove_ranges", a)
}
func (p *Project) RemoveSilence(ctx context.Context, a RemoveSilence) (Removed, error) {
	return one[Removed](ctx, p, "timeline_remove_silence", a)
}

// RemoveWords cuts spoken phrases; the assets need a transcript.
func (p *Project) RemoveWords(ctx context.Context, a RemoveWords) (Removed, error) {
	return one[Removed](ctx, p, "timeline_remove_words", a)
}

// CaptionSpeech adds captions from the transcript and returns the track's id.
func (p *Project) CaptionSpeech(ctx context.Context, a CaptionFromSpeech) (string, error) {
	r, err := one[engine.CaptionTrackResult](ctx, p, "caption_from_speech", a)
	return r.Track, err
}

// TranscribeOptions configures speech recognition; zero values choose an installed
// model and detect the language.
type TranscribeOptions struct {
	Model, Language string
	Force           bool // ignore a stored transcript
}

// Transcribe recognizes an asset's speech with the locally installed Whisper.
func (p *Project) Transcribe(ctx context.Context, asset string, o TranscribeOptions) (*TranscribeResult, error) {
	return p.eng.Transcribe(ctx, engine.TranscribeRequest{Project: p.path, Asset: asset, Model: o.Model, Language: o.Language, Force: o.Force})
}

// TranscriptOptions selects lines. Without an Asset, the transcript is that of the
// timeline, at timeline positions.
type TranscriptOptions struct {
	Asset, Sequence string
	From, To        string
	Words           bool
	Limit           int
}

func (p *Project) Transcript(o TranscriptOptions) (*Transcript, error) {
	return p.eng.Transcript(engine.TranscriptQuery{Project: p.path, Sequence: o.Sequence, Asset: o.Asset, From: o.From, To: o.To, Words: o.Words, Limit: o.Limit})
}

// ContactSheetOptions selects frames of a sequence or, with Asset, of a source.
type ContactSheetOptions struct {
	Asset, Sequence string
	At              []string
	From, To        string
	Count           int
	Shots           bool
	Columns, Width  int
	Output          string // optional; the image is also returned in JPEG
	FramesDir       string
	Overwrite       bool
}

func (p *Project) ContactSheet(ctx context.Context, o ContactSheetOptions) (*ContactSheet, error) {
	return p.eng.ContactSheet(ctx, engine.SheetRequest{Project: p.path, Sequence: o.Sequence, Asset: o.Asset, At: o.At, From: o.From, To: o.To, Count: o.Count,
		Shots: o.Shots, Columns: o.Columns, Width: o.Width, Output: o.Output, Dir: o.FramesDir, Overwrite: o.Overwrite})
}

// CheckOptions selects a range, or File, an export of the whole sequence.
type CheckOptions struct{ Sequence, From, To, File string }

// Check finds technical problems in the project and its rendered result.
func (p *Project) Check(ctx context.Context, o CheckOptions) (*CheckReport, error) {
	return p.eng.Check(ctx, engine.CheckRequest{Project: p.path, Sequence: o.Sequence, From: o.From, To: o.To, File: o.File})
}

// AddActor registers an actor from a picture, in the project's library unless the
// scope is "user".
func (p *Project) AddActor(a ActorAdd) (*Actor, error) {
	a.Project = p.path
	return p.eng.AddActor(a)
}

func (p *Project) actor(name string) engine.ActorQuery {
	return engine.ActorQuery{Project: p.path, Actor: name}
}

// Actors lists the project's and the user's actors.
func (p *Project) Actors() ([]*Actor, error) {
	l, err := p.eng.Actors(p.path, "")
	if err != nil {
		return nil, err
	}
	return l.Actors, nil
}

// Actor finds an actor by id or name, in the project and then in the user's library.
func (p *Project) Actor(name string) (*Actor, error) { return p.eng.Actor(p.actor(name)) }

func (p *Project) UpdateActor(name string, c ActorChanges) (*Actor, error) {
	return p.eng.UpdateActor(p.actor(name), c)
}

// AddReference adds a picture to an actor; primary makes it the one animated by
// default.
func (p *Project) AddReference(name string, r Picture, primary bool) (*Actor, error) {
	return p.eng.AddReference(p.actor(name), r, primary)
}

// SetVoice sets who speaks for an actor; nil removes the voice.
func (p *Project) SetVoice(name string, v *Voice) (*Actor, error) {
	return p.eng.SetVoice(p.actor(name), v)
}

// RemoveActor deletes an actor with all versions and pictures.
func (p *Project) RemoveActor(name string) error {
	_, err := p.eng.RemoveActor(p.actor(name))
	return err
}

// PlanSpeech checks a request and tells which providers it would use and what it
// would send, without generating.
func (p *Project) PlanSpeech(ctx context.Context, r SpeakRequest) (*SpeechPlan, error) {
	r.Project = p.path
	return p.eng.PlanSpeech(ctx, r)
}

// Speak generates footage of an actor speaking and adds it to the catalogue. It
// blocks until the footage is complete or ctx is canceled.
func (p *Project) Speak(ctx context.Context, r SpeakRequest, progress func(Progress)) (*SpeakResult, error) {
	r.Project = p.path
	return p.eng.Speak(ctx, r, progress)
}

// Providers lists what can generate speech and footage on this computer.
func (p *Project) Providers() (*ProviderList, error) { return p.eng.ListProviders(p.path) }

// RenderOptions selects a range and output. From and To are times such as "2s".
type RenderOptions struct {
	Sequence   string
	From, To   string
	Output     Output
	OnProgress func(Progress)
}

func (p *Project) request(o RenderOptions) engine.RenderRequest {
	return engine.RenderRequest{Project: p.path, Sequence: o.Sequence, From: o.From, To: o.To, Output: o.Output}
}

// Plan builds and checks the render graph without rendering.
func (p *Project) Plan(ctx context.Context, o RenderOptions) (*Plan, error) {
	plan, _, err := p.eng.Prepare(ctx, p.request(o))
	return plan, err
}

// Render blocks until the file is complete or ctx is canceled.
func (p *Project) Render(ctx context.Context, o RenderOptions) (*RenderResult, error) {
	return p.eng.Render(ctx, p.request(o), o.OnProgress)
}

// Operations lists operation names with the JSON Schema of their arguments.
func Operations() map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, o := range engine.Ops() {
		b, err := json.Marshal(o.Schema)
		if err != nil {
			panic(err)
		}
		out[o.Name] = b
	}
	return out
}

func Effects() []EffectSpec     { return effects.List() }
func Transitions() []EffectSpec { return effects.Transitions() }
func Presets() []Preset         { return render.Presets() }
