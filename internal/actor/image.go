package actor

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"image"
	_ "image/gif" // decoders
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

const (
	maxFile   = 100 << 20
	maxPixels = 120_000_000
	maxSide   = 4096 // stored pictures are at most this large
	minSide   = 64
)

// Picture is a decoded, upright image.
type Picture struct {
	Image  image.Image
	Source Source
}

// Load reads a picture and turns it the way it was taken.
func Load(path string) (*Picture, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errs.New(errs.NotFound, "cannot read %s", path)
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > maxFile {
		return nil, errs.New(errs.Media, "%s is not a file of at most 100 MB", path)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errs.New(errs.Media, "%s is not a picture Montago can read", path).WithHint("use PNG, JPEG, WebP, GIF, BMP or TIFF")
	}
	if c.Width*c.Height > maxPixels {
		return nil, errs.New(errs.Media, "%s is too large: %dx%d", path, c.Width, c.Height)
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errs.New(errs.Media, "%s is damaged: %s", path, err)
	}
	return &Picture{turn(im, orientation(data)), Source{Name: filepath.Base(path), SHA256: sum(data)}}, nil
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// encode cuts out the crop and returns it as PNG, without any metadata of the
// original, such as where a photo was taken.
func (p *Picture) encode() (data []byte, w, h int, err error) {
	b := p.Image.Bounds()
	r := b
	if c := p.Source.Crop; c != nil {
		r = image.Rect(c.X, c.Y, c.X+c.Width, c.Y+c.Height).Add(b.Min)
		if c.Width <= 0 || c.Height <= 0 || !r.In(b) {
			return nil, 0, 0, errs.New(errs.Usage, "the crop is not inside the picture of %dx%d", b.Dx(), b.Dy())
		}
	}
	w, h = r.Dx(), r.Dy()
	if s := float64(maxSide) / float64(max(w, h)); s < 1 {
		w, h = max(1, int(math.Round(float64(w)*s))), max(1, int(math.Round(float64(h)*s)))
	}
	if min(w, h) < minSide {
		return nil, 0, 0, errs.New(errs.Validation, "a reference needs at least %d pixels in each direction; this one has %dx%d", minSide, w, h)
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	if w == r.Dx() && h == r.Dy() {
		draw.Draw(out, out.Bounds(), p.Image, r.Min, draw.Src)
	} else {
		draw.CatmullRom.Scale(out, out.Bounds(), p.Image, r, draw.Src, nil)
	}
	var buf bytes.Buffer
	err = png.Encode(&buf, out)
	return buf.Bytes(), w, h, err
}

// orientation reads the Exif orientation of a JPEG file, 1 to 8.
func orientation(b []byte) int {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return 1
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if b[i+1] == 0xda || n < 2 || i+2+n > len(b) {
			break
		}
		if s := b[i+4 : i+2+n]; b[i+1] == 0xe1 && len(s) > 14 && string(s[:6]) == "Exif\x00\x00" {
			t := s[6:]
			var o binary.ByteOrder = binary.LittleEndian
			if t[0] == 'M' {
				o = binary.BigEndian
			}
			at := int(o.Uint32(t[4:]))
			if at < 8 || at+2 > len(t) {
				return 1
			}
			for e, k := at+2, int(o.Uint16(t[at:])); k > 0 && e+12 <= len(t); e, k = e+12, k-1 {
				if o.Uint16(t[e:]) == 0x112 {
					if v := int(o.Uint16(t[e+8:])); v >= 1 && v <= 8 {
						return v
					}
					return 1
				}
			}
			return 1
		}
		i += 2 + n
	}
	return 1
}

func turn(im image.Image, o int) image.Image {
	if o == 1 {
		return im
	}
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), im, b.Min, draw.Src)
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			sx, sy := x, y
			if o >= 5 {
				sx, sy = y, x
			}
			switch o { // which source axes run backwards
			case 2, 8:
				sx = w - 1 - sx
			case 3, 7:
				sx, sy = w-1-sx, h-1-sy
			case 4, 6:
				sy = h - 1 - sy
			}
			copy(dst.Pix[dst.PixOffset(x, y):][:4], src.Pix[src.PixOffset(sx, sy):][:4])
		}
	}
	return dst
}

func pngSize(b []byte) (image.Config, error) { return png.DecodeConfig(bytes.NewReader(b)) }
