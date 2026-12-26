package cli

import (
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/mcisback/montago-headless-video-editor/docs"
	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/engine"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
)

// instructionTopics are the sections of the agent instructions. All but the guide
// are generated, so that they always match the program.
var instructionTopics = []struct {
	name  string
	write func(io.Writer, *cobra.Command)
}{
	{"guide", func(w io.Writer, _ *cobra.Command) { fmt.Fprint(w, docs.Agent) }},
	{"commands", writeCommands},
	{"operations", writeOperations},
	{"effects", writeEffects},
	{"presets", writePresets},
}

func (a *app) instructionsCmd() *cobra.Command {
	var names []string
	for _, t := range instructionTopics {
		names = append(names, t.name)
	}
	c := command("agent-instructions [topic]", "Explain to an AI agent, in detail, how to use montago", cobra.MaximumNArgs(1), func(c *cobra.Command, args []string) error {
		var b strings.Builder
		if len(args) == 0 {
			fmt.Fprintf(&b, "These are the instructions for using montago %s. If this output was cut off, read it one\ntopic at a time: montago agent-instructions %s\n\n", engine.Version, strings.Join(names, "|"))
		}
		found := false
		for _, t := range instructionTopics {
			if len(args) == 0 || args[0] == t.name {
				if found {
					b.WriteString("\n")
				}
				t.write(&b, c.Root())
				found = true
			}
		}
		if !found {
			return errs.New(errs.Usage, "no topic %q", args[0]).WithHint("topics: %s", strings.Join(names, ", "))
		}
		return a.emit(map[string]string{"version": engine.Version, "instructions": b.String()}, func(w io.Writer) { io.WriteString(w, b.String()) })
	})
	c.Aliases = []string{"agent-instruction"}
	c.Long = "Print instructions for AI agents: a guide with examples, and a reference of all commands,\noperations, effects and presets. A topic prints one part: " + strings.Join(names, ", ") + "."
	c.ValidArgs = names
	return c
}

func writeCommands(w io.Writer, root *cobra.Command) {
	fmt.Fprint(w, `# Commands

Every command accepts these flags:
    --json: write one JSON document to stdout
    --project FILE: project file or directory (default ./montago.json)
    -C DIR: resolve relative paths from DIR

Arguments in <angle brackets> are required, those in [square brackets] optional. Flags
marked * are required. "Same as operation" names the operation for transactions.
`)
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Name() == "help" || c.Name() == "completion" {
			return
		}
		// "render" both renders and holds subcommands; other groups do nothing.
		if !c.HasSubCommands() || c.LocalNonPersistentFlags().HasFlags() && c != root {
			fmt.Fprintf(w, "\n%s: %s\n", strings.TrimSuffix(c.UseLine(), " [flags]"), c.Short)
			if op := c.Annotations["operation"]; op != "" {
				fmt.Fprintf(w, "    Same as operation %s.\n", op)
			}
			c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
				if f.Name == "help" {
					return
				}
				name := "--" + f.Name
				if f.Shorthand != "" {
					name += ", -" + f.Shorthand
				}
				if f.Annotations[cobra.BashCompOneRequiredFlag] != nil {
					name += "*"
				}
				usage := f.Usage
				// Unset flags of operations are not sent, so their zero is no default.
				if d := f.DefValue; c.Annotations["operation"] == "" && d != "" && d != "false" && d != "[]" && d != "-1" && !strings.Contains(usage, "default") {
					usage += " (default " + d + ")"
				}
				fmt.Fprintf(w, "    %s (%s): %s\n", name, flagType(f), usage)
			})
		}
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(root)
}

func flagType(f *pflag.Flag) string {
	switch t := f.Value.Type(); t {
	case "bool":
		return "switch"
	case "float64", "int":
		return "number"
	case "stringSlice":
		return "comma-separated list"
	default:
		return t
	}
}

func writeOperations(w io.Writer, _ *cobra.Command) {
	fmt.Fprint(w, `# Operations

For montago transaction apply: a JSON array of {"op": NAME, "args": {...}}. Arguments
marked * are required. Times are strings with a unit.
`)
	fields := func(t reflect.Type) {
		for i := range t.NumField() {
			f := t.Field(i)
			if f.Anonymous {
				fmt.Fprintln(w, "    and the text style arguments listed at the end")
				continue
			}
			name, opt, _ := strings.Cut(f.Tag.Get("json"), ",")
			if opt == "" {
				name += "*"
			}
			fmt.Fprintf(w, "    %s (%s): %s\n", name, typeName(f.Type), f.Tag.Get("jsonschema"))
		}
	}
	for _, o := range engine.Ops() {
		fmt.Fprintf(w, "\n%s: %s\n", o.Name, o.Description)
		fields(o.Args)
	}
	fmt.Fprintln(w, "\nText style arguments:")
	fields(reflect.TypeFor[engine.StyleArgs]())
}

func typeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Pointer:
		return typeName(t.Elem())
	case reflect.Bool:
		return "boolean"
	case reflect.Float64:
		return "number"
	case reflect.Int, reflect.Int64:
		return "integer"
	case reflect.Slice:
		return "list of " + typeName(t.Elem()) + "s"
	case reflect.Map:
		return "object"
	}
	return "string"
}

func writeEffects(w io.Writer, _ *cobra.Command) {
	fmt.Fprint(w, `# Effects and transitions

Video effects go on clips of video tracks, audio effects on clips of audio tracks.
`)
	for _, s := range effects.List() {
		fmt.Fprintf(w, "\n%s (%s): %s\n", s.Type, s.Kind, s.Description)
		for _, p := range s.Params {
			fmt.Fprintf(w, "    %s: %s (%s)\n", p.Name, p.Description, describeParam(p))
		}
	}
	for _, kind := range []string{effects.Video, effects.Audio} {
		fmt.Fprintf(w, "\nTransitions between %s clips: %s\n", kind, effects.Names(effects.Transitions(), kind))
	}
}

func describeParam(p effects.Param) string {
	s := fmt.Sprintf("default %v", p.Default)
	if p.Required {
		s = "required"
	} else if p.Default == "" {
		s = "default none"
	}
	if p.Min != nil {
		s += fmt.Sprintf(", %v..%v", *p.Min, *p.Max)
	} else if p.Values != nil {
		s += ", " + strings.Join(p.Values, "|")
	}
	if p.Animatable {
		s += ", animatable"
	}
	return s
}

func writePresets(w io.Writer, _ *cobra.Command) {
	fmt.Fprint(w, "# Output presets\n\nThe file extension must be one the preset lists. Without --preset it also chooses the\npreset. montago doctor shows which are available here.\n\n")
	for _, p := range render.Presets() {
		fmt.Fprintf(w, "%s: %s (.%s)\n", p.Name, p.Description, strings.Join(p.Extensions, ", ."))
	}
}
