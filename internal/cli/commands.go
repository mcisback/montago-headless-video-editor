package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mcisback/montago-headless-video-editor/internal/color"
	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/engine"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/mcpserver"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
	"github.com/mcisback/montago-headless-video-editor/internal/speech"
	"github.com/mcisback/montago-headless-video-editor/schemas"
)

func (a *app) projectCmd() *cobra.Command {
	var res, fps string
	var rate int
	create := command("init <name>", "Create montago.json in the current directory, or at --project", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		o := engine.CreateOptions{Name: args[0], Path: a.project, SampleRate: rate}
		var err error
		if o.Width, o.Height, err = size(res); err != nil {
			return err
		}
		if o.FrameRate, err = rational.Parse(fps); err != nil {
			return err
		}
		_, path, err := a.eng.Create(o)
		if err != nil {
			return err
		}
		return a.emit(map[string]string{"path": path}, func(w io.Writer) { fmt.Fprintln(w, path) })
	})
	create.Flags().StringVar(&res, "resolution", "1920x1080", "frame size")
	create.Flags().StringVar(&fps, "fps", "30", "frame rate, such as 25, 29.97 or 30000/1001")
	create.Flags().IntVar(&rate, "sample-rate", 48000, "audio sample rate")

	step := func(use, short string, f func(string) (*engine.StepResult, error)) *cobra.Command {
		return command(use, short, cobra.NoArgs, func(*cobra.Command, []string) error {
			r, err := f(a.project)
			if err != nil {
				return err
			}
			return a.emit(r, func(w io.Writer) { fmt.Fprintf(w, "%s: %s (now at revision %d)\n", use, r.Label, r.Revision) })
		})
	}
	return a.group("project", "Create, inspect and validate projects", create,
		command("inspect", "Show settings, assets and sequences", cobra.NoArgs, func(*cobra.Command, []string) error {
			v, err := a.eng.Project(a.project)
			if err != nil {
				return err
			}
			return a.emit(v, func(w io.Writer) {
				s := v.Settings
				fmt.Fprintf(w, "%s  %dx%d  %s fps  %d Hz  revision %d\n%s\n", v.Name, s.Width, s.Height, s.FrameRate, s.SampleRate, v.Revision, v.Path)
				for _, x := range v.Assets {
					describeAsset(w, x)
				}
				for _, q := range v.Sequences {
					fmt.Fprintf(w, "sequence %s  %s  tracks %s  %d clips\n", q.ID, rational.Timecode(q.Frames, s.FrameRate), strings.Join(q.Tracks, " "), q.Clips)
				}
			})
		}),
		command("validate", "Check structure and media files", cobra.NoArgs, func(c *cobra.Command, _ []string) error {
			r, err := a.eng.Validate(c.Context(), a.project)
			if err != nil {
				return err
			}
			if !r.Valid {
				e := errs.New(errs.Validation, "the project has %d problems", len(r.Problems))
				e.Details = r.Problems
				return e
			}
			return a.emit(r, func(w io.Writer) { fmt.Fprintln(w, "valid") })
		}),
		step("undo", "Undo the last edit", func(p string) (*engine.StepResult, error) { return a.eng.Undo(p) }),
		step("redo", "Redo an undone edit", func(p string) (*engine.StepResult, error) { return a.eng.Redo(p) }),
		command("history", "List revisions", cobra.NoArgs, func(*cobra.Command, []string) error {
			s, err := a.eng.Store(a.project)
			if err != nil {
				return err
			}
			revs, cur, err := s.History()
			if err != nil {
				return err
			}
			return a.emit(map[string]any{"current": cur, "revisions": revs}, func(w io.Writer) {
				for _, r := range revs {
					mark := " "
					if r.Number == cur {
						mark = "*"
					}
					fmt.Fprintf(w, "%s %4d  %s  %s\n", mark, r.Number, r.Time.Local().Format("2006-01-02 15:04:05"), r.Label)
				}
			})
		}),
		command("schema", "Print the project JSON Schema", cobra.NoArgs, func(*cobra.Command, []string) error {
			_, err := a.out.Write(schemas.ProjectV1)
			return err
		}))
}

