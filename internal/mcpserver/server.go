// Package mcpserver exposes the engine over the Model Context Protocol.
package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mcisback/montago-headless-video-editor/docs"
	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/engine"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
	"github.com/mcisback/montago-headless-video-editor/schemas"
)

type Options struct {
	Transport string
	Listen    string
	Workspace string
	Token     string
	Parallel  int
	// UserActors lets clients use the user's actors, not only those of the project.
	UserActors bool
	Log        io.Writer
}

// Serve runs until ctx ends or the stdio client disconnects. Running renders
// are canceled on exit.
func Serve(ctx context.Context, o Options) error {
	eng, err := engine.NewConfined(o.Workspace)
	if err != nil {
		return err
	}
	eng.UserActors = o.UserActors
	jobs := engine.NewJobs(eng, o.Parallel)
	defer jobs.Close()
	log := slog.New(slog.NewTextHandler(o.Log, nil))
	s := New(eng, jobs, log)
	switch o.Transport {
	case "stdio":
		err := s.Run(ctx, &mcp.StdioTransport{})
		if ctx.Err() != nil || errors.Is(err, io.EOF) {
			return nil
		}
		return err
	case "http":
		return serveHTTP(ctx, s, o, log)
	}
	return errs.New(errs.Usage, "unknown transport %q", o.Transport).WithHint("use stdio or http")
}

func serveHTTP(ctx context.Context, s *mcp.Server, o Options, log *slog.Logger) error {
	host, _, err := net.SplitHostPort(o.Listen)
	if err != nil {
		return errs.New(errs.Usage, "invalid listen address %q", o.Listen)
	}
	ip := net.ParseIP(host)
	if loopback := host == "localhost" || ip != nil && ip.IsLoopback(); !loopback && o.Token == "" {
		return errs.New(errs.Forbidden, "refusing to listen on %s without authentication", o.Listen).
			WithHint("set MONTAGO_MCP_TOKEN, or listen on 127.0.0.1")
	}
	l, err := net.Listen("tcp", o.Listen)
	if err != nil {
		return errs.New(errs.Conflict, "cannot listen on %s: %s", o.Listen, err)
	}
	srv := &http.Server{Handler: Handler(s, o.Token), ReadHeaderTimeout: 10 * time.Second}
	log.Info("serving MCP", "url", "http://"+l.Addr().String()+"/mcp", "workspace", o.Workspace)
	stop := context.AfterFunc(ctx, func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(c) != nil {
			srv.Close()
		}
	})
	defer stop()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Handler serves Streamable HTTP at /mcp. Cross-origin browser requests are
// refused; a non-empty token is required as a bearer token.
func Handler(s *mcp.Server, token string) http.Handler {
	h := http.Handler(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	h = http.NewCrossOriginProtection().Handler(h)
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if token != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
	return mux
}

const instructions = `Montago edits video projects. Typical flow: project_create, media_import, track_add, clip_add, effect_add, transition_add, timeline_inspect, render_start, render_status.
Paths are relative to the workspace. Times need a unit: 90f, 1.5s, 500ms, 1m30s or HH:MM:SS:FF. Positions are timeline time; in and out points are source time.
Use transaction_apply for several edits at once.
Review before delivering: contact_sheet shows many frames at once, of a source or of the edit, render_export_frame one in detail, and render_check finds technical problems. Correct them and check again.
Speech: media_transcribe, then transcript_inspect to read it, timeline_remove_words and timeline_remove_silence to cut it, caption_from_speech to caption it.
Actors: avatar_add registers a character from a picture, avatar_speak makes footage of it speaking as an ordinary asset for clip_add. Ask the user whether a person's likeness may be used; never assume it. Read montago://docs/editing for the editing model.`

type server struct {
	eng  *engine.Engine
	jobs *engine.Jobs
	log  *slog.Logger
	*mcp.Server
}

// New builds a server with all tools, resources and prompts.
func New(eng *engine.Engine, jobs *engine.Jobs, log *slog.Logger) *mcp.Server {
	s := &server{eng, jobs, log, mcp.NewServer(&mcp.Implementation{Name: "montago", Version: engine.Version},
		&mcp.ServerOptions{Instructions: instructions, Logger: log})}
	for _, op := range engine.Ops() {
		s.addOp(op)
	}
	s.addTools()
	s.addAvatarTools()
	s.addResources()
	s.addPrompts()
	return s.Server
}

// reply encodes a value as structured content plus its text form.
func reply(v any) *mcp.CallToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		return failure(err)
	}
	return &mcp.CallToolResult{StructuredContent: json.RawMessage(b), Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}
}

