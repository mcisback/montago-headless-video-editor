// Package provider is the registry of programs and services that generate media:
// what they can do, whether they are ready, and which one a request uses.
package provider

import (
	"context"
	"io"
	"slices"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// Capabilities that some provider has. Others are added with their first provider.
const (
	Speech  = "speech"  // text to a voice recording
	Talking = "talking" // a picture and a voice recording to footage of the actor speaking
)

var Capabilities = []string{Speech, Talking}

// Spec describes a provider. It states facts for choosing one; nothing here is
// measured on this machine.
type Spec struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Capability    string            `json:"capability"`
	Description   string            `json:"description"`
	Cloud         bool              `json:"cloud"` // sends inputs over the network
	Paid          bool              `json:"paid"`
	Deterministic bool              `json:"deterministic"` // the same inputs give the same output
	AnyFace       bool              `json:"anyFace,omitempty"`
	MaxActors     int               `json:"maxActors,omitempty"`
	FrameRate     int               `json:"frameRate,omitempty"`
	WordTimes     bool              `json:"wordTimes,omitempty"`
	Inputs        []string          `json:"inputs"`
	Controls      []string          `json:"controls"`
	Hardware      string            `json:"hardware"`
	License       string            `json:"license"`
	Settings      map[string]string `json:"settings,omitempty"` // names and meanings for provider configure
	Docs          string            `json:"docs,omitempty"`
}

// Status tells whether a provider can run now.
type Status struct {
	Ready   bool   `json:"ready"`
	Problem string `json:"problem,omitempty"`
	Hint    string `json:"hint,omitempty"`
	Version string `json:"version,omitempty"`
}

// Provider is implemented by every provider, along with Speaker or Animator.
type Provider interface {
	Spec() Spec
	Status() Status
}

// SpeechRequest asks for a recording of text.
type SpeechRequest struct {
	Text     string
	Voice    string
	Model    string
	Language string
	Settings map[string]float64
	Seed     int64
	Dir      string // for the result and temporary files
}

// Recording is synthesized speech.
type Recording struct {
	Path  string
	Model string
	Words []Word // if the provider reports them
}

// Word has its times in seconds.
type Word struct {
	Text       string
	Start, End float64
}

type Speaker interface {
	Provider
	// Check reports a request that cannot work, before anything is sent.
	Check(SpeechRequest) error
	Speak(context.Context, SpeechRequest) (*Recording, error)
}

// AnimationRequest asks for frames of an actor speaking. All pictures are PNG files
// of the same even size.
type AnimationRequest struct {
	Image         string
	Poses         map[string]string // other pictures of the actor by role
	Audio         string            // 16 kHz mono 16-bit WAV
	Frames        int               // at the provider's frame rate
	Width, Height int
	Seed          int64
	Emotion       string
	Dir           string // for temporary files
}

type Animator interface {
	Provider
	Check(AnimationRequest) error
	// Model names what generates the frames, including its version.
	Model() string
	// Animate writes every frame as packed RGB.
	Animate(ctx context.Context, r AnimationRequest, frames io.Writer, report func(frame int)) error
}

// Registry holds the providers and the user's configuration.
type Registry struct {
	providers []Provider
	file      string
}

// New returns the built-in providers, configured by the file in dir.
func New(dir string) (*Registry, error) {
	r := &Registry{file: configFile(dir)}
	c, err := r.Config()
	if err != nil {
		return nil, err
	}
	set := func(id string) map[string]string { return c.Settings[id] }
	r.providers = []Provider{newSay(set("say")), newCommand(set("speech-command")), newElevenLabs(set("elevenlabs")), newDitto(set("ditto")), mouthPoses{}}
	return r, nil
}

// With returns a registry in which providers replace those with the same id.
func (r *Registry) With(ps ...Provider) *Registry {
	out := &Registry{file: r.file}
	for _, p := range r.providers {
		if !slices.ContainsFunc(ps, func(x Provider) bool { return x.Spec().ID == p.Spec().ID }) {
			out.providers = append(out.providers, p)
		}
	}
	out.providers = append(out.providers, ps...)
	return out
}

