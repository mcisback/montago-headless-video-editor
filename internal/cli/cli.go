// Package cli is the command-line interface. Editing commands are generated
// from the engine's operation registry.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mcisback/montago-headless-video-editor/internal/engine"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

type app struct {
	eng       *engine.Engine
	in        io.Reader
	out, err  io.Writer
	json, dry bool
	project   string
	dir       string
}

// planned names commands from the roadmap, so that using one gives a clear
// "unsupported" error instead of "unknown command".
var planned = map[string]string{
	"media proxy": "Phase 4", "media waveform": "Phase 4",
	"timeline import": "Phase 5", "timeline export": "Phase 5", "plugin": "Phase 5", "ai": "Phase 6", "workflow": "Phase 6",
}

// Run executes the CLI and returns the process exit code. Results go to stdout;
// progress, warnings and human-readable errors go to stderr.
func Run(ctx context.Context, args []string, in io.Reader, out, errw io.Writer) int {
	a := &app{in: in, out: out, err: errw}
	root := a.root()
	root.SetArgs(args)
	root.SetIn(in)
	root.SetOut(out)
	root.SetErr(errw)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	if strings.HasPrefix(err.Error(), "required flag(s)") { // cobra has no type for this
		err = usage(err)
	}
	e := errs.From(err)
	if a.json || wantsJSON(args) { // flags may not have been parsed
		a.write(map[string]any{"ok": false, "error": e})
	} else {
		fmt.Fprintln(errw, "error:", e.Message)
		if e.Details != nil {
			for _, d := range e.Details {
				fmt.Fprintln(errw, "  -", d)
			}
		}
		if e.Hint != "" {
			fmt.Fprintln(errw, "hint:", e.Hint)
		}
	}
	return errs.ExitCode(e)
}

func wantsJSON(args []string) bool {
	for _, s := range args {
		if s == "--" {
			return false
		}
		if s == "--json" || s == "--json=true" {
			return true
		}
	}
	return false
}

func usage(err error) error {
	if err == nil {
		return nil
	}
	return errs.New(errs.Usage, "%s", err)
}

func (a *app) root() *cobra.Command {
	root := a.group("montago", "Headless non-linear video editor",
		a.projectCmd(), a.mediaCmd(), a.timelineCmd(), a.trackCmd(), a.clipCmd(), a.titleCmd(), a.effectCmd(), a.animationCmd(), a.keyframeCmd(), a.transitionCmd(), a.captionCmd(),
		a.busCmd(), a.audioCmd(), a.markerCmd(), a.avatarCmd(), a.providerCmd(), a.jobCmd(), a.renderCmd(), a.transactionCmd(), a.mcpCmd(), a.instructionsCmd(), a.doctorCmd())
	root.Version = engine.Version
	root.SilenceErrors, root.SilenceUsage = true, true
	root.Long = `Headless non-linear video editor.

AI agents: run "montago agent-instructions" first. It explains how to use this program.

Times need a unit: 90f (frames), 1.5s, 500ms, 1m30s, or a timecode HH:MM:SS:FF.

Exit codes: 0 success, 1 internal, 2 usage, 3 validation, 4 not found,
5 conflict, 6 media, 7 render, 8 unsupported, 9 forbidden, 130 canceled.`
	f := root.PersistentFlags()
	f.BoolVar(&a.json, "json", false, "write machine-readable JSON to stdout")
	f.StringVar(&a.project, "project", "", "project file or directory (default ./montago.json)")
	f.StringVarP(&a.dir, "directory", "C", ".", "resolve relative paths from this directory")
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		// "montago ai tts generate --voice x": report the command, not its flag.
		if args := c.Flags().Args(); c.HasSubCommands() && len(args) > 0 {
			return unknown(c, args)
		}
		return usage(err)
	})
	root.PersistentPreRunE = func(*cobra.Command, []string) (err error) {
		a.eng, err = engine.New(a.dir)
		return err
	}
	return root
}

// group is a command that only holds subcommands. Unlike cobra's default, an
// unknown subcommand is an error.
func (a *app) group(use, short string, subs ...*cobra.Command) *cobra.Command {
	c := &cobra.Command{Use: use, Short: short, Args: cobra.ArbitraryArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return cmd.Help()
		}
		return unknown(cmd, args)
	}}
	c.AddCommand(subs...)
	return c
}

func unknown(cmd *cobra.Command, args []string) error {
	name := strings.TrimSpace(strings.TrimPrefix(cmd.CommandPath(), "montago") + " " + args[0])
	if phase, ok := planned[name]; ok {
		return errs.New(errs.Unsupported, "%q is not implemented yet (roadmap %s)", name, phase).WithHint("see docs/FEATURES.md")
	}
	return errs.New(errs.Usage, "unknown command %q", cmd.CommandPath()+" "+args[0]).WithHint("run %s --help", cmd.CommandPath())
}

func (a *app) write(v any) error {
	enc := json.NewEncoder(a.out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// emit prints a result: an envelope with --json, otherwise text or, if text is
// nil, plain JSON.
func (a *app) emit(data any, text func(io.Writer)) error {
	if a.json {
		return a.write(map[string]any{"ok": true, "data": data})
	}
	if text == nil {
		return a.write(data)
	}
	text(a.out)
	return nil
}

func (a *app) warn(list []string) {
	if !a.json { // with --json, warnings are part of the result
		for _, w := range list {
			fmt.Fprintln(a.err, "warning:", w)
		}
	}
}

// command builds a leaf command with argument-count errors as usage errors.
func command(use, short string, args cobra.PositionalArgs, run func(*cobra.Command, []string) error) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, RunE: run, Args: func(c *cobra.Command, a []string) error {
		if err := args(c, a); err != nil {
			return errs.New(errs.Usage, "%s", err).WithHint("usage: %s", c.UseLine())
		}
		return nil
	}}
}