func size(s string) (w, h int, err error) {
	x, y, ok := strings.Cut(s, "x")
	w, e1 := strconv.Atoi(x)
	h, e2 := strconv.Atoi(y)
	if !ok || e1 != nil || e2 != nil {
		return 0, 0, errs.New(errs.Usage, "invalid size %q", s).WithHint("use a form like 1920x1080")
	}
	return w, h, nil
}

func (a *app) mediaCmd() *cobra.Command {
	var o media.AnalyzeOptions
	analyze := command("analyze <asset-or-file>", "Detect silence, loudness, scene cuts, black and frozen picture", cobra.ExactArgs(1), func(c *cobra.Command, args []string) error {
		r, err := a.eng.Analyze(c.Context(), a.project, args[0], o)
		if err != nil {
			return err
		}
		return a.emit(r, nil)
	})
	analyze.Flags().StringSliceVar(&o.Kinds, "kinds", nil, "any of "+strings.Join(media.Kinds, ",")+" (default all that apply)")
	analyze.Flags().Float64Var(&o.SilenceDb, "silence-db", -40, "silence threshold in dBFS")
	analyze.Flags().Float64Var(&o.MinSeconds, "min-seconds", 0.5, "shortest silence, black or frozen range to report")
	analyze.Flags().Float64Var(&o.SceneScore, "scene-score", 0.3, "scene change sensitivity, 0..1; lower finds more")
	return a.group("media", "Import and inspect media", a.op("import paths...", "media_import"), a.op("relink asset [path]", "media_relink"), a.op("remove asset", "media_remove"),
		command("inspect <file>", "Show a file's streams", cobra.ExactArgs(1), func(c *cobra.Command, args []string) error {
			info, typ, err := a.eng.Inspect(c.Context(), args[0])
			if err != nil {
				return err
			}
			return a.emit(map[string]any{"type": typ, "media": info}, func(w io.Writer) { fmt.Fprintf(w, "%s: %s\n", typ, describeMedia(info)) })
		}), analyze, a.sheetCmd(true), a.transcribeCmd(), a.transcriptCmd(true))
}

func (a *app) timelineCmd() *cobra.Command {
	var seq string
	inspect := command("inspect", "Show tracks, clips, transitions and gaps", cobra.NoArgs, func(*cobra.Command, []string) error {
		v, err := a.eng.Timeline(a.project, seq)
		if err != nil {
			return err
		}
		return a.emit(v, func(w io.Writer) {
			fmt.Fprintf(w, "sequence %s  %s  %d frames at %s fps\n", v.ID, v.Timecode, v.Frames, v.FPS)
			for _, t := range v.Tracks {
				fmt.Fprintf(w, "%s (%s)", t.ID, t.Type)
				if t.Bus != "" {
					fmt.Fprintf(w, " to bus %s", t.Bus)
				}
				fmt.Fprintln(w)
				for _, c := range t.Clips {
					fmt.Fprint(w, "  ")
					describeClip(w, c)
				}
				for _, x := range t.Transitions {
					fmt.Fprint(w, "  ")
					describe(w, x)
				}
			}
			for _, b := range v.Buses {
				fmt.Fprintf(w, "bus %s  %+g dB", b.ID, b.GainDb)
				if b.Muted {
					fmt.Fprint(w, "  muted")
				}
				for _, x := range b.Effects {
					fmt.Fprintf(w, "  %s (%s)", x.Type, x.ID)
				}
				fmt.Fprintln(w)
			}
		})
	})
	inspect.Flags().StringVar(&seq, "sequence", "", "sequence id (default the first)")
	return a.group("timeline", "Create and inspect sequences", a.op("create id", "sequence_create"), inspect, a.sheetCmd(false), a.transcriptCmd(false),
		a.op("remove-ranges ranges...", "timeline_remove_ranges"), a.op("remove-silence", "timeline_remove_silence"), a.op("remove-words phrases...", "timeline_remove_words"))
}

func list(a *app, short string, specs func() []effects.Spec) *cobra.Command {
	return command("list", short, cobra.NoArgs, func(*cobra.Command, []string) error {
		return a.emit(specs(), func(w io.Writer) {
			for _, s := range specs() {
				fmt.Fprintf(w, "%-18s %-6s %s\n", s.Type, s.Kind, s.Description)
				for _, p := range s.Params {
					rng := ""
					if p.Min != nil {
						rng = fmt.Sprintf(", %v..%v", *p.Min, *p.Max)
					} else if p.Values != nil {
						rng = ", " + strings.Join(p.Values, "|")
					}
					if p.Animatable {
						rng += ", animatable"
					}
					fmt.Fprintf(w, "    %-14s %s (default %v%s)\n", p.Name, p.Description, p.Default, rng)
				}
			}
		})
	})
}

