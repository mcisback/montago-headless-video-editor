package render

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"math/big"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/captions"
	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/text"
)

// preRoll is how far before the first needed frame an input is opened, so that
// the frame on screen at that moment is decoded even at low or variable rates.
const preRoll = 1_000_000 // microseconds

// tolerance shifts source timestamps earlier to absorb container rounding
// (Matroska stores milliseconds). See ARCHITECTURE.md, D4.
const tolerance = 1000 // microseconds

type compiler struct {
	plan    *Plan
	assets  map[string]PlanAsset
	inputs  []string
	nInputs int
	chains  []string
	filters map[string]bool
	labels  int
	// files are generated inputs, written to the process's working directory
	// and referred to by bare names, which need no escaping.
	files map[string][]byte
	fonts text.Fonts
	err   error // first failure to generate a file
}

func newCompiler(p *Plan) *compiler {
	c := &compiler{plan: p, assets: map[string]PlanAsset{}, filters: map[string]bool{}, files: map[string][]byte{}}
	for _, a := range p.Assets {
		c.assets[a.ID] = a
	}
	return c
}

func fnum(f float64) string         { return strconv.FormatFloat(f, 'f', -1, 64) }
func dbToLinear(db float64) float64 { return math.Pow(10, db/20) }

// seconds formats microseconds the way FFmpeg options expect.
func seconds(us int64) string { return fmt.Sprintf("%d.%06d", us/1e6, us%1e6) }

func micros(x *big.Rat) *big.Rat { return rational.Mul(x, rational.Int(1e6)) }

func (c *compiler) label(kind string) string {
	c.labels++
	return fmt.Sprintf("[%s%d]", kind, c.labels)
}

// chain appends "in filter,filter out". Filters contain only numbers and
// catalogue constants, never text from the project, so no escaping is needed.
func (c *compiler) chain(in string, filters []string, out string) {
	for _, f := range filters {
		name, _, _ := strings.Cut(f, "=")
		name, _, _ = strings.Cut(name, "@")
		c.filters[name] = true
	}
	c.chains = append(c.chains, in+strings.Join(filters, ",")+out)
}

// open adds an input positioned for a clip node, returning its index and the
// exact offset in microseconds of the node's first frame from the input's zero.
func (c *compiler) open(a PlanAsset, n ClipNode) (int, *big.Rat) {
	fps, speed := c.plan.Settings.FrameRate, n.Speed.Rat()
	srcFrame := rational.Add(rational.Int(n.SourceIn), rational.Mul(rational.Int(n.First), speed))
	t0 := micros(rational.Quo(srcFrame, fps.Rat()))
	if t0.Sign() < 0 { // rounding of handles at odd speeds
		t0 = new(big.Rat)
	}
	length := micros(rational.Quo(rational.Mul(rational.Int(n.Frames), speed), fps.Rat()))
	var opts []string
	seek := max(0, rational.Floor(t0)-preRoll)
	if seek > 0 {
		opts = append(opts, "-ss", seconds(seek))
	}
	off := rational.Sub(t0, rational.Int(seek))
	opts = append(opts, "-t", seconds(rational.Ceil(rational.Add(off, length))+preRoll))
	c.inputs = append(c.inputs, ffmpeg.Input(a.Path, opts...)...)
	c.nInputs++
	return c.nInputs - 1, off
}

func (c *compiler) openImage(a PlanAsset, n ClipNode) int {
	fps := c.plan.Settings.FrameRate
	length := rational.Ceil(micros(rational.Seconds(n.Frames+1, fps)))
	c.inputs = append(c.inputs, ffmpeg.Input(a.Path, "-f", "image2", "-pattern_type", "none", "-loop", "1", "-framerate", fps.String(), "-t", seconds(length))...)
	c.nInputs++
	return c.nInputs - 1
}

// file adds a generated file and returns its name.
func (c *compiler) file(ext string, data []byte, err error) string {
	if err != nil && c.err == nil {
		c.err = err
	}
	name := fmt.Sprintf("gen%d.%s", len(c.files), ext)
	c.files[name] = data
	return name
}

// title draws a text clip and presents it as a still image.
func (c *compiler) title(t *project.Text) PlanAsset {
	style := project.TextStyle{}
	if t.Style != nil {
		style = *t.Style
	}
	img, err := c.fonts.Draw(t.Content, style, c.plan.Settings.Width, c.plan.Settings.Height)
	w, h := 1, 1
	var data []byte
	if err == nil {
		w, h = img.Rect.Dx(), img.Rect.Dy()
		data, err = text.PNG(img)
	}
	return PlanAsset{Type: project.Image, Path: c.file("png", data, err),
		Media: &project.MediaInfo{Video: &project.VideoStream{Width: w, Height: h, PixelFormat: "rgba"}}}
}

