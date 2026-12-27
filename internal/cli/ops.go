package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mcisback/montago-headless-video-editor/internal/engine"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

var camel = regexp.MustCompile(`([a-z])([A-Z])`)

func kebab(s string) string { return strings.ToLower(camel.ReplaceAllString(s, "$1-$2")) }

// op generates a command from an engine operation. use is "verb arg [arg]
// [arg...]", where args name JSON fields taken by position; the remaining
// fields become flags.
func (a *app) op(use, name string) *cobra.Command {
	op := engine.LookupOp(name)
	if op == nil {
		panic("cli: no operation " + name)
	}
	words := strings.Fields(use)
	line := words[0]
	var pos []string
	required, variadic := 0, false
	for _, w := range words[1:] {
		field := strings.Trim(w, "[].")
		if strings.HasSuffix(field, "...") || strings.HasSuffix(w, "...") {
			variadic = true
		}
		if strings.HasPrefix(w, "[") {
			line += " [" + strings.Trim(w, "[]") + "]"
		} else {
			required++
			line += " <" + field + ">"
			if variadic {
				line += "..."
			}
		}
		pos = append(pos, field)
	}
	maxArgs := len(pos)
	count := cobra.RangeArgs(required, maxArgs)
	if variadic {
		count = cobra.MinimumNArgs(required)
	}
	kinds := map[string]reflect.Type{}
	c := command(line, op.Description, count, func(cmd *cobra.Command, args []string) error {
		values := map[string]any{}
		for i, f := range pos {
			if variadic && i == len(pos)-1 {
				values[f] = args[i:]
			} else if i < len(args) {
				values[f] = args[i]
			}
		}
		for field, typ := range kinds {
			flag := kebab(field)
			if !cmd.Flags().Changed(flag) {
				continue
			}
			switch typ.Kind() {
			case reflect.Bool:
				values[field], _ = cmd.Flags().GetBool(flag)
			case reflect.Float64:
				values[field], _ = cmd.Flags().GetFloat64(flag)
			case reflect.Int:
				values[field], _ = cmd.Flags().GetInt(flag)
			case reflect.Slice:
				values[field], _ = cmd.Flags().GetStringSlice(flag)
			case reflect.Map:
				s, _ := cmd.Flags().GetString(flag)
				var m map[string]any
				if err := json.Unmarshal([]byte(s), &m); err != nil {
					return errs.New(errs.Usage, "--%s must be a JSON object: %s", flag, err)
				}
				values[field] = m
			default:
				values[field], _ = cmd.Flags().GetString(flag)
			}
		}
		call, err := engine.NewCall(name, values)
		if err != nil {
			return err
		}
		return a.apply(cmd, []engine.Call{call})
	})
	c.Annotations = map[string]string{"operation": name}
	for _, f := range reflect.VisibleFields(op.Args) {
		if f.Anonymous {
			continue // its fields follow
		}
		field, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		isPos := false
		for _, p := range pos {
			isPos = isPos || p == field
		}
		if isPos {
			continue
		}
		typ := f.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		kinds[field] = typ
		flag, help := kebab(field), f.Tag.Get("jsonschema")
		switch typ.Kind() {
		case reflect.Bool:
			c.Flags().Bool(flag, false, help)
		case reflect.Float64:
			c.Flags().Float64(flag, 0, help)
		case reflect.Int:
			c.Flags().Int(flag, 0, help)
		case reflect.Slice:
			if typ.Elem().Kind() != reflect.String {
				panic("cli: unsupported list " + name + "." + field)
			}
			c.Flags().StringSlice(flag, nil, help)
		case reflect.String:
			c.Flags().String(flag, "", help)
		case reflect.Map:
			c.Flags().String(flag, "", help+" (JSON object)")
		default:
			panic("cli: unsupported field " + name + "." + field)
		}
		if !strings.Contains(f.Tag.Get("json"), "omitempty") {
			c.MarkFlagRequired(flag)
		}
	}
	a.dryRun(c)
	return c
}