func (a *app) effectCmd() *cobra.Command {
	return a.group("effect", "Clip effects", a.op("add clip type", "effect_add"), a.op("update effect", "effect_update"),
		a.op("remove effect", "effect_remove"), list(a, "List effects and their parameters", effects.List))
}

func (a *app) transitionCmd() *cobra.Command {
	return a.group("transition", "Transitions between clips", a.op("add from to", "transition_add"), a.op("remove transition", "transition_remove"),
		list(a, "List transitions", effects.Transitions))
}

func (a *app) renderCmd() *cobra.Command {
	var r engine.RenderRequest
	var out, progress, res string
	crf := -1
	settings := func(c *cobra.Command) {
		f := c.Flags()
		f.StringVarP(&out, "output", "o", "", "file to write")
		f.StringVar(&r.Output.Preset, "preset", "", "output preset (default by file extension; see render presets)")
		f.StringVar(&r.Sequence, "sequence", "", "sequence id (default the first)")
		f.StringVar(&r.From, "from", "", "start of the range to render")
		f.StringVar(&r.To, "to", "", "end of the range, exclusive")
		f.StringVar(&res, "resolution", "", "output size, such as 1280x720")
		f.IntVar(&crf, "crf", -1, "constant quality, lower is better")
		f.StringVar(&r.Output.VideoBitrate, "video-bitrate", "", "such as 8M, instead of crf")
		f.StringVar(&r.Output.AudioBitrate, "audio-bitrate", "", "such as 192k")
		f.BoolVar(&r.Output.Overwrite, "overwrite", false, "replace an existing output file")
	}
	request := func() (engine.RenderRequest, error) {
		r.Project, r.Output.Path = a.project, out
		if crf != -1 {
			r.Output.CRF = &crf
		}
		if res != "" {
			var err error
			if r.Output.Width, r.Output.Height, err = size(res); err != nil {
				return r, err
			}
		}
		return r, nil
	}
	plan := func(c *cobra.Command) error {
		req, err := request()
		if err != nil {
			return err
		}
		p, o, err := a.eng.Prepare(c.Context(), req)
		if err != nil {
			return err
		}
		data := map[string]any{"plan": p}
		if o.Path != "" {
			if data["commands"], err = render.Commands(a.eng.Tools, p, o); err != nil {
				return err
			}
		}
		a.warn(p.Warnings)
		return a.emit(data, func(w io.Writer) {
			fmt.Fprintf(w, "%d frames, %d sources, %d video layers, %d audio clips\n", p.Frames, len(p.Assets), len(p.Layers), len(p.Audio))
		})
	}
	c := a.group("render", "Render a sequence to a file")
	c.Args = nil
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return unknown(cmd, args)
		}
		if out == "" {
			return errs.New(errs.Usage, "give an output file with --output")
		}
		if a.dry {
			return plan(cmd)
		}
		req, err := request()
		if err != nil {
			return err
		}
		report, err := a.progress(progress)
		if err != nil {
			return err
		}
		res, err := a.eng.Render(cmd.Context(), req, report)
		if err != nil {
			return err
		}
		a.warn(res.Warnings)
		return a.emit(res, func(w io.Writer) {
			fmt.Fprintf(w, "%s  %.1f MB  %s\n", res.Path, float64(res.Bytes)/1e6, describeMedia(res.Media))
		})
	}
	c.Args = cobra.ArbitraryArgs
	settings(c)
	a.dryRun(c)
	c.Flags().StringVar(&progress, "progress", "text", "progress on stderr: text, json or none")

	planCmd := command("plan", "Show the render graph, and FFmpeg arguments if --output is given", cobra.NoArgs, func(c *cobra.Command, _ []string) error { return plan(c) })
	settings(planCmd)

	var at, seq string
	var over bool
	frame := command("frame", "Export one frame as PNG", cobra.NoArgs, func(c *cobra.Command, _ []string) error {
		res, err := a.eng.ExportFrame(c.Context(), a.project, seq, at, out, over)
		if err != nil {
			return err
		}
		a.warn(res.Warnings)
		return a.emit(res, func(w io.Writer) { fmt.Fprintln(w, res.Path) })
	})
	frame.Flags().StringVar(&at, "at", "0", "timeline position")
	frame.Flags().StringVarP(&out, "output", "o", "", "PNG file to write")
	frame.Flags().StringVar(&seq, "sequence", "", "sequence id (default the first)")
	frame.Flags().BoolVar(&over, "overwrite", false, "replace an existing file")
	frame.MarkFlagRequired("output")

	var kind string
	scope := command("scope", "Measure a frame: levels, and a waveform, parade, vectorscope or histogram", cobra.NoArgs, func(c *cobra.Command, _ []string) error {
		res, err := a.eng.Scope(c.Context(), a.project, seq, at, kind, out, over)
		if err != nil {
			return err
		}
		a.warn(res.Warnings)
		return a.emit(res, func(w io.Writer) {
			fmt.Fprintf(w, "%-6s %7s %7s %7s %9s %9s\n", "%", "min", "mean", "max", "crushed", "clipped")
			for _, l := range []struct {
				name string
				c    color.Channel
			}{{"luma", res.Levels.Luma}, {"red", res.Levels.Red}, {"green", res.Levels.Green}, {"blue", res.Levels.Blue}} {
				fmt.Fprintf(w, "%-6s %7.2f %7.2f %7.2f %9.2f %9.2f\n", l.name, l.c.Min, l.c.Mean, l.c.Max, l.c.Crushed, l.c.Clipped)
			}
			if res.Path != "" {
				fmt.Fprintln(w, res.Path)
			}
		})
	})
	scope.Flags().StringVar(&at, "at", "0", "timeline position")
	scope.Flags().StringVar(&kind, "kind", "waveform", "waveform, parade, vectorscope or histogram")
	scope.Flags().StringVarP(&out, "output", "o", "", "PNG file for the drawing; without it only levels are shown")
	scope.Flags().StringVar(&seq, "sequence", "", "sequence id (default the first)")
	scope.Flags().BoolVar(&over, "overwrite", false, "replace an existing file")

	c.AddCommand(planCmd, frame, scope, a.checkCmd(), command("presets", "List output presets", cobra.NoArgs, func(*cobra.Command, []string) error {
		return a.emit(render.Presets(), func(w io.Writer) {
			for _, p := range render.Presets() {
				ok := ""
				for _, e := range []string{p.VideoEncoder, p.AudioEncoder} {
					if e != "" && !a.eng.Tools.HasEncoder(e) {
						ok = "  [unavailable: no " + e + " encoder]"
					}
				}
				fmt.Fprintf(w, "%-15s %s (.%s)%s\n", p.Name, p.Description, strings.Join(p.Extensions, ", ."), ok)
			}
		})
	}))
	return c
}