// animate returns a sendcmd filter that sets options of the filter instance
// target on every frame where they change. args lists "option value" pairs for a
// clip-local frame. It must directly precede the target.
func (c *compiler) animate(n ClipNode, target string, args func(local float64) []string) string {
	var b strings.Builder
	fps := c.plan.Settings.FrameRate
	last := ""
	for i := range n.Frames {
		var cmds []string
		for _, a := range args(float64(n.First + i)) {
			cmds = append(cmds, target+" "+a)
		}
		line := strings.Join(cmds, ", ")
		if line == last {
			continue
		}
		last = line
		// Half a frame early, so that rounding cannot delay it past its frame.
		at := max(0, rational.Floor(micros(rational.Quo(big.NewRat(2*i-1, 2), fps.Rat()))))
		fmt.Fprintf(&b, "%s %s;\n", seconds(at), line)
	}
	return "sendcmd=f=" + c.file("txt", []byte(b.String()), nil)
}

func (c *compiler) instance(filter string) string {
	c.labels++
	return fmt.Sprintf("%s@i%d", filter, c.labels)
}

// clip renders a node to a full-canvas RGBA stream of exactly n.Frames frames.
func (c *compiler) clip(n ClipNode) string {
	a, set := c.assets[n.Asset], c.plan.Settings
	if n.Text != nil {
		a = c.title(n.Text)
	}
	fps := set.FrameRate
	var f []string
	var in int
	if a.Type == project.Image {
		in = c.openImage(a, n)
		f = append(f, fmt.Sprintf("fps=fps=%s:start_time=0", fps))
	} else {
		var off *big.Rat
		in, off = c.open(a, n)
		// PTS, in microseconds, relative to the node's first frame, retimed.
		shift := rational.Round(off) + tolerance
		f = append(f, "settb=1/1000000",
			fmt.Sprintf("setpts=(PTS-%d)*%d/%d", shift, n.Speed.Den, n.Speed.Num),
			fmt.Sprintf("fps=fps=%s:start_time=0:round=up", fps))
	}
	f = append(f, "tpad=stop=-1:stop_mode=clone", fmt.Sprintf("trim=end_frame=%d", n.Frames))

	v := a.Media.Video
	matrix := ""
	if v.ColorSpace == "" && !strings.HasPrefix(v.PixelFormat, "gbr") && !strings.HasPrefix(v.PixelFormat, "rgb") && !strings.HasPrefix(v.PixelFormat, "pal") {
		// Untagged YUV: HD is BT.709 by convention, SD is BT.601.
		matrix = "in_color_matrix=bt709"
		if v.Height < 720 && v.Width < 1280 || a.Type == project.Image {
			matrix = "in_color_matrix=bt601"
		}
	}
	w, h := float64(v.Width), float64(v.Height)
	var transform, fade *project.Effect
	converted := false
	for _, e := range n.Effects {
		switch e.Type {
		case "transform":
			transform = e
			continue
		case "fade":
			fade = e
			continue
		}
		if !converted {
			if matrix != "" {
				f = append(f, "scale="+matrix)
			}
			f = append(f, "format=gbrap")
			converted, matrix = true, ""
		}
		val := c.plan.effectValues(e)
		if len(e.Keyframes) > 0 {
			f = append(f, c.animatedEffect(n, e.Type, val)...)
		} else {
			f = append(f, videoEffect(e.Type, val.Num, val.Str, val.Bool)...)
		}
		if e.Type == "crop" {
			w *= 1 - val.Num("left") - val.Num("right")
			h *= 1 - val.Num("top") - val.Num("bottom")
		}
	}
	if transform == nil {
		transform = &project.Effect{Type: "transform"}
	}
	t := c.plan.effectValues(transform)
	src := fmt.Sprintf("[%d:%d]", in, v.Index)
	fit := t.Str("fit")
	if n.Text != nil {
		fit = "none"
	}
	if t.Animated("scale", "x", "y", "rotation") {
		src, f = c.movingPicture(n, t, fit, w, h, matrix, src, f)
	} else {
		var visible bool
		if f, visible = still(f, t, fit, w, h, set.Width, set.Height, matrix); !visible {
			f = append(f, "colorchannelmixer=aa=0")
		}
	}
	if t.Animated("opacity") {
		id := c.instance("colorchannelmixer")
		arg := func(l float64) []string { return []string{"aa " + fnum(t.At(l).Num("opacity"))} }
		f = append(f, c.animate(n, id, arg), id+"=aa="+fnum(t.At(float64(n.First)).Num("opacity")))
	} else if o := t.Num("opacity"); o < 1 {
		f = append(f, "colorchannelmixer=aa="+fnum(o))
	}
	if fade != nil {
		fv := c.plan.effectValues(fade)
		if k := int64(fv.Num("inFrames")); k > 0 && n.First <= 0 {
			f = append(f, fmt.Sprintf("fade=t=in:s=%d:n=%d:alpha=1", -n.First, k))
		}
		if k := min(int64(fv.Num("outFrames")), n.Duration); k > 0 {
			f = append(f, fmt.Sprintf("fade=t=out:s=%d:n=%d:alpha=1", n.Duration-k-n.First, k))
		}
	}
	out := c.label("c")
	c.chain(src, f, out)
	return out
}