func (a *app) dryRun(c *cobra.Command) {
	c.Flags().BoolVar(&a.dry, "dry-run", false, "check and show the result without saving")
}

func (a *app) apply(cmd *cobra.Command, calls []engine.Call) error {
	r, err := a.eng.Apply(cmd.Context(), a.project, calls, a.dry)
	if err != nil {
		return err
	}
	a.warn(r.Warnings)
	return a.emit(r, func(w io.Writer) {
		for _, v := range r.Results {
			describe(w, v)
		}
		if r.DryRun {
			fmt.Fprintln(w, "dry run, nothing saved")
		}
	})
}

func describeClip(w io.Writer, c engine.ClipView) {
	extra := ""
	source := fmt.Sprintf("%s [%d-%d]", c.Asset, c.SourceIn, c.SourceOut)
	if c.Text != nil {
		source = fmt.Sprintf("%q", c.Text.Content)
	}
	if c.Speed != nil {
		extra += " speed " + c.Speed.String()
	}
	if c.Link != "" {
		extra += " " + c.Link
	}
	if c.Disabled {
		extra += " disabled"
	}
	fmt.Fprintf(w, "%-12s %-4s %s  frames %d-%d  %s%s\n", c.ID, c.Track, c.Timecode, c.Start, c.End, source, extra)
}

func describeAsset(w io.Writer, x *project.Asset) {
	fmt.Fprintf(w, "%-12s %-6s %s  %s\n", x.ID, x.Type, x.Path, describeMedia(x.Media))
}

func describeMedia(m *project.MediaInfo) string {
	if m == nil {
		return ""
	}
	var p []string
	if m.Duration != nil {
		p = append(p, fmt.Sprintf("%.3fs", m.Duration.Float()))
	}
	if v := m.Video; v != nil {
		s := fmt.Sprintf("%s %dx%d", v.Codec, v.Width, v.Height)
		if v.FrameRate != nil {
			s += fmt.Sprintf(" %.3g fps", v.FrameRate.Float())
		}
		if v.VariableRate {
			s += " (variable)"
		}
		p = append(p, s)
	}
	if s := m.Audio; s != nil {
		p = append(p, fmt.Sprintf("%s %d Hz %dch", s.Codec, s.SampleRate, s.Channels))
	}
	return strings.Join(p, ", ")
}

func describe(w io.Writer, v any) {
	switch r := v.(type) {
	case engine.ClipsResult:
		for _, c := range r.Clips {
			describeClip(w, c)
		}
	case engine.ClipSplitResult:
		for _, c := range append(r.Left, r.Right...) {
			describeClip(w, c)
		}
	case engine.AssetsResult:
		for _, x := range r.Assets {
			describeAsset(w, x)
		}
	case engine.IDResult:
		fmt.Fprintln(w, r.ID)
	case engine.EffectResult:
		b, _ := json.Marshal(r.Effect.Params)
		if r.Effect.Params == nil {
			b = nil
		}
		fmt.Fprintf(w, "%-12s %s on %s %s\n", r.Effect.ID, r.Effect.Type, r.Clip+r.Bus, b)
		for name, keys := range r.Effect.Keyframes {
			fmt.Fprintf(w, "  %s:", name)
			for _, k := range keys {
				fmt.Fprintf(w, " %d=%g", k.Frame, k.Value)
			}
			fmt.Fprintln(w)
		}
	case engine.RemovedResult:
		for _, x := range r.Removed {
			fmt.Fprintf(w, "removed %s  frames %d-%d  %s\n", x.Timecode, x.Start, x.End, x.Text)
		}
		fmt.Fprintf(w, "%d frames removed, %d left\n", r.RemovedFrames, r.Frames)
	case *project.Transition:
		fmt.Fprintf(w, "%-12s %s %s -> %s, %d frames\n", r.ID, r.Type, r.FromClipID, r.ToClipID, r.DurationFrames)
	default:
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "%s\n", b)
	}
}