// progress reports at every tenth percent as JSON, or every ten percent as text.
func (a *app) progress(mode string) (func(render.Progress), error) {
	last, step := "", -1
	switch mode {
	case "none":
		return nil, nil
	case "json":
		return func(p render.Progress) {
			if b, _ := json.Marshal(p); string(b) != last {
				last = string(b)
				fmt.Fprintln(a.err, last)
			}
		}, nil
	case "text":
		return func(p render.Progress) {
			if n := int(p.Percent) / 10; n != step || p.Stage != last {
				step, last = n, p.Stage
				fmt.Fprintf(a.err, "%s %3.0f%%  %d/%d frames\n", p.Stage, p.Percent, p.Frame, p.Frames)
			}
		}, nil
	}
	return nil, errs.New(errs.Usage, "unknown progress mode %q", mode).WithHint("use text, json or none")
}

func (a *app) transactionCmd() *cobra.Command {
	apply := command("apply <file>", "Apply a JSON array of {\"op\", \"args\"} atomically; - reads stdin", cobra.ExactArgs(1), func(c *cobra.Command, args []string) error {
		var data []byte
		var err error
		if args[0] == "-" {
			data, err = io.ReadAll(a.in)
		} else {
			var path string
			if path, err = a.eng.Path(args[0]); err == nil {
				data, err = os.ReadFile(path)
			}
		}
		if err != nil {
			return errs.New(errs.NotFound, "cannot read operations: %s", err)
		}
		var calls []engine.Call
		if err := json.Unmarshal(data, &calls); err != nil {
			return errs.New(errs.Usage, "operations are not a JSON array of {op, args}: %s", err)
		}
		return a.apply(c, calls)
	})
	a.dryRun(apply)
	return a.group("transaction", "Apply several edits as one revision", apply,
		command("ops", "List operations and their argument schemas", cobra.NoArgs, func(*cobra.Command, []string) error {
			type view struct {
				Op          string `json:"op"`
				Description string `json:"description"`
				Args        any    `json:"args"`
			}
			var out []view
			for _, o := range engine.Ops() {
				out = append(out, view{o.Name, o.Description, o.Schema})
			}
			return a.emit(out, func(w io.Writer) {
				for _, o := range out {
					fmt.Fprintf(w, "%-18s %s\n", o.Op, o.Description)
				}
			})
		}))
}