// fitted returns the picture size on the canvas for a fit mode and scale.
func fitted(fit string, w, h float64, W, H int, scale float64) (int, int) {
	sx, sy := float64(W)/w, float64(H)/h
	switch fit {
	case "contain":
		sx = min(sx, sy)
		sy = sx
	case "cover":
		sx = max(sx, sy)
		sy = sx
	case "none":
		sx, sy = 1, 1
	}
	return max(1, int(math.Round(w*sx*scale))), max(1, int(math.Round(h*sy*scale)))
}

func scaleOptions(w, h int, matrix string) string {
	s := fmt.Sprintf("=%d:%d:flags=bicubic", w, h)
	if matrix != "" {
		s += ":" + matrix
	}
	return s
}

// still places a picture whose geometry does not change. It reports false if the
// picture is entirely off canvas.
func still(f []string, t effects.Values, fit string, w, h float64, W, H int, matrix string) ([]string, bool) {
	pw, ph := fitted(fit, w, h, W, H, t.Num("scale"))
	f = append(f, "scale"+scaleOptions(pw, ph, matrix), "format=gbrap", "setsar=1")
	switch deg := math.Mod(t.Num("rotation")+360, 360); deg {
	case 0:
	case 90:
		f, pw, ph = append(f, "transpose=clock"), ph, pw
	case 180:
		f = append(f, "hflip", "vflip")
	case 270:
		f, pw, ph = append(f, "transpose=cclock"), ph, pw
	default:
		rad := deg * math.Pi / 180
		s, k := math.Abs(math.Sin(rad)), math.Abs(math.Cos(rad))
		rw, rh := int(math.Ceil(float64(pw)*k+float64(ph)*s)), int(math.Ceil(float64(pw)*s+float64(ph)*k))
		f = append(f, fmt.Sprintf("rotate=a=%s:ow=%d:oh=%d:c=black@0", fnum(rad), rw, rh))
		pw, ph = rw, rh
	}
	// Keep the visible part, then pad to the canvas with transparency.
	visible := true
	x, y := position(W, pw, t.Num("x")), position(H, ph, t.Num("y"))
	x0, y0, x1, y1 := max(0, -x), max(0, -y), min(pw, W-x), min(ph, H-y)
	if x0 >= x1 || y0 >= y1 {
		x, y, x0, y0, x1, y1, visible = 0, 0, 0, 0, 1, 1, false
	}
	if x0 > 0 || y0 > 0 || x1 < pw || y1 < ph {
		f = append(f, fmt.Sprintf("crop=%d:%d:%d:%d", x1-x0, y1-y0, x0, y0))
	}
	if x1-x0 < W || y1-y0 < H {
		f = append(f, fmt.Sprintf("pad=%d:%d:%d:%d:black@0", W, H, x+x0, y+y0))
	}
	return f, visible
}

func position(canvas, size int, offset float64) int {
	return int(math.Round(float64(canvas-size)/2 + offset))
}

// movingPicture places a picture with animated geometry by compositing it onto
// transparent canvases. Sizes and positions are whole pixels.
func (c *compiler) movingPicture(n ClipNode, t effects.Values, fit string, w, h float64, matrix, src string, f []string) (string, []string) {
	W, H, fps := c.plan.Settings.Width, c.plan.Settings.Height, c.plan.Settings.FrameRate
	first := float64(n.First)
	size := func(l float64) (int, int) { return fitted(fit, w, h, W, H, t.At(l).Num("scale")) }
	canvas := func(cw, ch int) string {
		out := c.label("k")
		c.chain("", []string{fmt.Sprintf("color=c=black@0:s=%dx%d:r=%s", cw, ch, fps), "format=gbrap", fmt.Sprintf("trim=end_frame=%d", n.Frames)}, out)
		return out
	}
	scale := c.instance("scale")
	pw, ph := size(first)
	if t.Animated("scale") {
		f = append(f, c.animate(n, scale, func(l float64) []string {
			a, b := size(l)
			return []string{fmt.Sprintf("w %d", a), fmt.Sprintf("h %d", b)}
		}))
	}
	f = append(f, scale+scaleOptions(pw, ph, matrix), "format=gbrap", "setsar=1")

	if t.Animated("rotation") || t.Num("rotation") != 0 {
		// Rotate on a square that holds the picture at any angle, but no more
		// than can reach the visible area.
		var diag, reach float64
		for i := range n.Frames {
			v := t.At(first + float64(i))
			a, b := size(first + float64(i))
			diag = max(diag, math.Hypot(float64(a), float64(b)))
			reach = max(reach, math.Hypot(float64(W), float64(H))+2*math.Hypot(v.Num("x"), v.Num("y")))
		}
		side := int(math.Ceil(min(diag, reach)))/2*2 + 2
		picture, square := c.label("p"), c.label("q")
		c.chain(src, f, picture)
		c.chain(canvas(side, side)+picture, []string{"overlay=x=(W-w)/2:y=(H-h)/2:eval=frame:format=gbrp"}, square)
		src, f = square, []string{"format=gbrap"}
		rotate := c.instance("rotate")
		angle := func(l float64) string { return fnum(t.At(l).Num("rotation") * math.Pi / 180) }
		if t.Animated("rotation") {
			f = append(f, c.animate(n, rotate, func(l float64) []string { return []string{"a " + angle(l)} }))
		}
		f = append(f, fmt.Sprintf("%s=a=%s:ow=%d:oh=%d:c=black@0", rotate, angle(first), side, side))
		size = func(float64) (int, int) { return side, side }
	}
	overlay := c.instance("overlay")
	at := func(l float64) (int, int) {
		a, b := size(l)
		v := t.At(l)
		return position(W, a, v.Num("x")), position(H, b, v.Num("y"))
	}
	f = append(f, c.animate(n, overlay, func(l float64) []string {
		x, y := at(l)
		return []string{fmt.Sprintf("x %d", x), fmt.Sprintf("y %d", y)}
	}))
	picture, placed := c.label("p"), c.label("r")
	c.chain(src, f, picture)
	x, y := at(first)
	c.chain(canvas(W, H)+picture, []string{fmt.Sprintf("%s=x=%d:y=%d:eval=frame:format=gbrp", overlay, x, y)}, placed)
	return placed, []string{"format=gbrap"}
}

