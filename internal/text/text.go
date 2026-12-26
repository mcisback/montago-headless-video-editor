// Package text lays out and rasterizes titles and captions without FFmpeg,
// whose text filters are missing from common builds.
package text

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

// Scripts that need shaping or right-to-left layout, which this package does not
// do; drawing them anyway would produce wrong text.
var complex = []*unicode.RangeTable{
	unicode.Arabic, unicode.Hebrew, unicode.Syriac, unicode.Thaana, unicode.Nko, unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi,
	unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala, unicode.Thai,
	unicode.Lao, unicode.Tibetan, unicode.Myanmar, unicode.Khmer, unicode.Mongolian,
}

// Fonts loads each font once.
type Fonts struct {
	cache map[string]*sfnt.Font
}

func (f *Fonts) load(path string, bold bool) (*sfnt.Font, error) {
	key := path
	if path == "" && bold {
		key = "\x00bold"
	}
	if x := f.cache[key]; x != nil {
		return x, nil
	}
	data := goregular.TTF
	if path == "" && bold {
		data = gobold.TTF
	} else if path != "" {
		st, err := os.Stat(path)
		if err != nil {
			return nil, errs.New(errs.NotFound, "font %s does not exist", path)
		}
		if !st.Mode().IsRegular() || st.Size() > 128<<20 {
			return nil, errs.New(errs.Media, "%s is not a usable font file", path)
		}
		if data, err = os.ReadFile(path); err != nil {
			return nil, err
		}
	}
	var x *sfnt.Font
	c, err := opentype.ParseCollection(data) // also accepts single fonts
	if err == nil {
		x, err = c.Font(0)
	}
	if err != nil {
		return nil, errs.New(errs.Media, "cannot read font %s: %s", path, err)
	}
	if f.cache == nil {
		f.cache = map[string]*sfnt.Font{}
	}
	f.cache[key] = x
	return x, nil
}

// Style is a resolved style: Font is an absolute path or empty.
type Style = project.TextStyle

func withDefaults(s Style, canvasH int) Style {
	def := func(v *float64, d float64) {
		if *v == 0 {
			*v = d
		}
	}
	def(&s.Size, float64(canvasH)/18)
	def(&s.MaxWidth, 0.9)
	def(&s.LineSpacing, 1.2)
	if s.Color == "" {
		s.Color = "#ffffff"
	}
	return s
}

// CaptionStyle is the default look of burned-in captions.
func CaptionStyle(canvasH int) Style {
	return Style{Size: float64(canvasH) / 20, Color: "#ffffff", OutlineColor: "#000000", OutlineWidth: max(1, math.Round(float64(canvasH)/360)), MaxWidth: 0.8}
}

func parseColor(s string) color.NRGBA {
	v, _ := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	if len(s) == 9 {
		return color.NRGBA{uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v)}
	}
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

// Check reports text this package cannot draw correctly.
func (f *Fonts) Check(content string, s Style) error {
	x, err := f.load(s.Font, s.Bold)
	if err != nil {
		return err
	}
	var buf sfnt.Buffer
	var missing []string
	for _, r := range content {
		if unicode.IsControl(r) {
			continue
		}
		if unicode.In(r, complex...) {
			return errs.New(errs.Unsupported, "text with %q needs complex script layout, which is not supported", r)
		}
		if g, err := x.GlyphIndex(&buf, r); (err != nil || g == 0) && !strings.Contains(strings.Join(missing, ""), string(r)) {
			missing = append(missing, string(r))
		}
	}
	if missing != nil {
		return errs.New(errs.Validation, "the font has no glyph for: %s", strings.Join(missing[:min(len(missing), 20)], " ")).
			WithHint("set a font file that covers this text")
	}
	return nil
}

