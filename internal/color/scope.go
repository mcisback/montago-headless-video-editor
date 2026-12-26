package color

import (
	"fmt"
	"image"
	stdcolor "image/color"
	"math"
	"slices"
	"strings"
)

// Scopes are the kinds that Scope draws.
var Scopes = []string{"waveform", "parade", "vectorscope", "histogram"}

// Channel summarizes one channel in percent of full scale. Crushed and Clipped
// are the shares of pixels at the very bottom and top.
type Channel struct {
	Min     float64 `json:"min"`
	Mean    float64 `json:"mean"`
	Max     float64 `json:"max"`
	Crushed float64 `json:"crushedPercent"`
	Clipped float64 `json:"clippedPercent"`
}

// Levels summarizes a picture.
type Levels struct {
	Luma  Channel `json:"luma"`
	Red   Channel `json:"red"`
	Green Channel `json:"green"`
	Blue  Channel `json:"blue"`
}

func pixels(img image.Image, f func(x int, r, g, b float64)) {
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			f(x-bounds.Min.X, float64(r)/65535, float64(g)/65535, float64(b)/65535)
		}
	}
}

// Measure returns the levels of an opaque picture.
func Measure(img image.Image) Levels {
	c := [4]Channel{}
	for i := range c {
		c[i].Min = math.Inf(1)
	}
	n := 0.0
	pixels(img, func(_ int, r, g, b float64) {
		n++
		for i, v := range [4]float64{lumaR*r + lumaG*g + lumaB*b, r, g, b} {
			c[i].Min, c[i].Max, c[i].Mean = min(c[i].Min, v), max(c[i].Max, v), c[i].Mean+v
			if v < 0.5/255 {
				c[i].Crushed++
			} else if v > 254.5/255 {
				c[i].Clipped++
			}
		}
	})
	for i := range c {
		pct := func(x float64) float64 { return math.Round(x*1e4) / 100 }
		c[i] = Channel{pct(c[i].Min), pct(c[i].Mean / n), pct(c[i].Max), pct(c[i].Crushed / n), pct(c[i].Clipped / n)}
	}
	return Levels{c[0], c[1], c[2], c[3]}
}

// plot accumulates hits per output pixel and channel.
type plot struct {
	w, h int
	n    [3][]float64
}

func newPlot(w, h int) *plot {
	p := &plot{w: w, h: h}
	for i := range p.n {
		p.n[i] = make([]float64, w*h)
	}
	return p
}

func (p *plot) add(ch, x, y int, v float64) { p.n[ch][y*p.w+x] += v }

// image maps counts to brightness; full is the count shown at full brightness.
func (p *plot) image(full float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, p.w, p.h))
	for i := range p.w * p.h {
		px := [3]uint8{16, 16, 16}
		for ch := range px {
			if v := p.n[ch][i]; v > 0 {
				px[ch] = uint8(60 + 195*min(1, math.Sqrt(v/full)))
			}
		}
		img.SetNRGBA(i%p.w, i/p.w, stdcolor.NRGBA{px[0], px[1], px[2], 255})
	}
	return img
}

func hline(img *image.NRGBA, y int) {
	for x := range img.Rect.Dx() {
		if c := img.NRGBAAt(x, y); c.R <= 16 && c.G <= 16 && c.B <= 16 {
			img.SetNRGBA(x, y, stdcolor.NRGBA{70, 70, 70, 255})
		}
	}
}

// Scope draws a measuring scope for a picture. Waveform and parade show level
// (bottom 0, top 100%, with lines at quarters) by horizontal position; the
// histogram shows how common each level is; the vectorscope shows hue as angle
// and saturation as distance from the centre.
func Scope(img image.Image, kind string) (*image.NRGBA, error) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	level := func(v float64, size int) int { return int(math.Round(clamp(v) * float64(size-1))) }
	quarters := func(out *image.NRGBA) *image.NRGBA {
		for i := range 5 {
			hline(out, i*(out.Rect.Dy()-1)/4)
		}
		return out
	}
	switch kind {
	case "waveform", "parade":
		const width, height = 1020, 512
		p := newPlot(width, height)
		part := width
		if kind == "parade" {
			part = width / 3
		}
		// Small pictures are spread out, so that the trace has no holes.
		spread := max(1, (part+w-1)/w)
		pixels(img, func(x int, r, g, b float64) {
			for k := range spread {
				px := (x*spread + k) * part / (w * spread)
				if kind == "parade" {
					for ch, v := range [3]float64{r, g, b} {
						p.add(ch, ch*part+px, height-1-level(v, height), 1)
					}
				} else {
					y := height - 1 - level(lumaR*r+lumaG*g+lumaB*b, height)
					for ch := range 3 {
						p.add(ch, px, y, 1)
					}
				}
			}
		})
		return quarters(p.image(float64(h) * max(1, float64(w*spread)/float64(part)) / 20)), nil
	case "histogram":
		const bins, height = 256, 400
		var count [3][bins]float64
		pixels(img, func(_ int, r, g, b float64) {
			for ch, v := range [3]float64{r, g, b} {
				count[ch][level(v, bins)]++
			}
		})
		// Scale to a high, but not the highest, bin: one flat area must not hide
		// the rest.
		var all []float64
		for ch := range count {
			all = append(all, count[ch][:]...)
		}
		slices.Sort(all)
		full := max(1, all[len(all)*99/100])
		p := newPlot(bins*4, height)
		for ch := range count {
			for x := range bins * 4 {
				for y := range int(math.Round(min(1, count[ch][x/4]/full) * height)) {
					p.add(ch, x, height-1-y, 1)
				}
			}
		}
		return p.image(2), nil
	case "vectorscope":
		const size = 512
		p := newPlot(size, size)
		pixels(img, func(_ int, r, g, b float64) {
			y := lumaR*r + lumaG*g + lumaB*b
			cb, cr := (b-y)/(2*(1-lumaB)), (r-y)/(2*(1-lumaR))
			for ch, v := range [3]float64{r, g, b} {
				p.add(ch, level(0.5+cb, size), size-1-level(0.5+cr, size), 0.2+v)
			}
		})
		out := p.image(float64(w*h) / 2000)
		hline(out, size/2)
		for y := range size {
			if c := out.NRGBAAt(size/2, y); c.R <= 16 && c.G <= 16 && c.B <= 16 {
				out.SetNRGBA(size/2, y, stdcolor.NRGBA{70, 70, 70, 255})
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("no scope %q; there are %s", kind, strings.Join(Scopes, ", "))
}
