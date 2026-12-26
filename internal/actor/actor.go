// Package actor keeps libraries of virtual actors: people and characters whose
// pictures and voice settings are used to generate footage. A library is a plain
// directory. Nothing in this package uses the network.
package actor

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// SchemaVersion is the version of actor files.
const SchemaVersion = 1

// Actor is a person or character. Every change makes a new version; the pictures of
// earlier versions are kept, so that what was generated from them can be traced.
type Actor struct {
	SchemaVersion int               `json:"schemaVersion"`
	ID            string            `json:"id"`
	Version       int               `json:"version"`
	Name          string            `json:"name"`
	Description   string            `json:"description,omitempty"`
	Style         string            `json:"style,omitempty"` // photo, illustration, cartoon or 3d
	Face          string            `json:"face"`            // human or other
	Appearance    map[string]string `json:"appearance,omitempty"`
	Primary       string            `json:"primary"` // id of a reference
	References    []Reference       `json:"references"`
	Voice         *Voice            `json:"voice,omitempty"`
	Providers     map[string]string `json:"providers,omitempty"` // capability to preferred provider
	Rights        Rights            `json:"rights"`
	Created       time.Time         `json:"created"`
	Updated       time.Time         `json:"updated"`
}

// Reference is a picture of an actor.
type Reference struct {
	ID     string    `json:"id"`
	Role   string    `json:"role"`
	Label  string    `json:"label,omitempty"` // such as the name of a costume or pose
	File   string    `json:"file"`            // in the actor's refs directory
	SHA256 string    `json:"sha256"`          // of that file
	Width  int       `json:"width"`
	Height int       `json:"height"`
	Source Source    `json:"source"`
	Added  time.Time `json:"added"`
}

// Source says where a reference came from.
type Source struct {
	Name   string `json:"name"` // the original file, without its directory
	SHA256 string `json:"sha256"`
	Crop   *Box   `json:"crop,omitempty"` // the part used, in pixels of the upright picture
}

// Box is a rectangle in pixels.
type Box struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Voice says how to synthesize the actor's speech. It never holds credentials.
type Voice struct {
	Provider      string             `json:"provider"`
	Voice         string             `json:"voice,omitempty"` // the provider's name or id for it
	Model         string             `json:"model,omitempty"`
	Language      string             `json:"language,omitempty"`
	Settings      map[string]float64 `json:"settings,omitempty"`
	Pronunciation map[string]string  `json:"pronunciation,omitempty"` // word to what is spoken instead
}

// Likeness values.
const (
	Unspecified  = "unspecified"
	Fictional    = "fictional"
	Self         = "self"
	Authorized   = "authorized"
	PublicDomain = "public_domain"
)

// Rights records what the user has stated about the actor. Montago cannot verify it.
type Rights struct {
	Likeness     string   `json:"likeness"`
	Consent      string   `json:"consent,omitempty"`      // where the permission is recorded
	VoiceConsent string   `json:"voiceConsent,omitempty"` // the same for the voice
	Restrictions []string `json:"restrictions,omitempty"`
	Attribution  string   `json:"attribution,omitempty"`
}

var (
	Likenesses = []string{Fictional, Self, Authorized, PublicDomain, Unspecified}
	Styles     = []string{"photo", "illustration", "cartoon", "3d"}
	Faces      = []string{"human", "other"}
	// Roles of references. The mouth and eye roles are drawings of the same picture
	// for the mouth-poses provider.
	Roles = []string{"face", "full_body", "pose", "expression", "costume", "mouth_open", "mouth_half", "eyes_closed"}
)

var idRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Reference finds a picture by id, label or role; "" is the primary one.
func (a *Actor) Reference(key string) (*Reference, error) {
	if key == "" {
		key = a.Primary
	}
	for _, match := range []func(*Reference) string{
		func(r *Reference) string { return r.ID }, func(r *Reference) string { return r.Label }, func(r *Reference) string { return r.Role },
	} {
		for i := range a.References {
			if match(&a.References[i]) == key {
				return &a.References[i], nil
			}
		}
	}
	have := []string{}
	for _, r := range a.References {
		have = append(have, strings.TrimSpace(r.ID+" "+r.Label))
	}
	return nil, errs.New(errs.NotFound, "actor %s has no reference %q", a.Name, key).WithHint("it has %s", strings.Join(have, ", "))
}

// Usable reports why footage of the actor may not be generated.
func (a *Actor) Usable() error {
	if a.Rights.Likeness == Unspecified {
		return errs.New(errs.Forbidden, "it is not recorded whether %s may be animated", a.Name).
			WithHint("ask the user, then use avatar update with likeness fictional, self, public_domain, or authorized with consent saying where the permission is recorded")
	}
	return nil
}

func oneOf(what, v string, all []string) error {
	if slices.Contains(all, v) {
		return nil
	}
	return errs.New(errs.Usage, "invalid %s %q", what, v).WithHint("use one of %s", strings.Join(all, ", "))
}

func (a *Actor) validate() error {
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" || len(a.Name) > 100 || strings.ContainsFunc(a.Name, func(r rune) bool { return r < ' ' }) {
		return errs.New(errs.Usage, "an actor needs a name of at most 100 characters")
	}
	if a.SchemaVersion != SchemaVersion {
		return errs.New(errs.Unsupported, "actor file version %d is not supported", a.SchemaVersion)
	}
	if !idRE.MatchString(a.ID) || a.Version < 1 {
		return errs.New(errs.Validation, "actor %q has an invalid id or version", a.Name)
	}
	if err := oneOf("face", a.Face, Faces); err != nil {
		return err
	}
	if a.Style != "" {
		if err := oneOf("style", a.Style, Styles); err != nil {
			return err
		}
	}
	if err := oneOf("likeness", a.Rights.Likeness, Likenesses); err != nil {
		return err
	}
	if a.Rights.Likeness == Authorized && strings.TrimSpace(a.Rights.Consent) == "" {
		return errs.New(errs.Usage, "likeness authorized needs consent: where the person's permission is recorded")
	}
	if v := a.Voice; v != nil && v.Provider == "" {
		return errs.New(errs.Usage, "a voice needs a provider")
	}
	seen := map[string]bool{}
	for _, r := range a.References {
		if err := oneOf("role", r.Role, Roles); err != nil {
			return err
		}
		if seen[r.ID] || r.ID == "" || !fileRE.MatchString(r.File) || r.File != r.SHA256+".png" || r.Width < 1 || r.Height < 1 {
			return errs.New(errs.Validation, "actor %q has an invalid reference %q", a.Name, r.ID)
		}
		seen[r.ID] = true
	}
	if !seen[a.Primary] {
		return errs.New(errs.Validation, "actor %q has no primary reference", a.Name)
	}
	return nil
}

var fileRE = regexp.MustCompile(`^[0-9a-f]{64}\.png$`)
