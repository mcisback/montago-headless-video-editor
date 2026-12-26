package engine

import (
	"bytes"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/actor"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/provider"
)

// Scopes of actor libraries.
const (
	ProjectScope = "project" // the directory actors beside the project file
	UserScope    = "user"    // shared by the user's projects on this computer
)

func (e *Engine) providers() (*provider.Registry, error) {
	if e.Providers != nil {
		return e.Providers, nil
	}
	home, err := provider.Home()
	if err != nil {
		return nil, err
	}
	return provider.New(home)
}

func (e *Engine) library(projectPath, scope string) (actor.Library, error) {
	switch scope {
	case UserScope:
		if !e.UserActors {
			return actor.Library{}, errs.New(errs.Forbidden, "the user's actor library is not available here").
				WithHint("use scope project; the user can start the server with --user-actors")
		}
		home, err := provider.Home()
		return actor.Library{Dir: filepath.Join(home, "actors"), Scope: UserScope}, err
	case ProjectScope:
		s, err := e.Store(projectPath)
		if err != nil {
			return actor.Library{}, err
		}
		if _, err := s.Load(); err != nil {
			return actor.Library{}, err
		}
		dir, err := e.within(filepath.Dir(s.Path), "actors")
		return actor.Library{Dir: dir, Scope: ProjectScope}, err
	}
	return actor.Library{}, errs.New(errs.Usage, "unknown scope %q", scope).WithHint("use project or user")
}