func (r *Registry) All() []Provider { return r.providers }

func (r *Registry) Get(id string) (Provider, error) {
	ids := []string{}
	for _, p := range r.providers {
		if p.Spec().ID == id {
			return p, nil
		}
		ids = append(ids, p.Spec().ID)
	}
	return nil, errs.New(errs.NotFound, "unknown provider %q", id).WithHint("use one of %s", strings.Join(ids, ", "))
}

// Preference is a provider chosen at some level: the request, the actor, the
// project or the user, in this order.
type Preference struct{ From, Provider string }

// Choice is the provider for a request and why it was taken.
type Choice struct {
	Provider Provider `json:"-"`
	ID       string   `json:"provider"`
	Reason   string   `json:"reason"`
	// Blocked is why the provider must not or cannot be used now.
	Blocked error `json:"-"`
}

// Choose picks a provider. The first preference decides; if it cannot be used, that
// is an error and not a reason to take another. Without one, the only local
// provider that is ready is used, and several are a question for the user.
func (r *Registry) Choose(capability string, prefs []Preference, suits func(Provider) error) (*Choice, error) {
	c, err := r.Pick(capability, prefs, suits)
	if err == nil && c.Blocked != nil {
		return nil, c.Blocked
	}
	return c, err
}

// Pick is Choose for callers that may find the work already done, for which the
// provider needs neither permission nor a key. They must check Blocked before
// using the provider.
func (r *Registry) Pick(capability string, prefs []Preference, suits func(Provider) error) (*Choice, error) {
	c, err := r.Config()
	if err != nil {
		return nil, err
	}
	for _, x := range append(prefs, Preference{"user", c.Preferences[capability]}) {
		if x.Provider == "" {
			continue
		}
		p, err := r.Get(x.Provider)
		if err != nil {
			return nil, err
		}
		s := p.Spec()
		if s.Capability != capability {
			return nil, errs.New(errs.Usage, "provider %s does %s, not %s", s.ID, s.Capability, capability)
		}
		var blocked error
		if s.Cloud && !slices.Contains(c.Allowed, s.ID) {
			blocked = errs.New(errs.Forbidden, "%s sends data to an external service, which is not allowed", s.Name).
				WithHint("the user can allow it on this computer with: montago provider allow %s", s.ID)
		}
		if st := p.Status(); blocked == nil && !st.Ready {
			blocked = errs.New(errs.Unsupported, "%s cannot be used: %s", s.Name, st.Problem).WithHint("%s", st.Hint)
		}
		if err := suits(p); err != nil {
			if blocked != nil {
				err = blocked
			}
			return nil, err
		}
		return &Choice{Provider: p, ID: s.ID, Reason: "chosen by the " + x.From, Blocked: blocked}, nil
	}
	var ready []Provider
	var why []string
	for _, p := range r.providers {
		s := p.Spec()
		if s.Capability != capability {
			continue
		}
		st := p.Status()
		switch err := suits(p); {
		case s.Cloud:
			why = append(why, s.ID+": external service, used only when chosen")
		case !st.Ready:
			why = append(why, s.ID+": "+st.Problem+". "+st.Hint)
		case err != nil:
			why = append(why, s.ID+": "+err.Error())
		default:
			ready = append(ready, p)
			why = append(why, s.ID+": ready. "+s.Description)
		}
	}
	if len(ready) == 1 {
		return &Choice{Provider: ready[0], ID: ready[0].Spec().ID, Reason: "the only local provider that is ready"}, nil
	}
	e := errs.New(errs.Unsupported, "no provider for %s is ready", capability).WithHint("set one up as described in the details; provider list shows all")
	if len(ready) > 1 {
		e = errs.New(errs.Conflict, "several providers can do %s: choose one", capability).
			WithHint("name it in the request, or set a preference with: montago provider prefer %s <provider>", capability)
	}
	e.Details = why
	return nil, e
}