// wrap breaks text at spaces, and inside words longer than a line.
func wrap(face font.Face, content string, limit fixed.Int26_6) []string {
	var lines []string
	content = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ").Replace(content)
	for _, para := range strings.Split(content, "\n") {
		line := ""
		for _, w := range strings.Fields(para) {
			joined := w
			if line != "" {
				joined = line + " " + w
			}
			if font.MeasureString(face, joined) <= limit {
				line = joined
				continue
			}
			if line != "" {
				lines = append(lines, line)
			}
			line = ""
			for _, r := range w {
				if line != "" && font.MeasureString(face, line+string(r)) > limit {
					lines = append(lines, line)
					line = ""
				}
				line += string(r)
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// Lines returns how many lines text is drawn on.
func (f *Fonts) Lines(content string, s Style, canvasW, canvasH int) (int, error) {
	s = withDefaults(s, canvasH)
	x, err := f.load(s.Font, s.Bold)
	if err != nil {
		return 0, err
	}
	face, err := opentype.NewFace(x, &opentype.FaceOptions{Size: s.Size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return 0, err
	}
	defer face.Close()
	return len(wrap(face, content, fixed.Int26_6(s.MaxWidth*float64(canvasW)*64))), nil
}

// Draw rasterizes text to a tightly fitting image with transparency.
func (f *Fonts) Draw(content string, s Style, canvasW, canvasH int) (*image.NRGBA, error) {
	if err := f.Check(content, s); err != nil {
		return nil, err
	}
	s = withDefaults(s, canvasH)
	x, err := f.load(s.Font, s.Bold)
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(x, &opentype.FaceOptions{Size: s.Size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	defer face.Close()
	lines := wrap(face, content, fixed.Int26_6(s.MaxWidth*float64(canvasW)*64))
	m := face.Metrics()
	step := s.Size * s.LineSpacing
	textH := int(math.Ceil(step*float64(len(lines)-1))) + (m.Ascent + m.Descent).Ceil()
	var textW fixed.Int26_6
	for _, l := range lines {
		textW = max(textW, font.MeasureString(face, l))
	}
	outline := 0.0
	if s.OutlineColor != "" {
		outline = s.OutlineWidth
	}
	// The margin holds everything drawn outside the glyph boxes; a small extra
	// covers glyphs that overhang their advance.
	margin := outline + s.Size/8 + 2
	if s.ShadowColor != "" {
		margin = max(margin, outline+s.Size/8+2+max(math.Abs(s.ShadowX), math.Abs(s.ShadowY))+2*s.ShadowBlur)
	}
	if s.Background != "" {
		margin = max(margin, s.Padding)
	}
	pad := int(math.Ceil(margin))
	w, h := textW.Ceil()+2*pad, textH+2*pad
	if w > 4*canvasW || h > 4*canvasH {
		return nil, errs.New(errs.Validation, "the text is far larger than the picture (%dx%d)", w, h).WithHint("use less text or a smaller size")
	}
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	d := font.Drawer{Dst: mask, Src: image.Opaque, Face: face}
	for i, l := range lines {
		free := textW - font.MeasureString(face, l)
		switch s.Align {
		case "left":
			free = 0
		case "", "center":
			free /= 2
		}
		d.Dot = fixed.Point26_6{X: fixed.I(pad) + free, Y: fixed.I(pad) + m.Ascent + fixed.Int26_6(step*float64(i)*64)}
		d.DrawString(l)
	}
	out := image.NewRGBA(mask.Rect)
	if s.Background != "" {
		p := int(math.Ceil(s.Padding))
		r := image.Rect(pad-p, pad-p, w-pad+p, h-pad+p)
		draw.Draw(out, r, image.NewUniform(parseColor(s.Background)), image.Point{}, draw.Over)
	}
	paint := func(m *image.Alpha, c string, dx, dy int) {
		draw.DrawMask(out, out.Rect.Add(image.Pt(dx, dy)), image.NewUniform(parseColor(c)), image.Point{}, m, image.Point{}, draw.Over)
	}
	body := mask
	if outline > 0 {
		body = dilate(mask, outline)
	}
	if s.ShadowColor != "" {
		paint(blur(body, int(math.Round(s.ShadowBlur))), s.ShadowColor, int(math.Round(s.ShadowX)), int(math.Round(s.ShadowY)))
	}
	if outline > 0 {
		paint(body, s.OutlineColor, 0, 0)
	}
	paint(mask, s.Color, 0, 0)
	res := image.NewNRGBA(out.Rect)
	draw.Draw(res, res.Rect, out, image.Point{}, draw.Src)
	return res, nil
}

// dilate grows a mask by a radius, using an exact Euclidean distance transform
// (Felzenszwalb and Huttenlocher), so its cost does not depend on the radius.
func dilate(m *image.Alpha, radius float64) *image.Alpha {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	const far = 1e12
	grid := make([]float64, w*h)
	for y := range h {
		for x := range w {
			grid[y*w+x] = far
			if m.Pix[y*m.Stride+x] >= 128 {
				grid[y*w+x] = 0
			}
		}
	}
	n := max(w, h)
	f, d, v, z := make([]float64, n), make([]float64, n), make([]int, n), make([]float64, n+1)
	line := func(n int) {
		k := 0
		v[0], z[0], z[1] = 0, math.Inf(-1), math.Inf(1)
		for q := 1; q < n; q++ {
			at := func() float64 {
				p := v[k]
				return ((f[q] + float64(q*q)) - (f[p] + float64(p*p))) / float64(2*q-2*p)
			}
			s := at()
			for s <= z[k] {
				k--
				s = at()
			}
			k++
			v[k], z[k], z[k+1] = q, s, math.Inf(1)
		}
		k = 0
		for q := range n {
			for z[k+1] < float64(q) {
				k++
			}
			d[q] = float64((q-v[k])*(q-v[k])) + f[v[k]]
		}
	}
	for x := range w {
		for y := range h {
			f[y] = grid[y*w+x]
		}
		line(h)
		for y := range h {
			grid[y*w+x] = d[y]
		}
	}
	out := image.NewAlpha(m.Rect)
	for y := range h {
		copy(f, grid[y*w:(y+1)*w])
		line(w)
		for x := range w {
			a := radius + 0.5 - math.Sqrt(d[x])
			out.Pix[y*out.Stride+x] = max(m.Pix[y*m.Stride+x], uint8(255*min(1, max(0, a))))
		}
	}
	return out
}

// blur approximates a Gaussian with three box passes.
func blur(m *image.Alpha, radius int) *image.Alpha {
	if radius < 1 {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	src := append([]uint8{}, m.Pix...)
	dst := make([]uint8, len(src))
	r := max(1, radius/2)
	pass := func(count, length, stride, step int) {
		for i := range count {
			sum := 0
			at := func(j int) int {
				if j < 0 || j >= length {
					return 0
				}
				return int(src[i*stride+j*step])
			}
			for j := -r; j <= r; j++ {
				sum += at(j)
			}
			for j := range length {
				dst[i*stride+j*step] = uint8(sum / (2*r + 1))
				sum += at(j+r+1) - at(j-r)
			}
		}
		src, dst = dst, src
	}
	for range 3 {
		pass(h, w, m.Stride, 1)
		pass(w, h, 1, m.Stride)
	}
	return &image.Alpha{Pix: src, Stride: m.Stride, Rect: m.Rect}
}

// PNG encodes quickly rather than tightly; the files are temporary.
func PNG(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	err := enc.Encode(&b, img)
	return b.Bytes(), err
}