func lutExpression(v effects.Values) string {
	return fmt.Sprintf("255*pow(clip((val/255*%s-0.5)*%s+0.5+%s,0,1),%s)+0.5",
		fnum(math.Pow(2, v.Num("exposure"))), fnum(v.Num("contrast")), fnum(v.Num("brightness")), fnum(1/v.Num("gamma")))
}

// saturation is a color matrix with Rec. 709 luma weights, in the option order
// of colorchannelmixer.
func saturation(s float64) []string {
	var out []string
	for i, row := range []string{"r", "g", "b"} {
		for j, col := range []string{"r", "g", "b"} {
			k := []float64{0.2126, 0.7152, 0.0722}[j] * (1 - s)
			if i == j {
				k += s
			}
			out = append(out, row+col, fnum(k))
		}
	}
	return out
}

func pairs(kv []string, inner, outer string) string {
	var p []string
	for i := 0; i < len(kv); i += 2 {
		p = append(p, kv[i]+inner+kv[i+1])
	}
	return strings.Join(p, outer)
}

// animatedEffect lowers source picture effects that have keyframes.
func (c *compiler) animatedEffect(n ClipNode, typ string, v effects.Values) []string {
	v0 := v.At(float64(n.First))
	switch typ {
	case "color-correction":
		var f []string
		if v.Animated("exposure", "contrast", "brightness", "gamma") {
			id := c.instance("lutrgb")
			e := strings.ReplaceAll(lutExpression(v0), ",", "\\,")
			f = append(f, c.animate(n, id, func(l float64) []string {
				e := lutExpression(v.At(l))
				return []string{"r '" + e + "'", "g '" + e + "'", "b '" + e + "'"}
			}), fmt.Sprintf("%s=r=%s:g=%s:b=%s", id, e, e, e))
		} else {
			f = append(f, videoEffect(typ, func(p string) float64 {
				if p == "saturation" {
					return 1
				}
				return v0.Num(p)
			}, nil, nil)...)
		}
		id := c.instance("colorchannelmixer")
		return append(f, c.animate(n, id, func(l float64) []string {
			var out []string
			kv := saturation(v.At(l).Num("saturation"))
			for i := 0; i < len(kv); i += 2 {
				out = append(out, kv[i]+" "+kv[i+1])
			}
			return out
		}), id+"="+pairs(saturation(v0.Num("saturation")), "=", ":"))
	case "blur":
		id := c.instance("gblur")
		return []string{c.animate(n, id, func(l float64) []string { return []string{"sigma " + fnum(v.At(l).Num("radius"))} }),
			id + "=sigma=" + fnum(v0.Num("radius"))}
	}
	panic("render: no animated lowering for effect " + typ)
}

// animatedGain evaluates a level curve every 32 samples.
func (c *compiler) animatedGain(it AudioItem, keys []*effects.Keyframe) []string {
	const block = 32
	rate := float64(c.plan.Settings.SampleRate)
	fps := c.plan.Settings.FrameRate.Float()
	pieces := effects.Flatten(keys)
	at := func(frame float64) float64 { return (frame - float64(it.First)) / fps } // stream seconds
	var tree func(lo, hi int) string
	tree = func(lo, hi int) string { // balanced: FFmpeg limits expression depth
		if hi-lo == 1 {
			p := pieces[lo]
			if p.Slope == 0 {
				return fmt.Sprintf("(%.6f)", p.Value)
			}
			return fmt.Sprintf("(%.6f+%.9f*(t+%.9f))", p.Value, p.Slope*fps, block/2/rate-at(p.Frame))
		}
		mid := (lo + hi) / 2
		return fmt.Sprintf("if(lt(t+%.9f,%.9f),%s,%s)", block/2/rate, at(pieces[mid].Frame), tree(lo, mid), tree(mid, hi))
	}
	e := strings.ReplaceAll("pow(10,"+tree(0, len(pieces))+"/20)", ",", "\\,")
	return []string{fmt.Sprintf("asetnsamples=n=%d:p=0", block), "volume=volume=" + e + ":eval=frame", "asetnsamples=n=1024:p=0"}
}

