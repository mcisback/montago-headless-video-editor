package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/mcisback/montago-headless-video-editor/internal/actor"
	"github.com/mcisback/montago-headless-video-editor/internal/engine"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/provider"
)

// pictureFlags select a part of a picture.
func pictureFlags(f *pflag.FlagSet, r *engine.PictureRequest) func() error {
	var crop string
	f.StringVar(&crop, "crop", "", "use only this part of the picture: x,y,width,height in pixels")
	f.IntVar(&r.Face, "face", 0, "use head and shoulders of this person, counted from the left; see avatar faces")
	f.StringVar(&r.Role, "role", "face", "what the picture shows: "+strings.Join(actor.Roles, ", "))
	return func() error {
		if crop == "" {
			return nil
		}
		var v [4]int
		parts := strings.Split(crop, ",")
		for i, s := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil || len(parts) != 4 {
				return errs.New(errs.Usage, "invalid crop %q", crop).WithHint("use a form like 100,50,800,800")
			}
			v[i] = n
		}
		r.Crop = &actor.Box{X: v[0], Y: v[1], Width: v[2], Height: v[3]}
		return nil
	}
}

func changeFlags(f *pflag.FlagSet, c *engine.ActorChanges) func(*cobra.Command) {
	text := map[string]*string{}
	str := func(name, usage string) { text[name] = f.String(name, "", usage) }
	f.StringVar(&c.Name, "name", "", "display name, unique in its library")
	str("description", "free text about the character")
	f.StringVar(&c.Style, "style", "", strings.Join(actor.Styles, ", "))
	f.StringVar(&c.FaceType, "face-type", "", "human (default) or other, for characters without a human face")
	f.StringToStringVar(&c.Appearance, "appearance", nil, "facts such as hair=brown,coat=blue; an empty value removes one")
	f.StringToStringVar(&c.Providers, "prefer", nil, "provider by capability, such as talking=ditto; an empty value removes one")
	f.StringVar(&c.Likeness, "likeness", "", "whose likeness it is: "+strings.Join(actor.Likenesses, ", "))
	str("consent", "where the person's permission is recorded; needed for authorized")
	str("voice-consent", "the same for the use of a real person's voice")
	f.StringSliceVar(&c.Restrictions, "restriction", nil, "limit on the use of generated footage; repeat for several")
	str("attribution", "credit that has to be given")
	return func(cmd *cobra.Command) {
		for name, dst := range map[string]**string{"description": &c.Description, "consent": &c.Consent, "voice-consent": &c.VoiceConsent, "attribution": &c.Attribution} {
			if cmd.Flags().Changed(name) {
				*dst = text[name]
			}
		}
	}
}

func describeActor(w io.Writer, v *engine.ActorView) {
	fmt.Fprintf(w, "%s  %s  version %d  %s  likeness %s\n", v.ID, v.Name, v.Actor.Version, v.Scope, v.Rights.Likeness)
}

func inspectActor(w io.Writer, v *engine.ActorView) {
	describeActor(w, v)
	if v.Description != "" {
		fmt.Fprintln(w, v.Description)
	}
	for _, r := range v.References {
		mark := " "
		if r.ID == v.Primary {
			mark = "*"
		}
		fmt.Fprintf(w, "%s %s  %s  %dx%d  %s\n", mark, r.ID, strings.TrimSpace(r.Role+" "+r.Label), r.Width, r.Height, r.Source.Name)
	}
	if x := v.Voice; x != nil {
		fmt.Fprintf(w, "voice %s %s %s %s\n", x.Provider, x.Voice, x.Model, x.Language)
	}
}