func (a *app) mcpCmd() *cobra.Command {
	var o mcpserver.Options
	serve := command("serve", "Serve the Model Context Protocol", cobra.NoArgs, func(c *cobra.Command, _ []string) error {
		if o.Workspace == "" {
			o.Workspace = a.dir
		}
		o.Token = os.Getenv("MONTAGO_MCP_TOKEN")
		o.Log = a.err
		return mcpserver.Serve(c.Context(), o)
	})
	serve.Flags().StringVar(&o.Transport, "transport", "stdio", "stdio or http")
	serve.Flags().StringVar(&o.Listen, "listen", "127.0.0.1:8765", "address for http; anything but loopback needs MONTAGO_MCP_TOKEN")
	serve.Flags().StringVar(&o.Workspace, "workspace", "", "directory the server may read and write (default the current directory)")
	serve.Flags().BoolVar(&o.UserActors, "user-actors", false, "also let clients use the actors in the user's library")
	serve.Flags().IntVar(&o.Parallel, "parallel-renders", 1, "renders to run at once")
	return a.group("mcp", "Model Context Protocol server", serve)
}

func (a *app) doctorCmd() *cobra.Command {
	return command("doctor", "Check FFmpeg and list what this installation can do", cobra.NoArgs, func(*cobra.Command, []string) error {
		v, err := a.eng.Tools.Version()
		if err != nil {
			return err
		}
		type row struct {
			Preset    string `json:"preset"`
			Available bool   `json:"available"`
		}
		r := struct {
			Montago string   `json:"montago"`
			FFmpeg  string   `json:"ffmpeg"`
			Missing []string `json:"missingFilters"`
			Presets []row    `json:"presets"`
			Speech  struct {
				Available bool     `json:"available"`
				Models    []string `json:"models"`
			} `json:"speechRecognition"`
		}{Montago: engine.Version, FFmpeg: v, Missing: []string{}}
		w := speech.Find()
		r.Speech.Models = w.Installed()
		r.Speech.Available = w.Available() && len(r.Speech.Models) > 0
		for _, f := range render.Filters() {
			if !a.eng.Tools.HasFilter(f) {
				r.Missing = append(r.Missing, f)
			}
		}
		for _, p := range render.Presets() {
			ok := (p.VideoEncoder == "" || a.eng.Tools.HasEncoder(p.VideoEncoder)) && (p.AudioEncoder == "" || a.eng.Tools.HasEncoder(p.AudioEncoder))
			r.Presets = append(r.Presets, row{p.Name, ok})
		}
		return a.emit(r, func(w io.Writer) {
			fmt.Fprintf(w, "montago %s, ffmpeg %s\n", r.Montago, r.FFmpeg)
			if len(r.Missing) > 0 {
				fmt.Fprintln(w, "missing filters:", strings.Join(r.Missing, ", "))
			}
			for _, p := range r.Presets {
				fmt.Fprintf(w, "%-15s %v\n", p.Preset, map[bool]string{true: "ok", false: "unavailable"}[p.Available])
			}
			if r.Speech.Available {
				fmt.Fprintln(w, "speech recognition: whisper, models", strings.Join(r.Speech.Models, ", "))
			} else {
				fmt.Fprintln(w, "speech recognition: unavailable (needs the whisper command and an installed model)")
			}
		})
	})
}