// captions overlays burned-in caption tracks and returns the new label.
func (c *compiler) captions(base string) string {
	set, fps := c.plan.Settings, c.plan.Settings.FrameRate
	for _, t := range c.plan.Captions {
		if t.Mode != project.CaptionsBurn {
			continue
		}
		var list strings.Builder
		list.WriteString("ffconcat version 1.0\n")
		seen := map[string]string{}
		for _, seg := range t.segments(c.plan.Frames) {
			name, ok := seen[seg.text]
			if !ok {
				img, err := c.captionImage(t, seg.text)
				var data []byte
				if err == nil {
					data, err = text.PNG(img)
				}
				name = c.file("png", data, err)
				seen[seg.text] = name
			}
			// The image reader's clock is set to one tick per project frame.
			fmt.Fprintf(&list, "file %s\noption framerate %s\nduration %s\n", name, fps, seconds(rational.Round(micros(rational.Seconds(seg.frames, fps)))))
		}
		// safe=0 permits the framerate option. The list names only files that
		// this compiler generated.
		c.inputs = append(c.inputs, ffmpeg.Input(c.file("ffconcat", []byte(list.String()), nil), "-f", "concat", "-safe", "0")...)
		c.nInputs++
		pic, out := c.label("t"), c.label("o")
		c.chain(fmt.Sprintf("[%d:0]", c.nInputs-1), []string{fmt.Sprintf("fps=fps=%s:start_time=0", fps), "tpad=stop=-1:stop_mode=clone",
			fmt.Sprintf("trim=end_frame=%d", c.plan.Frames), fmt.Sprintf("scale=%d:%d", set.Width, set.Height), "format=gbrap", "setsar=1"}, pic)
		c.chain(base+pic, []string{"overlay=format=gbrp:eof_action=pass"}, out)
		base = out
	}
	return base
}