func (a *app) avatarCmd() *cobra.Command {
	var scope string
	show := func(v *engine.ActorView, err error) error {
		if err != nil {
			return err
		}
		return a.emit(v, func(w io.Writer) { inspectActor(w, v) })
	}
	query := func(name string) engine.ActorQuery {
		return engine.ActorQuery{Project: a.project, Scope: scope, Actor: name}
	}

	var add engine.ActorAdd
	addC := command("add <picture>", "Register an actor from a picture. Works offline", cobra.ExactArgs(1), nil)
	addPic, addChange := pictureFlags(addC.Flags(), &add.Picture), changeFlags(addC.Flags(), &add.ActorChanges)
	addC.MarkFlagRequired("name")
	addC.RunE = func(c *cobra.Command, args []string) error {
		if err := addPic(); err != nil {
			return err
		}
		addChange(c)
		add.Project, add.Scope, add.Picture.File = a.project, scope, args[0]
		return show(a.eng.AddActor(add))
	}

	var version int
	var sheet string
	var overwrite bool
	inspect := command("inspect <actor>", "Show an actor's pictures, voice and rights", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		q := query(args[0])
		q.Version = version
		if sheet == "" {
			return show(a.eng.Actor(q))
		}
		v, jpeg, err := a.eng.ActorSheet(q)
		if err != nil {
			return err
		}
		if _, err := a.eng.SaveJPEG(sheet, overwrite, jpeg); err != nil {
			return err
		}
		return show(v, nil)
	})
	inspect.Flags().IntVar(&version, "version", 0, "an earlier version (default the current one)")
	inspect.Flags().StringVarP(&sheet, "output", "o", "", "also write all pictures as one .jpg image")
	inspect.Flags().BoolVar(&overwrite, "overwrite", false, "replace an existing file")

	var change engine.ActorChanges
	update := command("update <actor>", "Change an actor. This makes a new version", cobra.ExactArgs(1), nil)
	updChange := changeFlags(update.Flags(), &change)
	update.RunE = func(c *cobra.Command, args []string) error {
		updChange(c)
		return show(a.eng.UpdateActor(query(args[0]), change))
	}

	var to, newName string
	cp := command("copy <actor>", "Duplicate an actor under a new name, or into another library", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		return show(a.eng.CopyActor(query(args[0]), newName, to))
	})
	cp.Flags().StringVar(&newName, "name", "", "name of the copy")
	cp.Flags().StringVar(&to, "to", "", "library of the copy: project or user")

	var pic engine.PictureRequest
	var primary bool
	refAdd := command("add <actor> <picture>", "Add a picture, such as another angle, a costume or an open mouth", cobra.ExactArgs(2), nil)
	refPic := pictureFlags(refAdd.Flags(), &pic)
	refAdd.Flags().StringVar(&pic.Label, "label", "", "name for choosing it, such as winter-coat")
	refAdd.Flags().BoolVar(&primary, "primary", false, "animate this picture by default")
	refAdd.RunE = func(_ *cobra.Command, args []string) error {
		if err := refPic(); err != nil {
			return err
		}
		pic.File = args[1]
		return show(a.eng.AddReference(query(args[0]), pic, primary))
	}

	var voice actor.Voice
	var settings map[string]string
	voiceSet := command("set <actor>", "Set who speaks for the actor", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		v := voice
		for k, s := range settings {
			n, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return errs.New(errs.Usage, "voice setting %s must be a number", k)
			}
			if v.Settings == nil {
				v.Settings = map[string]float64{}
			}
			v.Settings[k] = n
		}
		return show(a.eng.SetVoice(query(args[0]), &v))
	})
	vf := voiceSet.Flags()
	vf.StringVar(&voice.Provider, "provider", "", "speech provider, see provider list")
	vf.StringVar(&voice.Voice, "voice", "", "the provider's name or id of the voice")
	vf.StringVar(&voice.Model, "model", "", "the provider's model")
	vf.StringVar(&voice.Language, "language", "", "language code, such as en")
	vf.StringToStringVar(&settings, "setting", nil, "the provider's settings, such as rate=170")
	vf.StringToStringVar(&voice.Pronunciation, "pronounce", nil, "what to say for a word, such as SQL=sequel")
	voiceSet.MarkFlagRequired("provider")

	var facesOut string
	faces := command("faces <picture>", "Find the people in a picture, to choose one with --face", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		v, err := a.eng.FindFaces(args[0], facesOut, overwrite)
		if err != nil {
			return err
		}
		return a.emit(v, func(w io.Writer) {
			for _, f := range v.Faces {
				fmt.Fprintf(w, "%d  at %d,%d  %dx%d  score %.1f\n", f.Number, f.Box.X, f.Box.Y, f.Box.Width, f.Box.Height, f.Score)
			}
			fmt.Fprintf(w, "%d faces\n", len(v.Faces))
		})
	})
	faces.Flags().StringVarP(&facesOut, "output", "o", "", "also write the picture with marked faces, as .jpg; dots give the number")
	faces.Flags().BoolVar(&overwrite, "overwrite", false, "replace an existing file")

	var pack, importName string
	export := command("export <actor>", "Write an actor with its pictures to a package file", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		path, err := a.eng.ExportActor(query(args[0]), pack, overwrite)
		if err != nil {
			return err
		}
		return a.emit(map[string]string{"path": path}, func(w io.Writer) { fmt.Fprintln(w, path) })
	})
	export.Flags().StringVarP(&pack, "output", "o", "", "package to write, such as oliver.zip")
	export.Flags().BoolVar(&overwrite, "overwrite", false, "replace an existing file")
	export.MarkFlagRequired("output")
	imp := command("import <package>", "Add an actor from a package file", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		return show(a.eng.ImportActor(a.project, scope, args[0], importName))
	})
	imp.Flags().StringVar(&importName, "name", "", "import it as a new actor with this name")

	c := a.group("avatar", "Virtual actors (alpha): register them, and generate footage of them speaking", addC,
		command("list", "List actors", cobra.NoArgs, func(*cobra.Command, []string) error {
			v, err := a.eng.Actors(a.project, scope)
			if err != nil {
				return err
			}
			a.warn(v.Problems)
			return a.emit(v, func(w io.Writer) {
				for _, x := range v.Actors {
					describeActor(w, x)
				}
			})
		}),
		inspect, update, cp,
		command("remove <actor>", "Delete an actor with all versions and pictures. Generated footage stays", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
			v, err := a.eng.RemoveActor(query(args[0]))
			if err != nil {
				return err
			}
			return a.emit(map[string]string{"id": v.ID}, func(w io.Writer) { fmt.Fprintln(w, "removed", v.Name, v.ID) })
		}),
		a.group("reference", "Pictures of an actor", refAdd,
			command("primary <actor> <reference>", "Choose the picture that is animated by default", cobra.ExactArgs(2), func(_ *cobra.Command, args []string) error {
				return show(a.eng.EditReference(query(args[0]), args[1], false))
			}),
			command("remove <actor> <reference>", "Take a picture out of the actor. Earlier versions keep it", cobra.ExactArgs(2), func(_ *cobra.Command, args []string) error {
				return show(a.eng.EditReference(query(args[0]), args[1], true))
			})),
		a.group("voice", "The voice of an actor", voiceSet,
			command("remove <actor>", "Remove the voice", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
				return show(a.eng.SetVoice(query(args[0]), nil))
			})),
		faces, export, imp, a.speakCmd(&scope))
	c.PersistentFlags().StringVar(&scope, "scope", "", "actor library: project or user (default the project's, then the user's)")
	return c
}