func failure(err error) *mcp.CallToolResult {
	r := reply(map[string]any{"error": errs.From(err)})
	r.IsError = true
	return r
}

func ptr[T any](v T) *T { return &v }

var projectProp = &jsonschema.Schema{Type: "string", Description: "project file or directory in the workspace; default montago.json"}

// addOp registers an editing operation with its generated schema, plus the
// project and dryRun arguments.
func (s *server) addOp(op *engine.Op) {
	schema := *op.Schema
	schema.Properties = maps.Clone(schema.Properties)
	schema.Properties["project"] = projectProp
	schema.Properties["dryRun"] = &jsonschema.Schema{Type: "boolean", Description: "check and return the result without saving"}
	s.Server.AddTool(&mcp.Tool{Name: op.Name, Description: op.Description, InputSchema: &schema,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := map[string]json.RawMessage{}
			if len(req.Params.Arguments) > 0 {
				if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
					return failure(errs.New(errs.Usage, "arguments must be a JSON object")), nil
				}
			}
			var path string
			var dry bool
			for name, dst := range map[string]any{"project": &path, "dryRun": &dry} {
				if raw, ok := args[name]; ok {
					if err := json.Unmarshal(raw, dst); err != nil {
						return failure(errs.New(errs.Usage, "argument %s has the wrong type", name)), nil
					}
					delete(args, name)
				}
			}
			call, err := engine.NewCall(op.Name, args)
			if err != nil {
				return failure(err), nil
			}
			r, err := s.eng.Apply(ctx, path, []engine.Call{call}, dry)
			if err != nil {
				return failure(err), nil
			}
			out := map[string]any{"revision": r.Revision, "result": r.Results[0]}
			if dry {
				out["dryRun"] = true
			}
			if len(r.Warnings) > 0 {
				out["warnings"] = r.Warnings
			}
			return reply(out), nil
		})
}

// tool registers a non-editing tool.
func tool[A any](s *server, name, desc string, readOnly bool, f func(context.Context, A) (any, error)) {
	mcp.AddTool(s.Server, &mcp.Tool{Name: name, Description: desc,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, a A) (*mcp.CallToolResult, any, error) {
			v, err := f(ctx, a)
			if err != nil {
				return failure(err), nil, nil
			}
			if r, ok := v.(*mcp.CallToolResult); ok {
				return r, nil, nil
			}
			return reply(v), nil, nil
		})
}

type projectArg struct {
	Project string `json:"project,omitempty" jsonschema:"project file or directory in the workspace; default montago.json"`
}

type createArgs struct {
	projectArg
	Name       string `json:"name" jsonschema:"project name"`
	Width      int    `json:"width,omitempty" jsonschema:"frame width; default 1920"`
	Height     int    `json:"height,omitempty" jsonschema:"frame height; default 1080"`
	FrameRate  string `json:"frameRate,omitempty" jsonschema:"such as 25, 29.97 or 30000/1001; default 30"`
	SampleRate int    `json:"sampleRate,omitempty" jsonschema:"default 48000"`
}