// captionImage draws caption text on a transparent canvas.
func (c *compiler) captionImage(t PlanCaptions, content string) (*image.NRGBA, error) {
	set := c.plan.Settings
	canvas := image.NewNRGBA(image.Rect(0, 0, set.Width, set.Height))
	if content == "" {
		return canvas, nil
	}
	img, err := c.fonts.Draw(content, t.Style, set.Width, set.Height)
	if err != nil {
		return nil, err
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	x, y := (set.Width-w)/2, set.Height-h-set.Height/20
	switch t.Position {
	case "middle":
		y = (set.Height - h) / 2
	case "top":
		y = set.Height / 20
	}
	draw.Draw(canvas, img.Rect.Add(image.Pt(x, y)), img, image.Point{}, draw.Src)
	return canvas, nil
}

// subtitles adds selectable subtitle streams, returning output options.
func (c *compiler) subtitles(ext string) []string {
	codec := map[string]string{"mp4": "mov_text", "mov": "mov_text", "mkv": "srt", "webm": "webvtt"}[ext]
	var out []string
	i := 0
	for _, t := range c.plan.Captions {
		if t.Mode != project.CaptionsEmbed || codec == "" {
			continue
		}
		// MP4 cannot store overlapping subtitles, so overlaps are stacked, as they
		// are when burned in.
		var cues []captions.Cue
		ms := func(f int64) int64 {
			return rational.Round(rational.Mul(rational.Seconds(f, c.plan.Settings.FrameRate), rational.Int(1000)))
		}
		var at int64
		for _, seg := range t.segments(c.plan.Frames) {
			if seg.text != "" {
				cues = append(cues, captions.Cue{Start: ms(at), End: ms(at + seg.frames), Text: seg.text})
			}
			at += seg.frames
		}
		if len(cues) == 0 {
			continue
		}
		c.inputs = append(c.inputs, ffmpeg.Input(c.file("srt", captions.Format(cues, "srt"), nil), "-f", "srt")...)
		out = append(out, "-map", fmt.Sprintf("%d:0", c.nInputs), "-c:s", codec)
		if t.Language != "" {
			out = append(out, fmt.Sprintf("-metadata:s:s:%d", i), "language="+t.Language)
		}
		c.nInputs++
		i++
	}
	return out
}

// videoEffect lowers catalogue effects that work on the source picture. Inputs
// and outputs are planar RGBA.
func videoEffect(typ string, num func(string) float64, str func(string) string, flag func(string) bool) []string {
	switch typ {
	case "crop":
		return []string{fmt.Sprintf("crop=w=max(1\\,round(iw*%s)):h=max(1\\,round(ih*%s)):x=iw*%s:y=ih*%s:exact=1",
			fnum(1-num("left")-num("right")), fnum(1-num("top")-num("bottom")), fnum(num("left")), fnum(num("top")))}
	case "flip":
		var f []string
		if flag("horizontal") {
			f = append(f, "hflip")
		}
		if flag("vertical") {
			f = append(f, "vflip")
		}
		return f
	case "color-correction":
		var f []string
		if num("exposure") != 0 || num("contrast") != 1 || num("brightness") != 0 || num("gamma") != 1 {
			spec, _ := effects.Lookup(typ)
			e := lutExpression(spec.Values(map[string]any{"exposure": num("exposure"), "contrast": num("contrast"), "brightness": num("brightness"), "gamma": num("gamma")}))
			e = strings.ReplaceAll(e, ",", "\\,")
			f = append(f, fmt.Sprintf("lutrgb=r=%s:g=%s:b=%s", e, e, e))
		}
		if s := num("saturation"); s != 1 {
			f = append(f, "colorchannelmixer="+pairs(saturation(s), "=", ":"))
		}
		return f
	case "blur":
		return []string{"gblur=sigma=" + fnum(num("radius"))}
	case "sharpen":
		k := int(math.Round(num("amount") * 100))
		m := fmt.Sprintf("0 -%d 0 -%d %d -%d 0 -%d 0", k, k, 100+4*k, k, k)
		id := "0 0 0 0 1 0 0 0 0"
		return []string{fmt.Sprintf("convolution=0m='%s':1m='%s':2m='%s':3m='%s':0rdiv=0.01:1rdiv=0.01:2rdiv=0.01:3rdiv=1", m, m, m, id)}
	case "chroma-key":
		return []string{"format=yuva444p", fmt.Sprintf("chromakey=0x%s:%s:%s", str("color")[1:], fnum(num("similarity")), fnum(num("blend"))), "format=gbrap"}
	}
	panic("render: no lowering for effect " + typ)
}

var xfade = map[string]string{
	"dissolve": "fade", "fade-black": "fadeblack", "fade-white": "fadewhite", "zoom-in": "zoomin", "circle-open": "circleopen",
	"wipe-left": "wipeleft", "wipe-right": "wiperight", "wipe-up": "wipeup", "wipe-down": "wipedown",
	"slide-left": "slideleft", "slide-right": "slideright", "slide-up": "slideup", "slide-down": "slidedown",
}

// cut drops leading and trailing frames of a lone clip that fall outside the
// rendered range before decoding them, unless a fade depends on them.
func (c *compiler) cut(l Layer) Layer {
	if len(l.Clips) != 1 {
		return l
	}
	n := l.Clips[0]
	head := max(0, c.plan.From-l.Start)
	for _, e := range n.Effects {
		if e.Type == "fade" {
			v := c.plan.effectValues(e)
			head = min(head, n.Duration-min(n.Duration, int64(v.Num("outFrames"))))
			if head < int64(v.Num("inFrames")) {
				head = 0
			}
		}
	}
	end := min(l.Frames, c.plan.From+c.plan.Frames-l.Start)
	n.First += head
	n.Frames = end - head
	return Layer{Track: l.Track, Start: l.Start + head, Frames: n.Frames, Clips: []ClipNode{n}}
}

// video builds the composite and returns its label.
func (c *compiler) video() string {
	set, fps := c.plan.Settings, c.plan.Settings.FrameRate
	base := c.label("base")
	c.chain("", []string{fmt.Sprintf("color=c=black:s=%dx%d:r=%s", set.Width, set.Height, fps), "format=gbrp", fmt.Sprintf("trim=end_frame=%d", c.plan.Frames)}, base)
	for _, l := range c.plan.Layers {
		l = c.cut(l)
		cur := c.clip(l.Clips[0])
		for i, x := range l.Transitions {
			next, out := c.clip(l.Clips[i+1]), c.label("x")
			us := func(n int64) string { return seconds(rational.Round(micros(rational.Seconds(n, fps)))) }
			c.chain(cur+next, []string{fmt.Sprintf("xfade=transition=%s:duration=%s:offset=%s", xfade[x.Type], us(x.Frames), us(x.Offset))}, out)
			cur = out
		}
		first := max(0, c.plan.From-l.Start)
		last := min(l.Frames, c.plan.From+c.plan.Frames-l.Start)
		at := l.Start + first - c.plan.From
		placed, out := c.label("l"), c.label("o")
		c.chain(cur, []string{fmt.Sprintf("trim=start_frame=%d:end_frame=%d", first, last),
			// Count in frames: dividing by TB can truncate to the frame before.
			fmt.Sprintf("settb=%d/%d", fps.Den, fps.Num), fmt.Sprintf("setpts=PTS-STARTPTS+%d", at)}, placed)
		c.chain(base+placed, []string{"overlay=format=gbrp:eof_action=pass"}, out)
		base = out
	}
	return c.captions(base)
}

// tempo splits a speed into factors that keep atempo's quality range.
func tempo(speed float64) []string {
	var f []string
	for ; speed > 2; speed /= 2 {
		f = append(f, "atempo=2")
	}
	for ; speed < 0.5; speed *= 2 {
		f = append(f, "atempo=0.5")
	}
	if speed != 1 {
		f = append(f, "atempo="+fnum(speed))
	}
	return f
}

func audioEffect(typ string, num func(string) float64) []string {
	switch typ {
	case "gain":
		return []string{"volume=" + fnum(num("db")) + "dB"}
	case "pan":
		p := num("position")
		return []string{fmt.Sprintf("pan=stereo|c0=%s*c0|c1=%s*c1", fnum(min(1, 1-p)), fnum(min(1, 1+p)))}
	case "highpass", "lowpass":
		return []string{typ + "=f=" + fnum(num("frequency"))}
	case "equalizer":
		return []string{fmt.Sprintf("equalizer=f=%s:t=q:w=%s:g=%s", fnum(num("frequency")), fnum(num("q")), fnum(num("gainDb")))}
	case "compressor":
		return []string{fmt.Sprintf("acompressor=threshold=%s:ratio=%s:attack=%s:release=%s:makeup=%s", fnum(dbToLinear(num("thresholdDb"))),
			fnum(num("ratio")), fnum(num("attackMs")), fnum(num("releaseMs")), fnum(dbToLinear(num("makeupDb"))))}
	case "denoise":
		return []string{"afftdn=nr=" + fnum(num("reductionDb"))}
	}
	panic("render: no lowering for effect " + typ)
}

func (c *compiler) samples(frame int64) int64 {
	return rational.Samples(frame, c.plan.Settings.FrameRate, c.plan.Settings.SampleRate)
}

func (c *compiler) audioItem(it AudioItem) string {
	a, rate := c.assets[it.Asset], c.plan.Settings.SampleRate
	in, off := c.open(a, it.ClipNode)
	start, total := c.samples(it.Start), c.samples(it.Start+it.Frames)-c.samples(it.Start)
	perMicro := big.NewRat(int64(rate), 1e6)
	src0 := rational.Round(rational.Mul(off, perMicro))
	src1 := src0 + rational.Ceil(rational.Mul(rational.Int(total), it.Speed.Rat()))

	f := []string{fmt.Sprintf("aresample=%d:async=1:first_pts=0", rate)}
	if a.Media.Audio.Channels == 1 {
		// The default upmix attenuates mono by 3 dB.
		f = append(f, "pan=stereo|c0=c0|c1=c0")
	}
	f = append(f, "aformat=sample_fmts=fltp:channel_layouts=stereo",
		fmt.Sprintf("atrim=start_sample=%d:end_sample=%d", src0, src1), "asetpts=N/SR/TB")
	f = append(f, tempo(it.Speed.Float())...)
	f = append(f, fmt.Sprintf("apad=whole_len=%d", total), fmt.Sprintf("atrim=end_sample=%d", total))

	// local converts a clip-local frame to a sample index in this stream.
	local := func(frame int64) int64 { return c.samples(it.Start+frame-it.First) - start }
	fade := func(dir string, from, to int64, curve string) {
		if to > from {
			f = append(f, fmt.Sprintf("afade=t=%s:ss=%d:ns=%d:curve=%s", dir, from, to-from, curve))
		}
	}
	for _, e := range it.Effects {
		v := c.plan.effectValues(e)
		if keys := v.Keys("db"); e.Type == "gain" && keys != nil {
			f = append(f, c.animatedGain(it, keys)...)
			continue
		}
		if e.Type != "audio-fade" {
			f = append(f, audioEffect(e.Type, v.Num)...)
			continue
		}
		if k := min(int64(v.Num("inFrames")), it.Duration); k > 0 {
			fade("in", local(0), local(k), "tri")
		}
		if k := min(int64(v.Num("outFrames")), it.Duration); k > 0 {
			fade("out", local(it.Duration-k), local(it.Duration), "tri")
		}
	}
	curve := map[string]string{"crossfade": "qsin", "crossfade-linear": "tri"}
	if x := it.FadeIn; x != nil {
		fade("in", 0, local(it.First+x.Frames), curve[x.Type])
	}
	if x := it.FadeOut; x != nil {
		fade("out", local(it.First+it.Frames-x.Frames), total, curve[x.Type])
	}
	if it.GainDb != 0 {
		f = append(f, "volume="+fnum(it.GainDb)+"dB")
	}
	if start > 0 {
		f = append(f, fmt.Sprintf("adelay=%dS:all=1", start))
	}
	out := c.label("a")
	c.chain(fmt.Sprintf("[%d:%d]", in, a.Media.Audio.Index), f, out)
	return out
}

// audio builds the mix. normalizeDb, when set, is the measured loudness
// correction. With measure, the result is the whole unprocessed mix.
func (c *compiler) audio(normalizeDb *float64, measure bool) string {
	var in strings.Builder
	for _, it := range c.plan.Audio {
		in.WriteString(c.audioItem(it))
	}
	var f []string
	if n := len(c.plan.Audio); n > 1 {
		f = append(f, fmt.Sprintf("amix=inputs=%d:normalize=0:duration=longest", n))
	}
	gain := c.plan.GainDb
	if normalizeDb != nil {
		gain += *normalizeDb
	}
	f = append(f, "volume="+fnum(gain)+"dB")
	out := c.label("m")
	if measure {
		f = append(f, "ebur128=peak=true:framelog=quiet")
	} else {
		if normalizeDb != nil {
			f = append(f, fmt.Sprintf("alimiter=limit=%s:level=0:latency=1", fnum(dbToLinear(c.plan.Loudness.PeakDb))))
		}
		from, to := c.samples(c.plan.From), c.samples(c.plan.From+c.plan.Frames)
		f = append(f, fmt.Sprintf("apad=whole_len=%d", to), fmt.Sprintf("atrim=start_sample=%d:end_sample=%d", from, to), "asetpts=N/SR/TB")
	}
	c.chain(in.String(), f, out)
	return out
}

func (c *compiler) args(level string) []string {
	return append(append(ffmpeg.Base(level), c.inputs...), "-filter_complex", strings.Join(c.chains, ";\n"))
}

// invocation is one FFmpeg run and the files it needs in its working directory.
type invocation struct {
	args    []string
	files   map[string][]byte
	filters map[string]bool
}

// measureArgs is the loudness analysis pass.
func measureArgs(p *Plan) invocation {
	c := newCompiler(p)
	out := c.audio(nil, true)
	return invocation{append(c.args("info"), "-map", out, "-f", "null", "-"), c.files, c.filters}
}

// encodeArgs is the output pass, without the output path.
func encodeArgs(p *Plan, o Output, pr Preset, normalizeDb *float64) (*invocation, error) {
	c := newCompiler(p)
	var maps, enc []string
	if pr.VideoEncoder != "" {
		v := c.video()
		w, h := o.size(p, pr)
		f := []string{}
		if w != p.Settings.Width || h != p.Settings.Height {
			f = append(f, fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2:flags=bicubic", w, h), fmt.Sprintf("pad=%d:%d:-1:-1", w, h), "setsar=1")
		}
		if strings.HasPrefix(pr.PixelFormat, "yuv") {
			f = append(f, "scale=out_color_matrix=bt709:out_range=tv", "format="+pr.PixelFormat,
				"setparams=colorspace=bt709:color_primaries=bt709:color_trc=bt709:range=tv")
			enc = append(enc, "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv")
		} else {
			f = append(f, "format="+pr.PixelFormat)
		}
		c.chain(v, f, "[vout]")
		maps = append(maps, "-map", "[vout]")
		// The graph emits exactly p.Frames frames. -frames:v must not be added: on
		// reaching it, FFmpeg drops the last partial audio packet.
		enc = append(enc, "-c:v", pr.VideoEncoder, "-r", p.Settings.FrameRate.String())
		enc = append(enc, pr.videoFlags...)
		switch {
		case o.VideoBitrate != "":
			enc = append(enc, "-b:v", o.VideoBitrate)
		case o.CRF != nil && pr.crf == "":
			return nil, errs.New(errs.Usage, "preset %s has no CRF setting", pr.Name)
		case o.CRF != nil:
			enc = append(enc, "-crf", strconv.Itoa(*o.CRF))
		case pr.crf != "":
			enc = append(enc, "-crf", pr.crf)
		}
	}
	if pr.AudioEncoder != "" && len(p.Audio) > 0 {
		maps = append(maps, "-map", c.audio(normalizeDb, false))
		enc = append(enc, "-c:a", pr.AudioEncoder, "-ar", strconv.Itoa(audioRate(pr, p)))
		if o.AudioBitrate != "" {
			enc = append(enc, "-b:a", o.AudioBitrate)
		} else if pr.audioRate != "" {
			enc = append(enc, "-b:a", pr.audioRate)
		}
	}
	if pr.VideoEncoder != "" {
		enc = append(enc, c.subtitles(strings.ToLower(strings.TrimPrefix(filepath.Ext(o.Path), ".")))...)
	}
	if c.err != nil {
		return nil, c.err
	}
	if len(maps) == 0 {
		return nil, errs.New(errs.Validation, "sequence %s has no audio for preset %s", p.Sequence, pr.Name)
	}
	args := append(c.args("error"), maps...)
	args = append(append(args, "-map_metadata", "-1"), enc...)
	return &invocation{append(args, pr.muxFlags...), c.files, c.filters}, nil
}

// audioRate is the project rate except for codecs with a fixed rate.
func audioRate(pr Preset, p *Plan) int {
	if pr.AudioEncoder == "libopus" {
		return 48000
	}
	return p.Settings.SampleRate
}

// Filters lists every FFmpeg filter the compiler can emit.
func Filters() []string {
	return strings.Fields(`acompressor adelay aformat afade afftdn alimiter amix apad aresample asetnsamples asetpts atempo atrim
		chromakey color colorchannelmixer convolution crop ebur128 equalizer fade format fps gblur hflip highpass lowpass
		lutrgb overlay pad pan rotate scale sendcmd setparams setpts setsar settb tpad transpose trim vflip volume xfade`)
}