func (a *app) speakCmd(scope *string) *cobra.Command {
	var r engine.SpeakRequest
	var dry bool
	var textFile string
	c := command("speak <actor>", "Generate footage of an actor speaking and add it to the project", cobra.ExactArgs(1), func(c *cobra.Command, args []string) error {
		r.Project, r.Scope, r.Actor = a.project, *scope, args[0]
		if textFile != "" {
			if r.Text != "" {
				return errs.New(errs.Usage, "give --text or --text-file, not both")
			}
			var b []byte
			var err error
			if textFile == "-" {
				b, err = io.ReadAll(io.LimitReader(a.in, 1<<20))
			} else if path, perr := a.eng.Path(textFile); perr != nil {
				return perr
			} else {
				b, err = os.ReadFile(path)
			}
			if err != nil {
				return errs.New(errs.NotFound, "cannot read the text: %s", err)
			}
			r.Text = string(b)
		}
		if dry {
			p, err := a.eng.PlanSpeech(c.Context(), r)
			if err != nil {
				return err
			}
			return a.emit(p, func(w io.Writer) {
				fmt.Fprintf(w, "%s would be animated with %s (%s)\n", p.Name, p.Animation.ID, p.Animation.Reason)
				if p.Speech != nil {
					fmt.Fprintf(w, "speech by %s (%s)\n", p.Speech.ID, p.Speech.Reason)
				}
				for _, s := range p.Sends {
					fmt.Fprintln(w, "sends", s)
				}
				fmt.Fprintln(w, p.Output)
			})
		}
		jobs := engine.NewJobs(a.eng, 1)
		defer jobs.Close()
		j, err := jobs.Speak(c.Context(), r)
		if err != nil {
			return err
		}
		if j, err = a.watch(c.Context(), jobs, j); err != nil {
			return err
		}
		v := j.Result.(*engine.SpeakResult)
		return a.emit(v, func(w io.Writer) {
			how := "generated"
			if v.Cached {
				how = "already in the project"
			}
			fmt.Fprintf(w, "%s %s: %s\n%s\n", v.Asset.ID, how, describeMedia(v.Asset.Media), v.Path)
		})
	})
	f := c.Flags()
	f.StringVar(&r.Text, "text", "", "what the actor says")
	f.StringVar(&textFile, "text-file", "", "read the text from a file, or - for standard input")
	f.StringVar(&r.Audio, "audio", "", "recorded voice instead of text: an asset or a file")
	f.StringVar(&r.Reference, "reference", "", "picture to animate, by id or label (default the primary one)")
	f.StringVar(&r.Provider, "provider", "", "provider that animates (default by preference)")
	f.StringVar(&r.SpeechProvider, "speech-provider", "", "provider that speaks the text (default the actor's voice)")
	f.StringVar(&r.Voice, "voice", "", "voice of the speech provider (default the actor's)")
	f.StringVar(&r.Emotion, "emotion", "", "such as happy, if the provider supports it")
	f.Int64Var(&r.Seed, "seed", 0, "another number gives another take")
	f.IntVar(&r.Size, "size", 1080, "longer side of the footage in pixels, never more than the picture has")
	f.StringVar(&r.Background, "background", "#808080", "color behind a transparent picture, such as #00ff00 for keying")
	f.StringVarP(&r.Output, "output", "o", "", "MP4 file to write (default in the directory generated beside the project)")
	f.BoolVar(&r.Overwrite, "overwrite", false, "replace an existing file")
	f.BoolVar(&r.Force, "force", false, "generate again even if the project has this footage")
	f.BoolVar(&dry, "dry-run", false, "check the request and show what would be used and sent, without generating")
	return c
}

