package actor

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"sort"

	pigo "github.com/esimov/pigo/core"
	"golang.org/x/image/draw"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// The cascade is part of Pigo, under the MIT license beside it.
//
//go:embed facefinder/cascade.bin
var cascade []byte

// Face is a human face found in a picture.
type Face struct {
	Number int     `json:"number"` // from left to right, starting at 1
	Box    Box     `json:"box"`
	Score  float64 `json:"score"`
}

const minFaceScore = 10 // false detections score well below, upright faces above

// Faces finds upright human faces seen from the front. Drawings are often found
// too; profiles, small faces and animals are not.
func (p *Picture) Faces() ([]Face, error) {
	b := p.Image.Bounds()
	// Detection does not gain from more pixels, but takes longer.
	scale := min(1, 1600/float64(max(b.Dx(), b.Dy())))
	small := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))))
	draw.Draw(small, small.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(small, small.Bounds(), p.Image, b, draw.Over, nil)
	finder, err := pigo.NewPigo().Unpack(cascade)
	if err != nil {
		return nil, err
	}
	w, h := small.Rect.Dx(), small.Rect.Dy()
	if min(w, h) < 40 {
		return []Face{}, nil
	}
	found := finder.RunCascade(pigo.CascadeParams{MinSize: max(24, min(w, h)/25), MaxSize: max(w, h), ShiftFactor: 0.1, ScaleFactor: 1.1,
		ImageParams: pigo.ImageParams{Pixels: pigo.RgbToGrayscale(small), Rows: h, Cols: w, Dim: w}}, 0)
	out := []Face{}
	for _, d := range finder.ClusterDetections(found, 0.2) {
		if d.Q < minFaceScore {
			continue
		}
		at := func(v int) int { return int(math.Round(float64(v) / scale)) }
		r := image.Rect(at(d.Col-d.Scale/2), at(d.Row-d.Scale/2), at(d.Col+d.Scale/2), at(d.Row+d.Scale/2)).Intersect(image.Rect(0, 0, b.Dx(), b.Dy()))
		out = append(out, Face{Box: Box{r.Min.X, r.Min.Y, r.Dx(), r.Dy()}, Score: math.Round(float64(d.Q)*10) / 10})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Box.X < out[j].Box.X })
	for i := range out {
		out[i].Number = i + 1
	}
	return out, nil
}

// Select chooses the part of the picture to keep: a crop, or head and shoulders
// around a face. With neither, a picture of several people is refused, so that the
// wrong person is never registered by accident.
func (p *Picture) Select(crop *Box, face int, human bool) error {
	if crop != nil && face != 0 {
		return errs.New(errs.Usage, "give a face or a crop, not both")
	}
	if crop != nil {
		p.Source.Crop = crop
		return nil
	}
	if face == 0 && !human {
		return nil
	}
	faces, err := p.Faces()
	if err != nil {
		return err
	}
	if face == 0 {
		if len(faces) > 1 {
			return errs.New(errs.Validation, "%s shows %d faces", p.Source.Name, len(faces)).
				WithHint("choose one with face, counted from the left; avatar faces shows them. Or give a crop")
		}
		return nil
	}
	if face < 1 || face > len(faces) {
		return errs.New(errs.NotFound, "there is no face %d: %d found in %s", face, len(faces), p.Source.Name).WithHint("give a crop instead")
	}
	f, b := faces[face-1].Box, p.Image.Bounds()
	cx, side := f.X+f.Width/2, float64(f.Width)
	half := int(side * 1.1)
	// Stay clear of the neighbours.
	for i, o := range faces {
		if i != face-1 && o.Box.Y < f.Y+2*f.Height && f.Y < o.Box.Y+2*o.Box.Height {
			if mid := (o.Box.X + o.Box.Width/2 + cx) / 2; mid > cx {
				half = min(half, mid-cx)
			} else {
				half = min(half, cx-mid)
			}
		}
	}
	half = max(half, f.Width/2)
	r := image.Rect(cx-half, f.Y-int(side*0.6), cx+half, f.Y+f.Height+int(side*0.8)).Intersect(image.Rect(0, 0, b.Dx(), b.Dy()))
	p.Source.Crop = &Box{r.Min.X, r.Min.Y, r.Dx(), r.Dy()}
	return nil
}

// Preview draws the picture at most size pixels large, with numbered boxes.
func (p *Picture) Preview(size int, faces []Face) image.Image {
	b := p.Image.Bounds()
	s := min(1, float64(size)/float64(max(b.Dx(), b.Dy())))
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*s)), max(1, int(float64(b.Dy())*s))))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.Gray{0x80}), image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(out, out.Bounds(), p.Image, b, draw.Over, nil)
	mark := image.NewUniform(color.RGBA{0xff, 0xd0, 0, 0xff})
	fill := func(x, y, w, h int) { draw.Draw(out, image.Rect(x, y, x+w, y+h), mark, image.Point{}, draw.Src) }
	for _, f := range faces {
		at := func(v int) int { return int(float64(v) * s) }
		x, y, w, h := at(f.Box.X), at(f.Box.Y), at(f.Box.Width), at(f.Box.Height)
		fill(x, y, w, 3)
		fill(x, y+h-3, w, 3)
		fill(x, y, 3, h)
		fill(x+w-3, y, 3, h)
		for i := range f.Number { // as many dots as the face's number, readable without a font
			fill(x+8+(i%8)*12, y+8+(i/8)*12, 8, 8)
		}
	}
	return out
}

// Sheet puts pictures side by side, four in a row, as JPEG.
func Sheet(pics []*Picture) ([]byte, error) {
	const cell, gap = 300, 8
	cols := min(4, len(pics))
	rows := (len(pics) + 3) / 4
	out := image.NewRGBA(image.Rect(0, 0, cols*(cell+gap)+gap, rows*(cell+gap)+gap))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.Gray{0x30}), image.Point{}, draw.Src)
	for i, p := range pics {
		im := p.Preview(cell, nil)
		b := im.Bounds()
		at := image.Pt(gap+i%4*(cell+gap)+(cell-b.Dx())/2, gap+i/4*(cell+gap)+(cell-b.Dy())/2)
		draw.Draw(out, b.Add(at), im, image.Point{}, draw.Src)
	}
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 88})
	return buf.Bytes(), err
}
