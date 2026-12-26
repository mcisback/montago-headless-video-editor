// Package engine is the application layer shared by the CLI, MCP server and SDK.
package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/provider"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

type Engine struct {
	Tools *ffmpeg.Tools
	// Base resolves relative paths given by the caller.
	Base string
	// Root, when set, confines every path to a directory.
	Root string
	// UserActors gives access to the user's actors besides those of the project.
	UserActors bool
	// Providers replaces the providers configured by the user.
	Providers *provider.Registry
}

// New returns an engine without path restrictions, relative to base.
func New(base string) (*Engine, error) {
	abs, err := filepath.Abs(base)
	return &Engine{Tools: ffmpeg.Find(), Base: abs, UserActors: true}, err
}

// NewConfined returns an engine that cannot touch files outside root.
func NewConfined(root string) (*Engine, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, errs.New(errs.NotFound, "workspace %s does not exist", root)
	}
	return &Engine{Tools: ffmpeg.Find(), Base: abs, Root: abs}, nil
}

// Path resolves a caller's path and enforces the workspace boundary.
func (e *Engine) Path(path string) (string, error) { return e.within(e.Base, path) }

func (e *Engine) within(base, path string) (string, error) {
	if path == "" || strings.ContainsRune(path, 0) {
		return "", errs.New(errs.Usage, "invalid empty path")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	path = filepath.Clean(path)
	if e.Root == "" {
		return path, nil
	}
	// Resolve links in the longest existing prefix; the rest does not exist yet.
	real, rest := path, ""
	for {
		r, err := filepath.EvalSymlinks(real)
		if err == nil {
			real = filepath.Join(r, rest)
			break
		}
		if _, lerr := os.Lstat(real); lerr == nil {
			return "", errs.New(errs.Forbidden, "%s is a broken link", path)
		}
		parent := filepath.Dir(real)
		if parent == real {
			return "", err
		}
		rest, real = filepath.Join(filepath.Base(real), rest), parent
	}
	if rel, err := filepath.Rel(e.Root, real); err != nil || !filepath.IsLocal(rel) {
		return "", errs.New(errs.Forbidden, "%s is outside the workspace", path).WithHint("use paths inside %s", e.Root)
	}
	return real, nil
}

// Store opens the project at path: a file, a directory, or "" for the default.
func (e *Engine) Store(path string) (project.Store, error) {
	if path == "" {
		path = project.DefaultFile
	}
	abs, err := e.Path(path)
	if err != nil {
		return project.Store{}, err
	}
	if st, err := os.Stat(abs); err == nil && st.IsDir() {
		abs = filepath.Join(abs, project.DefaultFile)
	}
	if filepath.Ext(abs) != ".json" {
		return project.Store{}, errs.New(errs.Usage, "project files must end in .json: %s", abs)
	}
	return project.Store{Path: abs}, nil
}

func (e *Engine) assetPath(s project.Store, a *project.Asset) (string, error) {
	return e.within(filepath.Dir(s.Path), filepath.FromSlash(a.Path))
}

// CreateOptions configures a new project.
type CreateOptions struct {
	Name       string
	Path       string
	Width      int
	Height     int
	FrameRate  rational.Rational
	SampleRate int
}

func (e *Engine) Create(o CreateOptions) (*project.Project, string, error) {
	s, err := e.Store(o.Path)
	if err != nil {
		return nil, "", err
	}
	if o.Width == 0 && o.Height == 0 {
		o.Width, o.Height = 1920, 1080
	}
	if o.FrameRate.Num == 0 {
		o.FrameRate = rational.Rational{Num: 30, Den: 1}
	}
	if o.SampleRate == 0 {
		o.SampleRate = 48000
	}
	p := &project.Project{SchemaVersion: project.SchemaVersion, Name: o.Name,
		Settings: project.Settings{Width: o.Width, Height: o.Height, FrameRate: o.FrameRate, SampleRate: o.SampleRate},
		Assets:   []*project.Asset{}, Sequences: []*project.Sequence{}}
	data, err := p.Encode()
	if err != nil {
		return nil, "", err
	}
	if _, err := project.Decode(data); err != nil { // schema limits
		return nil, "", err
	}
	if err := p.Validate(); err != nil {
		return nil, "", err
	}
	return p, s.Path, s.Create(p)
}

func (e *Engine) Load(path string) (*project.Project, project.Store, error) {
	s, err := e.Store(path)
	if err != nil {
		return nil, s, err
	}
	p, err := s.Load()
	return p, s, err
}

// ValidationReport lists everything wrong with a project.
type ValidationReport struct {
	Valid    bool     `json:"valid"`
	Problems []string `json:"problems"`
}

// Validate checks structure and that media files exist and are unchanged.
func (e *Engine) Validate(ctx context.Context, path string) (*ValidationReport, error) {
	p, s, err := e.Load(path)
	if err != nil {
		return nil, err
	}
	r := &ValidationReport{Problems: append([]string{}, p.Problems()...)}
	bad, err := e.checkMedia(ctx, p, s)
	if err != nil {
		return nil, err
	}
	for _, x := range bad {
		r.Problems = append(r.Problems, "asset "+x.asset+": "+x.err.Error())
	}
	r.Valid = len(r.Problems) == 0
	return r, nil
}

type badAsset struct {
	asset   string
	err     error
	changed bool // usable, but not the file that was imported
}

func (e *Engine) checkMedia(ctx context.Context, p *project.Project, s project.Store) ([]badAsset, error) {
	var out []badAsset
	for _, a := range p.Assets {
		changed := false
		abs, err := e.assetPath(s, a)
		if err == nil {
			var info *project.MediaInfo
			info, _, err = media.Probe(ctx, e.Tools, abs)
			if err == nil && a.Media != nil && a.Media.Fingerprint != "" && a.Media.Fingerprint != info.Fingerprint {
				changed, err = true, errs.New(errs.Media, "%s changed since import; run media relink to refresh it", a.Path)
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			out = append(out, badAsset{a.ID, err, changed})
		}
	}
	return out, nil
}

// StepResult reports an undo or redo.
type StepResult struct {
	Revision int    `json:"revision"`
	Label    string `json:"label"`
}

func (e *Engine) Undo(path string) (*StepResult, error) { return e.step(path, -1) }
func (e *Engine) Redo(path string) (*StepResult, error) { return e.step(path, 1) }

func (e *Engine) step(path string, dir int) (*StepResult, error) {
	s, err := e.Store(path)
	if err != nil {
		return nil, err
	}
	r, err := s.Step(dir)
	if err != nil {
		return nil, err
	}
	_, cur, err := s.History()
	return &StepResult{cur, r.Label}, err
}

// Inspect probes a media file.
func (e *Engine) Inspect(ctx context.Context, path string) (*project.MediaInfo, string, error) {
	abs, err := e.Path(path)
	if err != nil {
		return nil, "", err
	}
	return media.Probe(ctx, e.Tools, abs)
}

// Analyze runs detectors on an asset (by ID or name) or, failing that, a file.
// Frames are at the project frame rate. Results for a project are kept until the
// file changes.
func (e *Engine) Analyze(ctx context.Context, projectPath, target string, o media.AnalyzeOptions) (*media.Analysis, error) {
	fps := rational.Rational{Num: 30, Den: 1}
	abs := ""
	var store *project.Store
	p, s, err := e.Load(projectPath)
	if err == nil {
		store = &s
		fps = p.Settings.FrameRate
		if a, aerr := findAsset(p, target); aerr == nil {
			if abs, err = e.assetPath(s, a); err != nil {
				return nil, err
			}
		}
	} else if errs.From(err).Code != errs.NotFound {
		return nil, err
	}
	if abs == "" {
		if abs, err = e.Path(target); err != nil {
			return nil, err
		}
	}
	return e.analyze(ctx, store, abs, fps, o)
}

func (e *Engine) analyze(ctx context.Context, store *project.Store, abs string, fps rational.Rational, o media.AnalyzeOptions) (*media.Analysis, error) {
	cached := ""
	if store != nil {
		key, err := contentKey(abs)
		if err != nil {
			return nil, err
		}
		cached = cacheFile(*store, "analysis", key, fps, o)
		var a media.Analysis
		if readCache(cached, &a) {
			return &a, nil
		}
	}
	info, _, err := media.Probe(ctx, e.Tools, abs)
	if err != nil {
		return nil, err
	}
	if len(o.Kinds) == 0 {
		if info.Audio != nil {
			o.Kinds = append(o.Kinds, "silence", "loudness")
		}
		if info.Video != nil {
			o.Kinds = append(o.Kinds, "scenes", "black", "freeze")
		}
	}
	if o.SilenceDb == 0 {
		o.SilenceDb = -40
	}
	if o.MinSeconds == 0 {
		o.MinSeconds = 0.5
	}
	if o.SceneScore == 0 {
		o.SceneScore = 0.3
	}
	if o.SilenceDb > 0 || o.SilenceDb < -100 || o.MinSeconds < 0.01 || o.MinSeconds > 3600 || o.SceneScore < 0 || o.SceneScore > 1 {
		return nil, errs.New(errs.Usage, "analysis thresholds out of range").WithHint("silence -100..0 dB, minimum 0.01..3600 s, scene score 0..1")
	}
	a, err := media.Analyze(ctx, e.Tools, abs, info, fps, o)
	if err == nil && cached != "" {
		err = writeCache(cached, a)
	}
	return a, err
}

// RenderRequest selects what to render and how. From and To are times.
type RenderRequest struct {
	Project  string
	Sequence string
	From, To string
	Output   render.Output
}

// Prepare builds and preflights a plan. The plan is a snapshot: later edits do
// not affect it.
func (e *Engine) Prepare(ctx context.Context, r RenderRequest) (*render.Plan, render.Output, error) {
	p, s, err := e.Load(r.Project)
	if err != nil {
		return nil, r.Output, err
	}
	seq, err := (&timeline.Editor{P: p}).Sequence(r.Sequence)
	if err != nil {
		return nil, r.Output, err
	}
	var rng render.Range
	for _, v := range []struct {
		in  string
		out *int64
	}{{r.From, &rng.From}, {r.To, &rng.To}} {
		if v.in != "" {
			if *v.out, err = rational.ParseFrames(v.in, p.Settings.FrameRate); err != nil {
				return nil, r.Output, err
			}
		}
	}
	if r.To != "" && rng.To <= rng.From {
		return nil, r.Output, errs.New(errs.Usage, "the range ends before it starts")
	}
	plan, err := render.BuildPlan(p, seq, rng, func(path string) (string, error) { return e.within(filepath.Dir(s.Path), filepath.FromSlash(path)) })
	if err != nil {
		return nil, r.Output, err
	}
	if r.Output.Path != "" {
		if r.Output.Path, err = e.Path(r.Output.Path); err != nil {
			return nil, r.Output, err
		}
	}
	return plan, r.Output, render.Preflight(ctx, e.Tools, plan)
}

func (e *Engine) Render(ctx context.Context, r RenderRequest, report func(render.Progress)) (*render.Result, error) {
	plan, out, err := e.Prepare(ctx, r)
	if err != nil {
		return nil, err
	}
	return render.Run(ctx, e.Tools, plan, out, report)
}

// ExportFrame writes one frame as PNG.
func (e *Engine) ExportFrame(ctx context.Context, projectPath, sequence, at, output string, overwrite bool) (*render.Result, error) {
	p, _, err := e.Load(projectPath)
	if err != nil {
		return nil, err
	}
	n, err := rational.ParseFrames(at, p.Settings.FrameRate)
	if err != nil {
		return nil, err
	}
	f := func(n int64) string { return rational.Int(n).Num().String() + "f" }
	return e.Render(ctx, RenderRequest{Project: projectPath, Sequence: sequence, From: f(n), To: f(n + 1),
		Output: render.Output{Path: output, Preset: "png", Overwrite: overwrite}}, nil)
}