// watch waits for a job, showing its progress.
func (a *app) watch(ctx context.Context, jobs *engine.Jobs, j *engine.Job) (*engine.Job, error) {
	shown := -10.0
	for {
		n, err := jobs.Get(ctx, a.project, j.ID, time.Second)
		if err != nil {
			jobs.Cancel(context.WithoutCancel(ctx), a.project, j.ID)
			return nil, err
		}
		if n.Error != nil {
			return nil, n.Error
		}
		if n.Finished != nil {
			return n, nil
		}
		if p := n.Progress; !a.json && p.Percent >= shown+10 {
			stage := p.Stage
			if stage == "" {
				stage = "starting"
			}
			fmt.Fprintf(a.err, "%s: %.0f%%\n", stage, p.Percent)
			shown = p.Percent
		}
	}
}

func (a *app) providerCmd() *cobra.Command {
	reg := func(f func(*provider.Registry) (*provider.Config, error)) error {
		r, err := a.eng.Registry()
		if err != nil {
			return err
		}
		c, err := f(r)
		if err != nil {
			return err
		}
		return a.emit(c, nil)
	}
	state := func(p engine.ProviderView) string {
		switch {
		case p.Allowed != nil && !*p.Allowed:
			return "not allowed"
		case p.Status.Ready:
			return "ready"
		}
		return p.Status.Problem
	}
	var limit int
	allow := command("allow <provider>", "Permit an external service to receive data from this computer", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
		return reg(func(r *provider.Registry) (*provider.Config, error) { return r.Allow(args[0], true, limit) })
	})
	allow.Flags().IntVar(&limit, "max-characters", 0, fmt.Sprintf("most text to send to a paid service in one request (default %d)", provider.DefaultMaxCharacters))
	var inProject bool
	prefer := command("prefer <capability> [provider]", "Choose the provider for speech or talking; without a provider, remove the choice", cobra.RangeArgs(1, 2), func(c *cobra.Command, args []string) error {
		id := strings.Join(args[1:], "")
		if !inProject {
			return reg(func(r *provider.Registry) (*provider.Config, error) { return r.Prefer(args[0], id) })
		}
		call, err := engine.NewCall("provider_prefer", engine.ProviderPreferArgs{Capability: args[0], Provider: id})
		if err != nil {
			return err
		}
		r, err := a.eng.Apply(c.Context(), a.project, []engine.Call{call}, false)
		if err != nil {
			return err
		}
		return a.emit(r, nil)
	})
	prefer.Flags().BoolVar(&inProject, "in-project", false, "for this project instead of for the user")
	return a.group("provider", "Programs and services that generate media", prefer, allow,
		command("list", "Show providers, whether they are ready, and preferences", cobra.NoArgs, func(*cobra.Command, []string) error {
			v, err := a.eng.ListProviders(a.project)
			if err != nil {
				return err
			}
			return a.emit(v, func(w io.Writer) {
				for _, p := range v.Providers {
					where := "local"
					if p.Cloud {
						where = "external"
					}
					fmt.Fprintf(w, "%-15s %-8s %-9s %s\n", p.ID, p.Capability, where, state(p))
				}
			})
		}),
		command("inspect <provider>", "Show what a provider needs and can do", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
			v, err := a.eng.ListProviders(a.project)
			if err != nil {
				return err
			}
			for _, p := range v.Providers {
				if p.ID == args[0] {
					return a.emit(p, nil)
				}
			}
			r, err := a.eng.Registry()
			if err == nil {
				_, err = r.Get(args[0])
			}
			return err
		}),
		command("deny <provider>", "Withdraw the permission of an external service", cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
			return reg(func(r *provider.Registry) (*provider.Config, error) { return r.Allow(args[0], false, 0) })
		}),
		command("configure <provider> <setting=value>...", "Change a provider's settings; an empty value removes one", cobra.MinimumNArgs(2), func(_ *cobra.Command, args []string) error {
			set := map[string]string{}
			for _, s := range args[1:] {
				k, v, ok := strings.Cut(s, "=")
				if !ok {
					return errs.New(errs.Usage, "%q is not of the form setting=value", s)
				}
				set[k] = v
			}
			return reg(func(r *provider.Registry) (*provider.Config, error) { return r.Configure(args[0], set) })
		}))
}

