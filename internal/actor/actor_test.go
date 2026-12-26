package actor

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

func write(t *testing.T, name string, im image.Image) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func plain(w, h int, c color.Color) *image.NRGBA {
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			im.Set(x, y, c)
		}
	}
	return im
}

func load(t *testing.T, path string) *Picture {
	t.Helper()
	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func code(t *testing.T, err error, want errs.Code) {
	t.Helper()
	if err == nil || errs.From(err).Code != want {
		t.Helper()
		t.Errorf("got %v, want %s", err, want)
	}
}

func TestVersions(t *testing.T) {
	l := Library{t.TempDir(), "project"}
	red := write(t, "red.png", plain(100, 80, color.NRGBA{255, 0, 0, 255}))
	a, err := l.Add(Actor{Name: "Oliver"}, load(t, red), "")
	if err != nil {
		t.Fatal(err)
	}
	if !idRE.MatchString(a.ID) || a.Version != 1 || a.Rights.Likeness != Unspecified || a.Face != "human" {
		t.Fatalf("%+v", a)
	}
	code(t, a.Usable(), errs.Forbidden)
	_, err = l.Add(Actor{Name: "oliver"}, load(t, red), "")
	code(t, err, errs.Conflict)

	blue := load(t, write(t, "blue.png", plain(100, 80, color.NRGBA{0, 0, 255, 255})))
	b, err := l.Update(a.ID, func(a *Actor, add func(*Picture, string, string) (*Reference, error)) error {
		_, err := add(blue, "costume", "coat")
		return err
	})
	if err != nil || b.Version != 2 || len(b.References) != 2 {
		t.Fatalf("%+v %v", b, err)
	}
	if r, err := b.Reference("coat"); err != nil || r.ID != "ref_2" {
		t.Errorf("%+v %v", r, err)
	}
	// A failed change leaves the actor as it was.
	_, err = l.Update(a.ID, func(a *Actor, _ func(*Picture, string, string) (*Reference, error)) error {
		a.Rights.Likeness = Authorized
		return nil
	})
	code(t, err, errs.Usage)
	if now, err := l.Version(a.ID, 0); err != nil || now.Version != 2 || now.Rights.Likeness != Unspecified {
		t.Errorf("%+v %v", now, err)
	}
	if old, err := l.Version(a.ID, 1); err != nil || len(old.References) != 1 {
		t.Errorf("%+v %v", old, err)
	}
	_, err = l.Version("../../etc", 0)
	code(t, err, errs.Usage)

	// Pictures that were changed behind our back are refused.
	path, err := l.File(b, &b.References[0])
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, []byte("x"), 0o644)
	_, err = l.File(b, &b.References[0])
	code(t, err, errs.Media)

	if err := l.Remove(a.ID); err != nil {
		t.Fatal(err)
	}
	if all, bad := l.List(); len(all)+len(bad) != 0 {
		t.Errorf("%v %v", all, bad)
	}
	code(t, l.Remove(a.ID), errs.NotFound)
	code(t, l.Remove(".."), errs.NotFound)
}