type sequenceArgs struct {
	projectArg
	Sequence string `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type analyzeArgs struct {
	projectArg
	Asset      string   `json:"asset" jsonschema:"asset id, asset name or file path"`
	Kinds      []string `json:"kinds,omitempty" jsonschema:"any of silence, loudness, scenes, black, freeze; default all that apply"`
	SilenceDb  float64  `json:"silenceDb,omitempty" jsonschema:"silence threshold in dBFS; default -40"`
	MinSeconds float64  `json:"minSeconds,omitempty" jsonschema:"shortest range to report; default 0.5"`
	SceneScore float64  `json:"sceneScore,omitempty" jsonschema:"scene change threshold 0..1; default 0.3, lower finds more"`
}

type renderArgs struct {
	sequenceArgs
	Output       string `json:"output" jsonschema:"file to write, in the workspace"`
	Preset       string `json:"preset,omitempty" jsonschema:"see montago://presets; default by file extension"`
	From         string `json:"from,omitempty" jsonschema:"start of the range"`
	To           string `json:"to,omitempty" jsonschema:"end of the range, exclusive"`
	Width        int    `json:"width,omitempty" jsonschema:"output width, with height"`
	Height       int    `json:"height,omitempty" jsonschema:"output height, with width"`
	CRF          *int   `json:"crf,omitempty" jsonschema:"constant quality, lower is better"`
	VideoBitrate string `json:"videoBitrate,omitempty" jsonschema:"such as 8M"`
	AudioBitrate string `json:"audioBitrate,omitempty" jsonschema:"such as 192k"`
	Overwrite    bool   `json:"overwrite,omitempty" jsonschema:"replace an existing file"`
}

func (a renderArgs) request() engine.RenderRequest {
	return engine.RenderRequest{Project: a.Project, Sequence: a.Sequence, From: a.From, To: a.To, Output: render.Output{Path: a.Output, Preset: a.Preset,
		Width: a.Width, Height: a.Height, CRF: a.CRF, VideoBitrate: a.VideoBitrate, AudioBitrate: a.AudioBitrate, Overwrite: a.Overwrite}}
}

type jobArgs struct {
	projectArg
	Job         string `json:"job" jsonschema:"job id"`
	WaitSeconds int    `json:"waitSeconds,omitempty" jsonschema:"wait up to this long, at most 50, for the job to finish"`
}

type frameArgs struct {
	sequenceArgs
	At     string `json:"at" jsonschema:"timeline position"`
	Width  int    `json:"width,omitempty" jsonschema:"image width; default 960 or the project width if smaller"`
	Output string `json:"output,omitempty" jsonschema:"also save the PNG here, in the workspace"`
}

// operation mirrors engine.Call; json.RawMessage has no useful inferred schema.
type operation struct {
	Op   string         `json:"op" jsonschema:"operation, such as clip_add"`
	Args map[string]any `json:"args" jsonschema:"arguments of that tool"`
}

type transactionArgs struct {
	projectArg
	Operations []operation `json:"operations" jsonschema:"operations in order; op is an editing tool name and args its arguments without project and dryRun"`
	DryRun     bool        `json:"dryRun,omitempty" jsonschema:"check and return the results without saving"`
}

func (s *server) addTools() {
	tool(s, "project_create", "Create a project file.", false, func(_ context.Context, a createArgs) (any, error) {
		o := engine.CreateOptions{Name: a.Name, Path: a.Project, Width: a.Width, Height: a.Height, SampleRate: a.SampleRate}
		if a.FrameRate != "" {
			var err error
			if o.FrameRate, err = rational.Parse(a.FrameRate); err != nil {
				return nil, err
			}
		}
		if _, _, err := s.eng.Create(o); err != nil {
			return nil, err
		}
		return s.eng.Project(a.Project)
	})
	tool(s, "project_inspect", "Show settings, assets, sequences and revision.", true, func(_ context.Context, a projectArg) (any, error) { return s.eng.Project(a.Project) })
	tool(s, "project_validate", "Check the project and its media files.", true, func(ctx context.Context, a projectArg) (any, error) { return s.eng.Validate(ctx, a.Project) })
	tool(s, "project_undo", "Undo the last revision.", false, func(_ context.Context, a projectArg) (any, error) { return s.eng.Undo(a.Project) })
	tool(s, "project_redo", "Redo an undone revision.", false, func(_ context.Context, a projectArg) (any, error) { return s.eng.Redo(a.Project) })
	tool(s, "timeline_inspect", "Show a sequence's tracks, clips, transitions, gaps and markers.", true, func(_ context.Context, a sequenceArgs) (any, error) {
		return s.eng.Timeline(a.Project, a.Sequence)
	})
	tool(s, "effect_list", "List effects and transitions with their parameters.", true, func(context.Context, struct{}) (any, error) {
		return map[string]any{"effects": effects.List(), "transitions": effects.Transitions()}, nil
	})
	type captionArgs struct {
		projectArg
		Track string `json:"track,omitempty" jsonschema:"caption track id; default the first"`
	}
	tool(s, "caption_list", "Show the captions of a track with their ids and timing.", true, func(_ context.Context, a captionArgs) (any, error) {
		return s.eng.Captions(a.Project, a.Track)
	})
	type exportArgs struct {
		captionArgs
		Output    string `json:"output" jsonschema:".srt or .vtt file to write, in the workspace"`
		Overwrite bool   `json:"overwrite,omitempty" jsonschema:"replace an existing file"`
	}
	tool(s, "caption_export", "Write a caption track to a subtitle file.", false, func(ctx context.Context, a exportArgs) (any, error) {
		return s.eng.ExportCaptions(ctx, a.Project, a.Track, a.Output, a.Overwrite)
	})
	type inspectArgs struct {
		Path string `json:"path" jsonschema:"media file in the workspace"`
	}
	tool(s, "media_inspect", "Show a media file's streams without importing it.", true, func(ctx context.Context, a inspectArgs) (any, error) {
		info, typ, err := s.eng.Inspect(ctx, a.Path)
		return map[string]any{"type": typ, "media": info}, err
	})
	tool(s, "media_analyze", "Detect silence, loudness, scene cuts, black and frozen picture. Frames can be used directly as source in and out points.", true, func(ctx context.Context, a analyzeArgs) (any, error) {
		return s.eng.Analyze(ctx, a.Project, a.Asset, media.AnalyzeOptions{Kinds: a.Kinds, SilenceDb: a.SilenceDb, MinSeconds: a.MinSeconds, SceneScore: a.SceneScore})
	})
	type transcribeArgs struct {
		projectArg
		Asset       string `json:"asset" jsonschema:"asset id or name"`
		Model       string `json:"model,omitempty" jsonschema:"Whisper model, such as small or medium; default an installed one. None is downloaded"`
		Language    string `json:"language,omitempty" jsonschema:"spoken language, such as en; default detected"`
		Force       bool   `json:"force,omitempty" jsonschema:"recognize again even if a transcript is stored"`
		WaitSeconds *int   `json:"waitSeconds,omitempty" jsonschema:"wait up to this long, at most 50, for the job to finish; default 45"`
	}
	tool(s, "media_transcribe", "Recognize the speech of an asset on this machine and store its timed words. Returns a job; if it is still running, follow it with render_status. Then read the words with transcript_inspect.", false, func(ctx context.Context, a transcribeArgs) (any, error) {
		j, err := s.jobs.Transcribe(ctx, engine.TranscribeRequest{Project: a.Project, Asset: a.Asset, Model: a.Model, Language: a.Language, Force: a.Force})
		return s.follow(ctx, a.Project, j, err, a.WaitSeconds)
	})
	type transcriptArgs struct {
		sequenceArgs
		Asset string `json:"asset,omitempty" jsonschema:"asset id or name, for its source transcript; default what is heard on the timeline"`
		Words bool   `json:"words,omitempty" jsonschema:"include the position and confidence of every word"`
		From  string `json:"from,omitempty" jsonschema:"only lines that start here or later"`
		To    string `json:"to,omitempty" jsonschema:"only lines that start before this"`
		Limit int    `json:"limit,omitempty" jsonschema:"lines to return at most; default 200. next in the result is the from of the following page"`
	}
	tool(s, "transcript_inspect", "Show what is said: on the timeline, mapped through all cuts and speed changes, or in an asset. Needs media_transcribe first.", true, func(_ context.Context, a transcriptArgs) (any, error) {
		return s.eng.Transcript(engine.TranscriptQuery{Project: a.Project, Sequence: a.Sequence, Asset: a.Asset, From: a.From, To: a.To, Words: a.Words, Limit: a.Limit})
	})
	type sheetArgs struct {
		sequenceArgs
		Asset     string   `json:"asset,omitempty" jsonschema:"asset id, asset name or file, to see a source; default the edited timeline"`
		At        []string `json:"at,omitempty" jsonschema:"exact positions, instead of a range"`
		From      string   `json:"from,omitempty" jsonschema:"start of the range"`
		To        string   `json:"to,omitempty" jsonschema:"end of the range, exclusive"`
		Count     int      `json:"count,omitempty" jsonschema:"frames, evenly spread, at most 48; default 12"`
		Shots     bool     `json:"shots,omitempty" jsonschema:"one frame from the middle of every shot, instead of a count"`
		Columns   int      `json:"columns,omitempty" jsonschema:"pictures in a row; default 4"`
		Width     int      `json:"width,omitempty" jsonschema:"width of each picture; default 320"`
		Output    string   `json:"output,omitempty" jsonschema:"also save the sheet here, .jpg or .png, in the workspace"`
		FramesDir string   `json:"framesDir,omitempty" jsonschema:"also save each picture as PNG in this directory of the workspace"`
		Overwrite bool     `json:"overwrite,omitempty" jsonschema:"replace existing files"`
	}
	tool(s, "contact_sheet", "See many frames at once: one image of numbered frames with timecodes, from the edited timeline or from a source, and a list saying which frame and clips each shows.", false, func(ctx context.Context, a sheetArgs) (any, error) {
		r, err := s.eng.ContactSheet(ctx, engine.SheetRequest{Project: a.Project, Sequence: a.Sequence, Asset: a.Asset, At: a.At, From: a.From, To: a.To, Count: a.Count,
			Shots: a.Shots, Columns: a.Columns, Width: a.Width, Output: a.Output, Dir: a.FramesDir, Overwrite: a.Overwrite})
		if err != nil {
			return nil, err
		}
		res := reply(r)
		res.Content = append(res.Content, &mcp.ImageContent{Data: r.JPEG, MIMEType: "image/jpeg"})
		return res, nil
	})
	type checkArgs struct {
		sequenceArgs
		From        string `json:"from,omitempty" jsonschema:"start of the range to check"`
		To          string `json:"to,omitempty" jsonschema:"end of the range, exclusive"`
		File        string `json:"file,omitempty" jsonschema:"check this export of the sequence instead of rendering a draft"`
		WaitSeconds *int   `json:"waitSeconds,omitempty" jsonschema:"wait up to this long, at most 50, for the job to finish; default 45"`
	}
	tool(s, "render_check", "Find technical problems by examining the rendered picture and sound: gaps, black, frozen or silent parts, clipping, lost sync, text that is cut off, overlapping or too fast to read. Returns a job whose result lists findings with positions, ids and hints. Passing does not mean that the edit is good: look at it with contact_sheet.", false, func(ctx context.Context, a checkArgs) (any, error) {
		j, err := s.jobs.Check(ctx, engine.CheckRequest{Project: a.Project, Sequence: a.Sequence, From: a.From, To: a.To, File: a.File})
		return s.follow(ctx, a.Project, j, err, a.WaitSeconds)
	})
	tool(s, "transaction_apply", "Apply several editing operations as one revision: all succeed or nothing changes.", false, func(ctx context.Context, a transactionArgs) (any, error) {
		calls := make([]engine.Call, len(a.Operations))
		for i, o := range a.Operations {
			var err error
			if calls[i], err = engine.NewCall(o.Op, o.Args); err != nil {
				return nil, err
			}
		}
		return s.eng.Apply(ctx, a.Project, calls, a.DryRun)
	})
	tool(s, "render_plan", "Check that a render would work and summarize it, without rendering.", true, func(ctx context.Context, a renderArgs) (any, error) {
		p, o, err := s.eng.Prepare(ctx, a.request())
		if err != nil {
			return nil, err
		}
		if _, err := render.Commands(s.eng.Tools, p, o); err != nil {
			return nil, err
		}
		return map[string]any{"sequence": p.Sequence, "fromFrames": p.From, "frames": p.Frames, "layers": p.Layers, "audio": p.Audio, "warnings": p.Warnings}, nil
	})
	tool(s, "render_start", "Start rendering in the background and return a job. Later edits do not affect it.", false, func(ctx context.Context, a renderArgs) (any, error) {
		return s.jobs.Start(ctx, a.request())
	})
	tool(s, "render_status", "Show a background job, of a render, transcription, check or generation, optionally waiting for it.", true, func(ctx context.Context, a jobArgs) (any, error) {
		return s.jobs.Get(ctx, a.Project, a.Job, time.Duration(max(0, min(a.WaitSeconds, 50)))*time.Second)
	})
	tool(s, "render_cancel", "Cancel a background job.", false, func(ctx context.Context, a jobArgs) (any, error) { return s.jobs.Cancel(ctx, a.Project, a.Job) })
	type scopeArgs struct {
		sequenceArgs
		At     string `json:"at" jsonschema:"timeline position"`
		Kind   string `json:"kind,omitempty" jsonschema:"waveform (default), parade, vectorscope or histogram"`
		Output string `json:"output,omitempty" jsonschema:"also save the drawing here as .png, in the workspace"`
	}
	tool(s, "render_scope", "Measure a frame for grading: levels and clipping in numbers, and a scope as an image.", false, func(ctx context.Context, a scopeArgs) (any, error) {
		if a.Kind == "" {
			a.Kind = "waveform"
		}
		r, err := s.eng.Scope(ctx, a.Project, a.Sequence, a.At, a.Kind, a.Output, false)
		if err != nil {
			return nil, err
		}
		res := reply(r)
		res.Content = append(res.Content, &mcp.ImageContent{Data: r.PNG, MIMEType: "image/png"})
		return res, nil
	})
	tool(s, "render_export_frame", "Render one frame and return it as an image.", false, s.exportFrame)
}

// follow waits a while for a job that was just started.
func (s *server) follow(ctx context.Context, project string, j *engine.Job, err error, wait *int) (any, error) {
	if err != nil {
		return nil, err
	}
	n := 45
	if wait != nil {
		n = max(0, min(*wait, 50))
	}
	return s.jobs.Get(ctx, project, j.ID, time.Duration(n)*time.Second)
}

func (s *server) exportFrame(ctx context.Context, a frameArgs) (any, error) {
	p, st, err := s.eng.Load(a.Project)
	if err != nil {
		return nil, err
	}
	n, err := rational.ParseFrames(a.At, p.Settings.FrameRate)
	if err != nil {
		return nil, err
	}
	w := a.Width
	if w == 0 {
		w = min(960, p.Settings.Width)
	}
	w -= w % 2
	h := max(16, w*p.Settings.Height/p.Settings.Width/2*2)
	path := a.Output
	if path == "" {
		// Unique, so that concurrent calls do not collide.
		if err := os.MkdirAll(st.StateDir(), 0o755); err != nil {
			return nil, err
		}
		dir, err := os.MkdirTemp(st.StateDir(), "frame-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		path = filepath.Join(dir, "frame.png")
	}
	r, err := s.eng.Render(ctx, engine.RenderRequest{Project: a.Project, Sequence: a.Sequence, From: fmt.Sprintf("%df", n), To: fmt.Sprintf("%df", n+1),
		Output: render.Output{Path: path, Preset: "png", Width: w, Height: h}}, nil)
	if err != nil {
		return nil, err
	}
	png, err := os.ReadFile(r.Path)
	if err != nil {
		return nil, err
	}
	info := map[string]any{"frame": n, "width": w, "height": h}
	if a.Output != "" {
		info["path"] = r.Path
	}
	res := reply(info)
	res.Content = append(res.Content, &mcp.ImageContent{Data: png, MIMEType: "image/png"})
	return res, nil
}

func (s *server) addResources() {
	add := func(uri, name, desc, mime string, f func() (any, error)) {
		s.AddResource(&mcp.Resource{URI: uri, Name: name, Description: desc, MIMEType: mime}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			v, err := f()
			if err != nil {
				return nil, err
			}
			text, ok := v.(string)
			if !ok {
				b, err := json.Marshal(v)
				if err != nil {
					return nil, err
				}
				text = string(b)
			}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: mime, Text: text}}}, nil
		})
	}
	const js = "application/json"
	add("montago://project", "project", "The default project, montago.json", js, func() (any, error) {
		p, _, err := s.eng.Load("")
		return p, err
	})
	add("montago://timeline", "timeline", "First sequence of the default project", js, func() (any, error) { return s.eng.Timeline("", "") })
	add("montago://media", "media", "Media catalogue of the default project", js, func() (any, error) {
		p, _, err := s.eng.Load("")
		if err != nil {
			return nil, err
		}
		return append([]*project.Asset{}, p.Assets...), nil
	})
	add("montago://jobs", "jobs", "Background jobs of the default project", js, func() (any, error) { return s.jobs.List("") })
	add("montago://effects", "effects", "Available effects", js, func() (any, error) { return effects.List(), nil })
	add("montago://transitions", "transitions", "Available transitions", js, func() (any, error) { return effects.Transitions(), nil })
	add("montago://presets", "presets", "Render presets", js, func() (any, error) { return render.Presets(), nil })
	add("montago://schema/project", "project-schema", "JSON Schema of project files", "application/schema+json", func() (any, error) { return string(schemas.ProjectV1), nil })
	add("montago://docs/editing", "editing-guide", "How time, clips, ripple, links and transitions behave", "text/markdown", func() (any, error) { return docs.Editing, nil })
}

func (s *server) addPrompts() {
	add := func(name, desc, text string, args ...*mcp.PromptArgument) {
		s.AddPrompt(&mcp.Prompt{Name: name, Description: desc, Arguments: args}, func(_ context.Context, r *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			t := text + "\n\nInputs:"
			for _, a := range args {
				t += fmt.Sprintf("\n- %s: %s", a.Name, r.Params.Arguments[a.Name])
			}
			return &mcp.GetPromptResult{Description: desc, Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: t}}}}, nil
		})
	}
	arg := func(name, desc string) *mcp.PromptArgument {
		return &mcp.PromptArgument{Name: name, Description: desc, Required: true}
	}
	const finish = " Look at the result with contact_sheet, run render_check, and correct what they show. Then render_plan, render_start, and render_status until it finishes. Report the output path and any warnings."
	add("remove_silence", "Cut silent sections out of a recording",
		"Remove the silent sections of a recording. Create a project matching the source (media_inspect), import it, add a video track (if it has picture) and an audio track, and add the whole recording with audioTrack set so sound stays linked. Preview the cuts with timeline_remove_silence and dryRun, adjust min, margin or silenceDb if needed, then apply it."+finish,
		arg("source", "recording in the workspace"), arg("output", "file to render"))
	add("edit_podcast", "Clean up and level a podcast",
		"Edit a podcast episode. Import the recordings, one track per speaker. Remove leading and trailing silence and long pauses with timeline_remove_silence and min 1.5s, which cuts all tracks together. If speech recognition is available (media_transcribe), read the transcript and cut filler words and false starts with timeline_remove_words. Per voice clip add highpass (80 Hz) and compressor. If there is music, put it on its own track and lower it with audio_duck after all cuts. Use audio_normalize with targetLufs -16."+finish,
		arg("sources", "recordings in the workspace"), arg("output", "file to render"))
	add("vertical_video", "Make a vertical version of landscape footage",
		"Turn landscape footage into a 1080x1920 video. Create a 1080x1920 project. Add the footage on V1 with transform fit cover and a blur, and again on V2 with transform fit contain, or only on V1 with fit cover and an x offset if the subject stays in one place. Look at frames to choose."+finish,
		arg("source", "footage in the workspace"), arg("output", "file to render"))
	add("add_subtitles", "Add subtitles to a video",
		"Add subtitles to a video. If a subtitle file exists, use caption_import. Otherwise use media_transcribe and caption_from_speech, then read caption_list and correct misheard words and names with caption_update. If speech recognition is unavailable, ask for a transcript and place each sentence with caption_add; do not invent what is said. Keep captions to two lines and 1-6 s. Adjust the look with caption_style."+finish,
		arg("source", "video in the workspace"), arg("subtitles", "SRT or WebVTT file, or a transcript"), arg("output", "file to render"))
	add("social_video", "Cut a short social media video",
		"Make a short, fast-paced video. Analyse the footage for scenes, choose the strongest moments, put the best first, and keep clips to 1-4 s. Join with hard cuts, and at most a few short transitions. Put music on its own track at a lower gain with an audio-fade out, and normalize to -14 LUFS."+finish,
		arg("sources", "footage and music in the workspace"), arg("seconds", "target length"), arg("output", "file to render"))
	add("assemble_storyboard", "Assemble a video from a storyboard",
		"Assemble a video that follows a storyboard. Import the files it names, then build the whole timeline in one transaction_apply, using shot names as clip ids. Say which shots have no usable media rather than substituting others."+finish,
		arg("storyboard", "ordered shots with files and lengths"), arg("output", "file to render"))
}