func (a *app) jobCmd() *cobra.Command {
	jobs := func(f func(*engine.Jobs) error) error {
		j := engine.NewJobs(a.eng, 1)
		defer j.Close()
		return f(j)
	}
	line := func(w io.Writer, j *engine.Job) {
		fmt.Fprintf(w, "%s  %-10s %-11s %5.1f%%  %s  %s\n", j.ID, j.Kind, j.State, j.Progress.Percent, j.Created.Local().Format("2006-01-02 15:04:05"), j.Output)
		if j.Error != nil {
			fmt.Fprintln(w, "  "+j.Error.Message)
		}
	}
	var wait int
	status := command("status <job>", "Show a job, also of another process", cobra.ExactArgs(1), func(c *cobra.Command, args []string) error {
		return jobs(func(m *engine.Jobs) error {
			j, err := m.Get(c.Context(), a.project, args[0], time.Duration(wait)*time.Second)
			if err != nil {
				return err
			}
			return a.emit(j, func(w io.Writer) { line(w, j) })
		})
	})
	status.Flags().IntVar(&wait, "wait", 0, "wait up to this many seconds for it to finish")
	return a.group("job", "Background jobs of the project: of MCP servers and avatar speak", status,
		command("list", "List jobs, newest first", cobra.NoArgs, func(*cobra.Command, []string) error {
			return jobs(func(m *engine.Jobs) error {
				if _, _, err := a.eng.Load(a.project); err != nil {
					return err
				}
				l, err := m.List(a.project)
				if err != nil {
					return err
				}
				return a.emit(map[string]any{"jobs": l}, func(w io.Writer) {
					for _, j := range l {
						line(w, j)
					}
				})
			})
		}),
		command("cancel <job>", "Stop a job, also of another process", cobra.ExactArgs(1), func(c *cobra.Command, args []string) error {
			return jobs(func(m *engine.Jobs) error {
				j, err := m.Cancel(c.Context(), a.project, args[0])
				if err != nil {
					return err
				}
				return a.emit(j, func(w io.Writer) { line(w, j) })
			})
		}))
}
