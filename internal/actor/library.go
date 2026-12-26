package actor

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

// Library is a directory with one subdirectory for each actor:
//
//	<uuid>/actor.json          the current version
//	<uuid>/versions/0001.json  every version
//	<uuid>/refs/<sha256>.png   the pictures of all versions
type Library struct {
	Dir   string
	Scope string // project or user
}

func (l Library) dir(id string) string { return filepath.Join(l.Dir, id) }

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func read(path string) (*Actor, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	a := &Actor{}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(a); err != nil {
		return nil, errs.New(errs.Validation, "%s is not a valid actor file: %s", path, err)
	}
	return a, a.validate()
}

// List returns all actors by name. Damaged ones are reported, not hidden.
func (l Library) List() ([]*Actor, []error) {
	entries, _ := os.ReadDir(l.Dir)
	out, bad := []*Actor{}, []error{}
	for _, e := range entries {
		if !idRE.MatchString(e.Name()) {
			continue
		}
		a, err := read(filepath.Join(l.dir(e.Name()), "actor.json"))
		if err == nil && a.ID != e.Name() {
			err = errs.New(errs.Validation, "actor directory %s holds actor %s", e.Name(), a.ID)
		}
		if err != nil {
			bad = append(bad, err)
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, bad
}

// Version returns an actor as it was; 0 is the current version.
func (l Library) Version(id string, n int) (*Actor, error) {
	if !idRE.MatchString(id) {
		return nil, errs.New(errs.Usage, "invalid actor id %q", id)
	}
	path := filepath.Join(l.dir(id), "actor.json")
	if n != 0 {
		path = filepath.Join(l.dir(id), "versions", fmt.Sprintf("%04d.json", n))
	}
	a, err := read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errs.New(errs.NotFound, "no version %d of actor %s", n, id)
	}
	return a, err
}

// File returns the path of a reference after checking that the picture is the one
// that was added.
func (l Library) File(a *Actor, r *Reference) (string, error) {
	path := filepath.Join(l.dir(a.ID), "refs", r.File)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 4*maxFile {
		return "", errs.New(errs.Media, "the picture %s of actor %s is missing", r.ID, a.Name)
	}
	b, err := os.ReadFile(path)
	if err == nil && sum(b) != r.SHA256 {
		err = errs.New(errs.Media, "the picture %s of actor %s was changed or damaged", r.ID, a.Name)
	}
	return path, err
}

func (l Library) lock() (func(), error) {
	return project.Lock(filepath.Join(l.Dir, ".lock"), l.Scope+" actor library")
}

// save writes a version. The current file is replaced last, so that an
// interruption leaves the previous version in place.
func (l Library) save(a *Actor) error {
	if err := a.validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := project.WriteAtomic(filepath.Join(l.dir(a.ID), "versions", fmt.Sprintf("%04d.json", a.Version)), b); err != nil {
		return err
	}
	return project.WriteAtomic(filepath.Join(l.dir(a.ID), "actor.json"), b)
}

func (l Library) named(name, except string) error {
	all, _ := l.List()
	for _, a := range all {
		if a.ID != except && strings.EqualFold(a.Name, strings.TrimSpace(name)) {
			return errs.New(errs.Conflict, "the %s library already has an actor named %s (%s)", l.Scope, a.Name, a.ID).
				WithHint("choose another name, or add a picture to that actor with avatar reference add")
		}
	}
	return nil
}

// addPicture stores a picture and appends the reference to the actor.
func (l Library) addPicture(a *Actor, p *Picture, role, label string) (*Reference, error) {
	if err := oneOf("role", role, Roles); err != nil {
		return nil, err
	}
	data, w, h, err := p.encode()
	if err != nil {
		return nil, err
	}
	r := Reference{Role: role, Label: strings.TrimSpace(label), SHA256: sum(data), Width: w, Height: h, Source: p.Source, Added: now()}
	r.File = r.SHA256 + ".png"
	n := 0
	for _, x := range a.References {
		if x.SHA256 == r.SHA256 && x.Role == role {
			return nil, errs.New(errs.Conflict, "actor %s already has this picture as %s", a.Name, x.ID)
		}
		if r.Label != "" && x.Label == r.Label {
			return nil, errs.New(errs.Conflict, "actor %s already has a reference labelled %s", a.Name, r.Label)
		}
		var k int
		fmt.Sscanf(x.ID, "ref_%d", &k)
		n = max(n, k)
	}
	r.ID = fmt.Sprintf("ref_%d", n+1)
	a.References = append(a.References, r)
	return &a.References[len(a.References)-1], project.WriteAtomic(filepath.Join(l.dir(a.ID), "refs", r.File), data)
}

func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// Add registers a new actor with its primary picture. The fields that describe the
// actor are taken from a.
func (l Library) Add(a Actor, p *Picture, role string) (*Actor, error) {
	unlock, err := l.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := l.named(a.Name, ""); err != nil {
		return nil, err
	}
	a.SchemaVersion, a.ID, a.Version, a.Created = SchemaVersion, newID(), 1, now()
	a.Updated, a.References = a.Created, nil
	if a.Face == "" {
		a.Face = "human"
	}
	if a.Rights.Likeness == "" {
		a.Rights.Likeness = Unspecified
	}
	if role == "" {
		role = "face"
	}
	return &a, l.create(&a, func() error {
		r, err := l.addPicture(&a, p, role, "")
		if err != nil {
			return err
		}
		a.Primary = r.ID
		return l.save(&a)
	})
}

// create removes the actor's directory again if f fails.
func (l Library) create(a *Actor, f func() error) error {
	err := f()
	if err != nil {
		os.RemoveAll(l.dir(a.ID))
	}
	return err
}

// Update changes an actor and saves it as a new version. Within edit, add stores
// another picture.
func (l Library) Update(id string, edit func(a *Actor, add func(p *Picture, role, label string) (*Reference, error)) error) (*Actor, error) {
	unlock, err := l.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	a, err := l.Version(id, 0)
	if err != nil {
		return nil, err
	}
	name := a.Name
	if err := edit(a, func(p *Picture, role, label string) (*Reference, error) { return l.addPicture(a, p, role, label) }); err != nil {
		return nil, err
	}
	if a.Name != name {
		if err := l.named(a.Name, a.ID); err != nil {
			return nil, err
		}
	}
	a.Version++
	a.Updated = now()
	return a, l.save(a)
}

// Duplicate copies an actor under a new id and name, into the library to.
func (l Library) Duplicate(id, name string, to Library) (*Actor, error) {
	a, err := l.Version(id, 0)
	if err != nil {
		return nil, err
	}
	files, err := l.pictures(a)
	if err != nil {
		return nil, err
	}
	a.ID, a.Name = newID(), name
	return to.put(a, files)
}

func (l Library) pictures(a *Actor) (map[string][]byte, error) {
	files := map[string][]byte{}
	for i := range a.References {
		path, err := l.File(a, &a.References[i])
		if err != nil {
			return nil, err
		}
		if files[a.References[i].File], err = os.ReadFile(path); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// put stores a complete actor from elsewhere.
func (l Library) put(a *Actor, files map[string][]byte) (*Actor, error) {
	unlock, err := l.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := a.validate(); err != nil { // the id becomes a path
		return nil, err
	}
	if _, err := os.Lstat(l.dir(a.ID)); err == nil {
		return nil, errs.New(errs.Conflict, "the %s library already has actor %s", l.Scope, a.ID).WithHint("import it as a new actor by giving it a new name")
	}
	if err := l.named(a.Name, ""); err != nil {
		return nil, err
	}
	return a, l.create(a, func() error {
		for name, data := range files {
			if err := project.WriteAtomic(filepath.Join(l.dir(a.ID), "refs", name), data); err != nil {
				return err
			}
		}
		return l.save(a)
	})
}

// Remove deletes an actor with all versions and pictures. Generated footage stays.
func (l Library) Remove(id string) error {
	unlock, err := l.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := l.Version(id, 0); err != nil && errs.From(err).Code == errs.NotFound || !idRE.MatchString(id) {
		return errs.New(errs.NotFound, "no actor %s", id)
	}
	return os.RemoveAll(l.dir(id))
}

// Export writes the current version of an actor to a package, a ZIP file.
func (l Library) Export(id string, w io.Writer) error {
	a, err := l.Version(id, 0)
	if err != nil {
		return err
	}
	files, err := l.pictures(a)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	z := zip.NewWriter(w)
	add := func(name string, data []byte) {
		if err == nil {
			var f io.Writer
			if f, err = z.Create(name); err == nil {
				_, err = f.Write(data)
			}
		}
	}
	add("actor.json", b)
	for _, r := range a.References { // in a stable order
		if data, ok := files[r.File]; ok {
			add("refs/"+r.File, data)
			delete(files, r.File)
		}
	}
	if err != nil {
		return err
	}
	return z.Close()
}

// Import adds an actor from a package. A name makes it a new actor.
func (l Library) Import(path, name string) (*Actor, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, errs.New(errs.Media, "%s is not an actor package", path)
	}
	defer z.Close()
	get := func(name string, limit int64) ([]byte, error) {
		for _, f := range z.File {
			if f.Name == name {
				r, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer r.Close()
				b, err := io.ReadAll(io.LimitReader(r, limit+1))
				if err == nil && int64(len(b)) > limit {
					err = errs.New(errs.Media, "%s in the actor package is too large", name)
				}
				return b, err
			}
		}
		return nil, errs.New(errs.Media, "the actor package has no %s", name)
	}
	b, err := get("actor.json", 1<<20)
	if err != nil {
		return nil, err
	}
	a := &Actor{}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(a); err != nil {
		return nil, errs.New(errs.Validation, "the actor package is not valid: %s", err)
	}
	if name != "" {
		a.ID, a.Name = newID(), name
	}
	if err := a.validate(); err != nil {
		return nil, err
	}
	if len(a.References) > 200 {
		return nil, errs.New(errs.Validation, "the actor package has too many pictures")
	}
	files := map[string][]byte{}
	for _, r := range a.References {
		if files[r.File] != nil {
			continue
		}
		data, err := get("refs/"+r.File, maxFile)
		if err != nil {
			return nil, err
		}
		c, err := pngSize(data)
		if err != nil || sum(data) != r.SHA256 || c.Width != r.Width || c.Height != r.Height || c.Width*c.Height > maxPixels {
			return nil, errs.New(errs.Validation, "the picture %s in the actor package is damaged", r.ID)
		}
		files[r.File] = data
	}
	return l.put(a, files)
}
