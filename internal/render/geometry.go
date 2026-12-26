package render

import (
	"bytes"
	"context"
	"image"
	"math"

	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/text"
)

// TitleShape answers where a title is drawn, using the renderer's own layout.
type TitleShape struct {
	plan *Plan
	node ClipNode
	size image.Point     // of the drawn image
	ink  image.Rectangle // the part of it that is not transparent
}

// ink returns the bounds of visible pixels.
func ink(img *image.NRGBA) image.Rectangle {
	var r image.Rectangle
	for y := range img.Rect.Dy() {
		row := img.Pix[y*img.Stride:]
		for x := range img.Rect.Dx() {
			if row[x*4+3] > 16 {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

// Title lays out a text clip of the plan.
func (p *Plan) Title(fonts *text.Fonts, n ClipNode) (*TitleShape, error) {
	st := project.TextStyle{}
	if n.Text.Style != nil {
		st = *n.Text.Style
	}
	img, err := fonts.Draw(n.Text.Content, st, p.Settings.Width, p.Settings.Height)
	if err != nil {
		return nil, err
	}
	return &TitleShape{p, n, img.Rect.Size(), ink(img)}, nil
}

// At returns the bounds of the visible text on the canvas at a frame counted from
// the clip's start, with its opacity and scale. The bounds may leave the canvas.
func (s *TitleShape) At(local float64) (box image.Rectangle, opacity, scale float64) {
	transform := &project.Effect{Type: "transform"}
	opacity = 1
	for _, e := range s.node.Effects {
		switch e.Type {
		case "transform":
			transform = e
		case "fade":
			v := s.plan.effectValues(e)
			if in := v.Num("inFrames"); local < in {
				opacity *= local / in
			}
			if left, out := float64(s.node.Duration)-local, v.Num("outFrames"); left < out {
				opacity *= left / out
			}
		}
	}
	t := s.plan.effectValues(transform).At(local)
	opacity, scale = opacity*t.Num("opacity"), t.Num("scale")
	w, h := float64(s.size.X)*scale, float64(s.size.Y)*scale
	cx, cy := float64(s.plan.Settings.Width)/2+t.Num("x"), float64(s.plan.Settings.Height)/2+t.Num("y")
	sin, cos := math.Sincos(t.Num("rotation") * math.Pi / 180)
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, c := range [][2]int{{s.ink.Min.X, s.ink.Min.Y}, {s.ink.Max.X, s.ink.Min.Y}, {s.ink.Min.X, s.ink.Max.Y}, {s.ink.Max.X, s.ink.Max.Y}} {
		dx, dy := float64(c[0])*scale-w/2, float64(c[1])*scale-h/2
		x, y := cx+dx*cos-dy*sin, cy+dx*sin+dy*cos
		x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
	}
	return image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1)), int(math.Ceil(y1))), opacity, scale
}

// place returns where a caption image goes on the canvas.
func (t PlanCaptions) place(size image.Point, set project.Settings) image.Point {
	y := set.Height - size.Y - set.Height/20
	switch t.Position {
	case "middle":
		y = (set.Height - size.Y) / 2
	case "top":
		y = set.Height / 20
	}
	return image.Pt((set.Width-size.X)/2, y)
}

// CaptionBox returns the bounds of a burned-in caption and its number of lines.
func (p *Plan) CaptionBox(fonts *text.Fonts, t PlanCaptions, content string) (image.Rectangle, int, error) {
	img, err := fonts.Draw(content, t.Style, p.Settings.Width, p.Settings.Height)
	if err != nil {
		return image.Rectangle{}, 0, err
	}
	n, err := fonts.Lines(content, t.Style, p.Settings.Width, p.Settings.Height)
	return ink(img).Add(t.place(img.Rect.Size(), p.Settings)), n, err
}

// MeasureMix measures the loudness of the mix before normalization. The peak may
// exceed 0 dBFS; an export without normalization clips there. It is nil if there
// is no sound.
func MeasureMix(ctx context.Context, t *ffmpeg.Tools, p *Plan) (*media.LoudnessResult, error) {
	if len(p.Audio) == 0 {
		return nil, nil
	}
	p, clean, err := p.premix(ctx, t)
	if err != nil {
		return nil, err
	}
	defer clean()
	inv := measureArgs(p)
	dir, args, done, err := workdir(t, &inv)
	if err != nil {
		return nil, err
	}
	defer done()
	var log bytes.Buffer
	if err := ffmpeg.ExecIn(ctx, dir, t.FFmpeg, args, nil, &log); err != nil {
		return nil, err
	}
	return media.ParseLoudness(log.String()), nil
}