func (a *app) trackCmd() *cobra.Command {
	return a.group("track", "Add and change tracks", a.op("add", "track_add"), a.op("update track", "track_update"),
		a.op("remove track", "track_remove"), a.op("close-gaps track", "track_close_gaps"))
}

func (a *app) clipCmd() *cobra.Command {
	return a.group("clip", "Edit clips", a.op("add asset", "clip_add"), a.op("trim clip", "clip_trim"), a.op("split clip", "clip_split"),
		a.op("move clip", "clip_move"), a.op("remove clip", "clip_remove"), a.op("duplicate clip", "clip_duplicate"),
		a.op("slip clip", "clip_slip"), a.op("roll clip", "clip_roll"), a.op("slide clip", "clip_slide"), a.op("speed clip speed", "clip_speed"),
		a.op("update clip", "clip_update"), a.op("link clips...", "clip_link"), a.op("unlink clip", "clip_unlink"))
}

func (a *app) titleCmd() *cobra.Command {
	return a.group("title", "Text clips", a.op("add text", "title_add"), a.op("update clip", "title_update"))
}

func (a *app) animationCmd() *cobra.Command {
	return a.group("animation", "Animate how clips enter, leave or draw attention", a.op("add clip preset", "animation_add"))
}

func (a *app) keyframeCmd() *cobra.Command {
	return a.group("keyframe", "Animate effect parameters", a.op("add clip param", "keyframe_add"), a.op("remove clip param", "keyframe_remove"),
		a.op("copy from to", "keyframe_copy"))
}

func (a *app) captionCmd() *cobra.Command {
	var over bool
	var track, output string
	export := command("export", "Write a caption track as .srt or .vtt", cobra.NoArgs, func(c *cobra.Command, _ []string) error {
		r, err := a.eng.ExportCaptions(c.Context(), a.project, track, output, over)
		if err != nil {
			return err
		}
		return a.emit(r, func(w io.Writer) { fmt.Fprintf(w, "%s  %d cues\n", r.Path, r.Cues) })
	})
	export.Flags().StringVarP(&output, "output", "o", "", "file to write")
	export.Flags().BoolVar(&over, "overwrite", false, "replace an existing file")
	export.MarkFlagRequired("output")
	list := command("list", "Show a track's captions", cobra.NoArgs, func(*cobra.Command, []string) error {
		t, err := a.eng.Captions(a.project, track)
		if err != nil {
			return err
		}
		return a.emit(t, func(w io.Writer) {
			for _, c := range t.Cues {
				fmt.Fprintf(w, "%-10s frames %d-%d  %q\n", c.ID, c.StartFrames, c.EndFrames, c.Text)
			}
		})
	})
	for _, c := range []*cobra.Command{export, list} {
		c.Flags().StringVar(&track, "track", "", "caption track id (default the first)")
	}
	return a.group("caption", "Captions and subtitles", a.op("import path", "caption_import"), export, list, a.op("add text", "caption_add"),
		a.op("update cue", "caption_update"), a.op("remove cue", "caption_remove"), a.op("style track", "caption_style"),
		a.op("remove-track track", "caption_track_remove"), a.op("from-speech", "caption_from_speech"))
}

func (a *app) busCmd() *cobra.Command {
	return a.group("bus", "Process several audio tracks together", a.op("add tracks...", "bus_add"), a.op("update bus", "bus_update"), a.op("remove bus", "bus_remove"),
		a.op("effect bus type", "bus_effect_add"))
}

func (a *app) audioCmd() *cobra.Command {
	return a.group("audio", "Balance and master the mix", a.op("duck tracks...", "audio_duck"), a.op("normalize", "audio_normalize"), a.op("limit", "audio_limit"), a.op("master-gain gainDb", "audio_master_gain"))
}

func (a *app) markerCmd() *cobra.Command {
	return a.group("marker", "Timeline markers", a.op("add", "marker_add"), a.op("remove marker", "marker_remove"))
}