// libraries returns those that can be searched: the project's, if there is a
// project, and then the user's.
func (e *Engine) libraries(projectPath, scope string) ([]actor.Library, error) {
	if scope != "" {
		l, err := e.library(projectPath, scope)
		return []actor.Library{l}, err
	}
	var out []actor.Library
	l, err := e.library(projectPath, ProjectScope)
	if err == nil {
		out = append(out, l)
	} else if errs.From(err).Code != errs.NotFound || !e.UserActors || projectPath != "" {
		return nil, err
	}
	if e.UserActors {
		if l, err = e.library(projectPath, UserScope); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// ActorView is an actor and where it is kept.
type ActorView struct {
	Scope string `json:"scope"`
	*actor.Actor
	library actor.Library
}

// ActorQuery names an actor by id, the start of its id, or name. An empty scope
// searches the project and then the user's library.
type ActorQuery struct {
	Project string
	Scope   string
	Actor   string
	Version int // 0 is the current one
}

func (e *Engine) Actor(q ActorQuery) (*ActorView, error) {
	libs, err := e.libraries(q.Project, q.Scope)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(q.Actor)
	for _, l := range libs {
		all, bad := l.List()
		var found []*actor.Actor
		for _, a := range all {
			if a.ID == key || strings.EqualFold(a.Name, key) {
				found = []*actor.Actor{a}
				break
			}
			if len(key) >= 6 && strings.HasPrefix(a.ID, key) {
				found = append(found, a)
			}
		}
		if len(found) > 1 {
			return nil, errs.New(errs.Conflict, "%q is the start of several actor ids", key)
		}
		if len(found) == 1 {
			a, err := l.Version(found[0].ID, q.Version)
			return &ActorView{l.Scope, a, l}, err
		}
		for _, err := range bad {
			if strings.Contains(err.Error(), key) && len(key) >= 6 {
				return nil, err
			}
		}
	}
	return nil, errs.New(errs.NotFound, "no actor %q", q.Actor).WithHint("avatar list shows the actors; avatar add registers one")
}

// ActorList is the content of the libraries.
type ActorList struct {
	Actors   []*ActorView `json:"actors"`
	Problems []string     `json:"problems,omitempty"` // damaged actors
}

func (e *Engine) Actors(projectPath, scope string) (*ActorList, error) {
	libs, err := e.libraries(projectPath, scope)
	if err != nil {
		return nil, err
	}
	out := &ActorList{Actors: []*ActorView{}}
	for _, l := range libs {
		all, bad := l.List()
		for _, a := range all {
			out.Actors = append(out.Actors, &ActorView{l.Scope, a, l})
		}
		for _, err := range bad {
			out.Problems = append(out.Problems, err.Error())
		}
	}
	return out, nil
}

// PictureRequest selects a picture file and the part of it to use.
type PictureRequest struct {
	File  string
	Crop  *actor.Box
	Face  int // from the left, starting at 1; 0 for the whole picture
	Role  string
	Label string
}

func (e *Engine) picture(r PictureRequest, human bool) (*actor.Picture, error) {
	path, err := e.Path(r.File)
	if err != nil {
		return nil, err
	}
	p, err := actor.Load(path)
	if err != nil {
		return nil, err
	}
	return p, p.Select(r.Crop, r.Face, human)
}

// Faces is what face detection found in a picture.
type Faces struct {
	Width  int          `json:"width"`
	Height int          `json:"height"`
	Faces  []actor.Face `json:"faces"`
	JPEG   []byte       `json:"-"` // the picture with the faces marked
	Path   string       `json:"path,omitempty"`
}

// FindFaces shows the human faces in a picture, for choosing one.
func (e *Engine) FindFaces(file, output string, overwrite bool) (*Faces, error) {
	path, err := e.Path(file)
	if err != nil {
		return nil, err
	}
	p, err := actor.Load(path)
	if err != nil {
		return nil, err
	}
	f, err := p.Faces()
	if err != nil {
		return nil, err
	}
	out := &Faces{Width: p.Image.Bounds().Dx(), Height: p.Image.Bounds().Dy(), Faces: f}
	if out.JPEG, err = preview(p, 1000, f); err != nil {
		return nil, err
	}
	out.Path, err = e.SaveJPEG(output, overwrite, out.JPEG)
	return out, err
}

func preview(p *actor.Picture, size int, faces []actor.Face) ([]byte, error) {
	var b bytes.Buffer
	err := jpeg.Encode(&b, p.Preview(size, faces), &jpeg.Options{Quality: 88})
	return b.Bytes(), err
}

// SaveJPEG writes a preview, unless output is empty.
func (e *Engine) SaveJPEG(output string, overwrite bool, data []byte) (string, error) {
	if output == "" {
		return "", nil
	}
	path, err := e.Path(output)
	if err != nil {
		return "", err
	}
	if x := strings.ToLower(filepath.Ext(path)); x != ".jpg" && x != ".jpeg" {
		return "", errs.New(errs.Usage, "the preview must be a .jpg file")
	}
	if err := vacant(path, overwrite); err != nil {
		return "", err
	}
	return path, project.WriteAtomic(path, data)
}

// ActorAdd registers an actor.
type ActorAdd struct {
	Project string
	Scope   string // default project if there is one, else user
	Picture PictureRequest
	ActorChanges
}

// ActorChanges are the fields to set. Nil and empty ones stay as they are.
type ActorChanges struct {
	Name         string            `json:"name,omitempty" jsonschema:"display name, unique in its library"`
	Description  *string           `json:"description,omitempty" jsonschema:"free text about the character"`
	Style        string            `json:"style,omitempty" jsonschema:"photo, illustration, cartoon or 3d"`
	FaceType     string            `json:"faceType,omitempty" jsonschema:"human (default) or other, for characters without a human face"`
	Appearance   map[string]string `json:"appearance,omitempty" jsonschema:"facts such as hair or clothing; an empty value removes one"`
	Providers    map[string]string `json:"providers,omitempty" jsonschema:"preferred provider by capability, speech or talking; an empty value removes one"`
	Likeness     string            `json:"likeness,omitempty" jsonschema:"what the user states about the person shown: fictional, self, authorized, public_domain or unspecified. Never guess it: ask the user"`
	Consent      *string           `json:"consent,omitempty" jsonschema:"where the person's permission is recorded; needed for authorized"`
	VoiceConsent *string           `json:"voiceConsent,omitempty" jsonschema:"the same for the use of a real person's voice"`
	Restrictions []string          `json:"restrictions,omitempty" jsonschema:"limits on the use of generated footage; replaces the list"`
	Attribution  *string           `json:"attribution,omitempty" jsonschema:"credit that has to be given"`
}

func (e *Engine) change(a *actor.Actor, c ActorChanges) error {
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	setp := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	merge := func(dst *map[string]string, src map[string]string) {
		if *dst == nil && len(src) > 0 {
			*dst = map[string]string{}
		}
		for k, v := range src {
			if (*dst)[k] = v; v == "" {
				delete(*dst, k)
			}
		}
	}
	if len(c.Providers) > 0 {
		reg, err := e.providers()
		if err != nil {
			return err
		}
		for k, v := range c.Providers {
			if err := reg.CheckPreference(k, v); err != nil {
				return err
			}
		}
	}
	set(&a.Name, c.Name)
	set(&a.Style, c.Style)
	set(&a.Face, c.FaceType)
	set(&a.Rights.Likeness, c.Likeness)
	setp(&a.Description, c.Description)
	setp(&a.Rights.Consent, c.Consent)
	setp(&a.Rights.VoiceConsent, c.VoiceConsent)
	setp(&a.Rights.Attribution, c.Attribution)
	merge(&a.Appearance, c.Appearance)
	merge(&a.Providers, c.Providers)
	if c.Restrictions != nil {
		a.Rights.Restrictions = slices.DeleteFunc(slices.Clone(c.Restrictions), func(s string) bool { return strings.TrimSpace(s) == "" })
	}
	return nil
}

func (e *Engine) AddActor(r ActorAdd) (*ActorView, error) {
	if r.Scope == "" {
		r.Scope = ProjectScope
		if _, _, err := e.Load(r.Project); r.Project == "" && e.UserActors && err != nil && errs.From(err).Code == errs.NotFound {
			r.Scope = UserScope
		}
	}
	l, err := e.library(r.Project, r.Scope)
	if err != nil {
		return nil, err
	}
	p, err := e.picture(r.Picture, r.FaceType != "other")
	if err != nil {
		return nil, err
	}
	a := actor.Actor{}
	if err := e.change(&a, r.ActorChanges); err != nil {
		return nil, err
	}
	n, err := l.Add(a, p, r.Picture.Role)
	if err != nil {
		return nil, err
	}
	return &ActorView{l.Scope, n, l}, nil
}

type addPicture = func(*actor.Picture, string, string) (*actor.Reference, error)

func (e *Engine) updateActor(q ActorQuery, edit func(*actor.Actor, addPicture) error) (*ActorView, error) {
	if q.Version != 0 {
		return nil, errs.New(errs.Usage, "only the current version of an actor can be changed")
	}
	v, err := e.Actor(q)
	if err != nil {
		return nil, err
	}
	a, err := v.library.Update(v.ID, edit)
	if err != nil {
		return nil, err
	}
	return &ActorView{v.Scope, a, v.library}, nil
}

func (e *Engine) UpdateActor(q ActorQuery, c ActorChanges) (*ActorView, error) {
	return e.updateActor(q, func(a *actor.Actor, _ addPicture) error { return e.change(a, c) })
}

// AddReference adds a picture; primary makes it the one that is animated.
func (e *Engine) AddReference(q ActorQuery, r PictureRequest, primary bool) (*ActorView, error) {
	return e.updateActor(q, func(a *actor.Actor, add addPicture) error {
		p, err := e.picture(r, a.Face != "other")
		if err != nil {
			return err
		}
		role := r.Role
		if role == "" {
			role = "face"
		}
		x, err := add(p, role, r.Label)
		if err == nil && primary {
			a.Primary = x.ID
		}
		return err
	})
}

// EditReference makes a picture the primary one, or removes it from the current
// version.
func (e *Engine) EditReference(q ActorQuery, ref string, remove bool) (*ActorView, error) {
	return e.updateActor(q, func(a *actor.Actor, _ addPicture) error {
		x, err := a.Reference(ref)
		if err != nil {
			return err
		}
		if !remove {
			a.Primary = x.ID
			return nil
		}
		if x.ID == a.Primary {
			return errs.New(errs.Conflict, "%s is the primary picture", x.ID).WithHint("make another one primary first")
		}
		id := x.ID
		a.References = slices.DeleteFunc(a.References, func(r actor.Reference) bool { return r.ID == id })
		return nil
	})
}

// SetVoice replaces the actor's voice; nil removes it.
func (e *Engine) SetVoice(q ActorQuery, v *actor.Voice) (*ActorView, error) {
	if v != nil {
		reg, err := e.providers()
		if err != nil {
			return nil, err
		}
		if err := reg.CheckPreference(provider.Speech, v.Provider); err != nil {
			return nil, err
		}
	}
	return e.updateActor(q, func(a *actor.Actor, _ addPicture) error { a.Voice = v; return nil })
}

func (e *Engine) RemoveActor(q ActorQuery) (*ActorView, error) {
	v, err := e.Actor(q)
	if err != nil {
		return nil, err
	}
	return v, v.library.Remove(v.ID)
}

// CopyActor duplicates an actor under a new name, into scope to if given.
func (e *Engine) CopyActor(q ActorQuery, name, to string) (*ActorView, error) {
	v, err := e.Actor(q)
	if err != nil {
		return nil, err
	}
	l := v.library
	if to != "" {
		if l, err = e.library(q.Project, to); err != nil {
			return nil, err
		}
	}
	if name == "" && l.Scope != v.Scope {
		name = v.Name
	}
	a, err := v.library.Duplicate(v.ID, name, l)
	if err != nil {
		return nil, err
	}
	return &ActorView{l.Scope, a, l}, nil
}

// ActorSheet shows all pictures of an actor as one JPEG image.
func (e *Engine) ActorSheet(q ActorQuery) (*ActorView, []byte, error) {
	v, err := e.Actor(q)
	if err != nil {
		return nil, nil, err
	}
	var pics []*actor.Picture
	for i := range v.References {
		path, err := v.library.File(v.Actor, &v.References[i])
		if err != nil {
			return nil, nil, err
		}
		p, err := actor.Load(path)
		if err != nil {
			return nil, nil, err
		}
		pics = append(pics, p)
	}
	b, err := actor.Sheet(pics)
	return v, b, err
}

// ExportActor writes an actor package.
func (e *Engine) ExportActor(q ActorQuery, output string, overwrite bool) (string, error) {
	v, err := e.Actor(q)
	if err != nil {
		return "", err
	}
	path, err := e.Path(output)
	if err != nil {
		return "", err
	}
	if err := vacant(path, overwrite); err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := v.library.Export(v.ID, &b); err != nil {
		return "", err
	}
	return path, project.WriteAtomic(path, b.Bytes())
}

func (e *Engine) ImportActor(projectPath, scope, file, name string) (*ActorView, error) {
	if scope == "" {
		scope = ProjectScope
	}
	l, err := e.library(projectPath, scope)
	if err != nil {
		return nil, err
	}
	path, err := e.Path(file)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		return nil, errs.New(errs.NotFound, "%s does not exist", path)
	}
	a, err := l.Import(path, name)
	if err != nil {
		return nil, err
	}
	return &ActorView{l.Scope, a, l}, nil
}

// ProviderView is a provider with its state on this computer.
type ProviderView struct {
	provider.Spec
	Status  provider.Status `json:"status"`
	Allowed *bool           `json:"allowed,omitempty"` // for external services
}

// ProviderList also shows what would be used.
type ProviderList struct {
	Providers     []ProviderView    `json:"providers"`
	Preferences   map[string]string `json:"userPreferences"`
	Project       map[string]string `json:"projectPreferences,omitempty"`
	MaxCharacters int               `json:"maxCharacters"`
}

func (e *Engine) ListProviders(projectPath string) (*ProviderList, error) {
	reg, err := e.providers()
	if err != nil {
		return nil, err
	}
	c, err := reg.Config()
	if err != nil {
		return nil, err
	}
	out := &ProviderList{Providers: []ProviderView{}, Preferences: map[string]string{}, MaxCharacters: c.MaxCharacters}
	for k, v := range c.Preferences {
		out.Preferences[k] = v
	}
	if p, _, err := e.Load(projectPath); err == nil {
		out.Project = p.Providers
	} else if projectPath != "" || errs.From(err).Code != errs.NotFound {
		return nil, err
	}
	for _, p := range reg.All() {
		v := ProviderView{Spec: p.Spec(), Status: p.Status()}
		if v.Cloud {
			ok := slices.Contains(c.Allowed, v.ID)
			v.Allowed = &ok
		}
		out.Providers = append(out.Providers, v)
	}
	return out, nil
}

// Registry gives access to the user's provider configuration.
func (e *Engine) Registry() (*provider.Registry, error) { return e.providers() }

type ProviderPreferArgs struct {
	Capability string `json:"capability" jsonschema:"speech or talking"`
	Provider   string `json:"provider,omitempty" jsonschema:"provider id, see provider_list; empty removes the preference"`
}

func init() {
	define("provider_prefer", "Set the project's provider for a capability. An actor's own provider and one named in a request come first.", func(e *edit, a ProviderPreferArgs) (map[string]string, error) {
		reg, err := e.eng.providers()
		if err != nil {
			return nil, err
		}
		if err := reg.CheckPreference(a.Capability, a.Provider); err != nil {
			return nil, err
		}
		if e.P.Providers == nil {
			e.P.Providers = map[string]string{}
		}
		if e.P.Providers[a.Capability] = a.Provider; a.Provider == "" {
			delete(e.P.Providers, a.Capability)
		}
		return e.P.Providers, nil
	})
}