func TestPackage(t *testing.T) {
	l, other := Library{t.TempDir(), "project"}, Library{t.TempDir(), "user"}
	a, err := l.Add(Actor{Name: "Oliver", Rights: Rights{Likeness: Fictional, Attribution: "me"}}, load(t, write(t, "a.png", plain(100, 80, color.White))), "")
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := l.Export(a.ID, &b); err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(t.TempDir(), "a.zip")
	os.WriteFile(pack, b.Bytes(), 0o644)
	c, err := other.Import(pack, "")
	if err != nil || c.ID != a.ID || c.Rights.Attribution != "me" {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := other.File(c, &c.References[0]); err != nil {
		t.Error(err)
	}
	_, err = other.Import(pack, "")
	code(t, err, errs.Conflict)
	if d, err := other.Import(pack, "Copy"); err != nil || d.ID == a.ID {
		t.Errorf("%+v %v", d, err)
	}

	// A changed picture or file name must not get in.
	change := func(edit func(name string, data []byte) (string, []byte)) string {
		z, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
		var out bytes.Buffer
		w := zip.NewWriter(&out)
		for _, f := range z.File {
			r, _ := f.Open()
			data, _ := io.ReadAll(r)
			name, data := edit(f.Name, data)
			x, _ := w.Create(name)
			x.Write(data)
		}
		w.Close()
		path := filepath.Join(t.TempDir(), "bad.zip")
		os.WriteFile(path, out.Bytes(), 0o644)
		return path
	}
	third := Library{t.TempDir(), "user"}
	for name, edit := range map[string]func(string, []byte) (string, []byte){
		"picture": func(n string, d []byte) (string, []byte) {
			if strings.HasSuffix(n, ".png") {
				d = append(d, 0)
			}
			return n, d
		},
		"path": func(n string, d []byte) (string, []byte) {
			return n, bytes.ReplaceAll(d, []byte(a.References[0].File), []byte("../../../evil.png"))
		},
		"id": func(n string, d []byte) (string, []byte) {
			return n, bytes.ReplaceAll(d, []byte(a.ID), []byte("../evil"))
		},
	} {
		if _, err := third.Import(change(edit), ""); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if all, bad := third.List(); len(all)+len(bad) != 0 {
		t.Error("something of a bad package was stored")
	}
}

func TestFaces(t *testing.T) {
	p := load(t, "testdata/two.jpg")
	f, err := p.Faces()
	if err != nil || len(f) != 2 || f[0].Box.X > 250 || f[1].Box.X < 500 {
		t.Fatalf("%+v %v", f, err)
	}
	code(t, p.Select(nil, 0, true), errs.Validation) // nobody is chosen by accident
	code(t, p.Select(nil, 3, true), errs.NotFound)
	if err := p.Select(nil, 2, true); err != nil {
		t.Fatal(err)
	}
	c := p.Source.Crop
	if c.X < f[0].Box.X+f[0].Box.Width || c.X > f[1].Box.X || c.Y > f[1].Box.Y || c.X+c.Width < f[1].Box.X+f[1].Box.Width {
		t.Errorf("crop %+v for %+v", c, f[1].Box)
	}
	if err := p.Select(nil, 0, false); err != nil {
		t.Error(err)
	}
	if err := p.Select(&Box{880, 0, 100, 100}, 0, true); err != nil {
		t.Fatal(err)
	}
	_, _, _, err = p.encode()
	code(t, err, errs.Usage)
}

// Phones store photos sideways and note how to turn them.
func TestOrientation(t *testing.T) {
	upright := plain(96, 64, color.White)
	for y := range 32 {
		for x := range 32 {
			upright.Set(x, y, color.Black) // top left
			upright.Set(95-x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	// How the sensor's picture relates to the upright one, by the Exif definition of
	// where its first row and column are.
	stored := map[int]func(x, y int) (int, int){
		1: func(x, y int) (int, int) { return x, y }, 2: func(x, y int) (int, int) { return 95 - x, y },
		3: func(x, y int) (int, int) { return 95 - x, 63 - y }, 4: func(x, y int) (int, int) { return x, 63 - y },
		5: func(x, y int) (int, int) { return y, x }, 6: func(x, y int) (int, int) { return 95 - y, x },
		7: func(x, y int) (int, int) { return 95 - y, 63 - x }, 8: func(x, y int) (int, int) { return y, 63 - x },
	}
	for o, at := range stored {
		w, h := 96, 64
		if o >= 5 {
			w, h = h, w
		}
		im := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				im.Set(x, y, upright.At(at(x, y)))
			}
		}
		var b bytes.Buffer
		jpeg.Encode(&b, im, &jpeg.Options{Quality: 100})
		tiff := append([]byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01"), 0, byte(o), 0, 0, 0, 0, 0, 0)
		exif := append([]byte("Exif\x00\x00"), tiff...)
		file := binary.BigEndian.AppendUint16([]byte{0xff, 0xd8, 0xff, 0xe1}, uint16(len(exif)+2))
		file = append(append(file, exif...), b.Bytes()[2:]...)
		path := filepath.Join(t.TempDir(), "p.jpg")
		os.WriteFile(path, file, 0o644)
		p := load(t, path)
		if s := p.Image.Bounds().Size(); s != image.Pt(96, 64) {
			t.Errorf("orientation %d: size %v", o, s)
			continue
		}
		r0, _, _, _ := p.Image.At(10, 10).RGBA()
		r1, g1, _, _ := p.Image.At(85, 10).RGBA()
		if r0 > 0x2000 || r1 < 0xe000 || g1 > 0x2000 {
			t.Errorf("orientation %d is turned wrongly", o)
		}
	}
}

func TestBadPictures(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "none.png"))
	code(t, err, errs.NotFound)
	text := filepath.Join(t.TempDir(), "a.png")
	os.WriteFile(text, []byte("not a picture"), 0o644)
	_, err = Load(text)
	code(t, err, errs.Media)
	_, err = Library{t.TempDir(), "user"}.Add(Actor{Name: "Tiny"}, load(t, write(t, "t.png", plain(20, 20, color.White))), "")
	code(t, err, errs.Validation)
}
