package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
	"github.com/mcisback/montago-headless-video-editor/internal/text"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

const maxCells = 48

// SheetRequest selects frames of a sequence, or of a source if Asset is set.
type SheetRequest struct {
	Project, Sequence string
	Asset             string   // asset id or name, or a file
	At                []string // exact positions; otherwise frames are spread over the range
	From, To          string
	Count             int  // default 12
	Shots             bool // one frame from the middle of every shot, instead of Count
	Columns           int  // default 4
	Width             int  // of one picture; default 320
	Output            string
	Dir               string // also save each picture here
	Overwrite         bool
}

// SheetCell describes one picture, numbered from 1 in reading order.
type SheetCell struct {
	Number   int      `json:"number"`
	Frame    int64    `json:"frame"` // at the project frame rate
	Seconds  float64  `json:"seconds"`
	Timecode string   `json:"timecode"`
	Clips    []string `json:"clips,omitempty"` // on the timeline, bottom to top
	Path     string   `json:"path,omitempty"`
}

type SheetResult struct {
	Asset    string      `json:"asset,omitempty"`
	Sequence string      `json:"sequence,omitempty"`
	Columns  int         `json:"columns"`
	Cells    []SheetCell `json:"cells"`
	Path     string      `json:"path,omitempty"`
	Warnings []string    `json:"warnings,omitempty"`
	JPEG     []byte      `json:"-"`
}

// sheetSource is what the frames are taken from: a project's sequence, or a
// temporary one holding nothing but the source, so that both show pictures exactly
// as the renderer would.
type sheetSource struct {
	p       *project.Project
	seq     *project.Sequence
	resolve func(string) (string, error)
	cuts    func() ([]int64, error) // frames where shots start
}

func (e *Engine) sheetSource(ctx context.Context, r SheetRequest, res *SheetResult) (*sheetSource, error) {
	p, s, err := e.Load(r.Project)
	if r.Asset == "" {
		if err != nil {
			return nil, err
		}
		seq, err := (&timeline.Editor{P: p}).Sequence(r.Sequence)
		if err != nil {
			return nil, err
		}
		res.Sequence = seq.ID
		return &sheetSource{p, seq, func(path string) (string, error) { return e.within(filepath.Dir(s.Path), filepath.FromSlash(path)) },
			func() ([]int64, error) {
				var cuts []int64
				for _, c := range pictures(seq, -1) {
					if c.Text == nil {
						cuts = append(cuts, c.TimelineStartFrames, c.End())
					}
				}
				return cuts, nil
			}}, nil
	}
	fps, store := rational.Rational{Num: 30, Den: 1}, (*project.Store)(nil)
	abs := ""
	if err == nil {
		fps, store = p.Settings.FrameRate, &s
		if a, aerr := findAsset(p, r.Asset); aerr == nil {
			if abs, err = e.assetPath(s, a); err != nil {
				return nil, err
			}
			res.Asset = a.ID
		}
	} else if errs.From(err).Code != errs.NotFound {
		return nil, err
	}
	if abs == "" {
		if abs, err = e.Path(r.Asset); err != nil {
			return nil, err
		}
		res.Asset = r.Asset
	}
	info, typ, err := media.Probe(ctx, e.Tools, abs)
	if err != nil {
		return nil, err
	}
	if info.Video == nil {
		return nil, errs.New(errs.Validation, "%s has no picture", r.Asset)
	}
	a := &project.Asset{ID: "source", Path: "source", Type: typ, Media: info}
	even := func(n int) int { return max(16, min(8192, n/2*2)) }
	tmp := &project.Project{SchemaVersion: project.SchemaVersion, Name: "source", Assets: []*project.Asset{a},
		Settings: project.Settings{Width: even(info.Video.Width), Height: even(info.Video.Height), FrameRate: fps, SampleRate: 48000}}
	frames, bounded := tmp.SourceLimit(a)
	if !bounded {
		frames = 1
	}
	seq := &project.Sequence{ID: "source", Tracks: []*project.Track{{ID: "V1", Type: project.Video,
		Clips: []*project.Clip{{ID: "source", AssetID: a.ID, DurationFrames: max(1, frames)}}}}}
	tmp.Sequences = []*project.Sequence{seq}
	return &sheetSource{tmp, seq, func(string) (string, error) { return abs, nil }, func() ([]int64, error) {
		if typ == project.Image {
			return nil, nil
		}
		an, err := e.analyze(ctx, store, abs, fps, media.AnalyzeOptions{Kinds: []string{"scenes"}})
		if err != nil {
			return nil, err
		}
		var cuts []int64
		for _, x := range an.Scenes {
			cuts = append(cuts, x.Frame)
		}
		return cuts, nil
	}}, nil
}

// pictures lists the clips that are drawn at a frame, bottom to top; a negative
// frame lists all.
func pictures(s *project.Sequence, frame int64) []*project.Clip {
	solo := slices.ContainsFunc(s.Tracks, func(t *project.Track) bool { return t.Type == project.Video && t.Solo })
	var out []*project.Clip
	for _, t := range s.Tracks {
		if t.Type != project.Video || t.Hidden || solo && !t.Solo {
			continue
		}
		for _, c := range t.Clips {
			if !c.Disabled && (frame < 0 || c.TimelineStartFrames <= frame && frame < c.End()) {
				out = append(out, c)
			}
		}
	}
	return out
}

// choose picks the frames to show.
func (r SheetRequest) choose(src *sheetSource, res *SheetResult) ([]int64, error) {
	fps, total := src.p.Settings.FrameRate, src.seq.Duration()
	if total == 0 {
		return nil, errs.New(errs.Validation, "sequence %s is empty", src.seq.ID)
	}
	if len(r.At) > 0 {
		if r.From != "" || r.To != "" || r.Shots || r.Count != 0 {
			return nil, errs.New(errs.Usage, "give exact positions, or a range with a count or shots, not both")
		}
		if len(r.At) > maxCells {
			return nil, errs.New(errs.Usage, "at most %d frames fit on a contact sheet", maxCells)
		}
		var out []int64
		for _, s := range r.At {
			n, err := rational.ParseFrames(s, fps)
			if err != nil {
				return nil, err
			}
			if n < 0 || n >= total {
				return nil, errs.New(errs.Validation, "%s is outside the picture, which has %d frames", s, total)
			}
			out = append(out, n)
		}
		return out, nil
	}
	from, to := int64(0), total
	for _, v := range []struct {
		in  string
		out *int64
	}{{r.From, &from}, {r.To, &to}} {
		if v.in != "" {
			var err error
			if *v.out, err = rational.ParseFrames(v.in, fps); err != nil {
				return nil, err
			}
		}
	}
	if to = min(to, total); from < 0 || from >= to {
		return nil, errs.New(errs.Validation, "range %d-%d is outside the picture, which has %d frames", from, to, total)
	}
	var out []int64
	if r.Shots {
		if r.Count != 0 {
			return nil, errs.New(errs.Usage, "give a count or shots, not both")
		}
		cuts, err := src.cuts()
		if err != nil {
			return nil, err
		}
		cuts = slices.DeleteFunc(append(cuts, from, to), func(n int64) bool { return n < from || n > to })
		slices.Sort(cuts)
		cuts = slices.Compact(cuts)
		for i := range len(cuts) - 1 {
			out = append(out, (cuts[i]+cuts[i+1])/2)
		}
		if n := len(out); n > maxCells {
			res.Warnings = append(res.Warnings, fmt.Sprintf("showing the first %d of %d shots; continue from %df", maxCells, n, cuts[maxCells]))
			out = out[:maxCells]
		}
		return out, nil
	}
	if r.Count == 0 {
		r.Count = 12
	}
	if r.Count < 1 || r.Count > maxCells {
		return nil, errs.New(errs.Usage, "count must be within 1..%d", maxCells)
	}
	n := min(int64(r.Count), to-from)
	for i := range n {
		out = append(out, from+(2*i+1)*(to-from)/(2*n))
	}
	return out, nil
}

// ContactSheet renders frames and arranges them on one image, each with its number
// and timecode.
func (e *Engine) ContactSheet(ctx context.Context, r SheetRequest) (*SheetResult, error) {
	res := &SheetResult{Cells: []SheetCell{}}
	src, err := e.sheetSource(ctx, r, res)
	if err != nil {
		return nil, err
	}
	frames, err := r.choose(src, res)
	if err != nil {
		return nil, err
	}
	if r.Width == 0 {
		r.Width = 320
	}
	if r.Columns == 0 {
		r.Columns = 4
	}
	if r.Width < 64 || r.Width > 1920 || r.Columns < 1 || r.Columns > 12 {
		return nil, errs.New(errs.Usage, "width must be within 64..1920 and columns within 1..12")
	}
	res.Columns = min(r.Columns, len(frames))
	rows := (len(frames) + res.Columns - 1) / res.Columns
	set := src.p.Settings
	w := r.Width / 2 * 2
	h := max(16, int(math.Round(float64(w)*float64(set.Height)/float64(set.Width)/2))*2)
	bar := max(16, w/14)
	if int64(res.Columns*w)*int64(rows*(h+bar)) > 64e6 {
		return nil, errs.New(errs.Usage, "the contact sheet would be larger than 64 megapixels").WithHint("use fewer or smaller pictures")
	}
	// Refuse before the work, not after.
	if r.Output != "" {
		if res.Path, err = e.Path(r.Output); err != nil {
			return nil, err
		}
		if x := strings.ToLower(filepath.Ext(res.Path)); x != ".jpg" && x != ".jpeg" && x != ".png" {
			return nil, errs.New(errs.Usage, "contact sheets are written as .jpg or .png, not %q", r.Output)
		}
		if err := vacant(res.Path, r.Overwrite); err != nil {
			return nil, err
		}
	}
	dir, err := os.MkdirTemp("", "montago-sheet-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	names := make([]string, len(frames))
	for i, n := range frames {
		sec, _ := rational.Seconds(n, set.FrameRate).Float64()
		c := SheetCell{Number: i + 1, Frame: n, Seconds: math.Round(sec*1000) / 1000, Timecode: rational.Timecode(n, set.FrameRate)}
		if r.Asset == "" {
			for _, x := range pictures(src.seq, n) {
				c.Clips = append(c.Clips, x.ID)
			}
		}
		names[i] = filepath.Join(dir, fmt.Sprintf("%d.png", i))
		if r.Dir != "" {
			if c.Path, err = e.Path(filepath.Join(r.Dir, fmt.Sprintf("frame_%06d.png", n))); err != nil {
				return nil, err
			}
			if err := vacant(c.Path, r.Overwrite); err != nil {
				return nil, err
			}
		}
		res.Cells = append(res.Cells, c)
	}

	// Seeking to each frame is much cheaper than decoding everything between them.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	var mu sync.Mutex
	for i, n := range frames {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			plan, err := render.BuildPlan(src.p, src.seq, render.Range{From: n, To: n + 1}, src.resolve)
			if err == nil {
				err = render.Preflight(ctx, e.Tools, plan)
			}
			if err == nil {
				plan.Loudness = nil // needs the whole mix, and there is no sound here
				_, err = render.Run(ctx, e.Tools, plan, render.Output{Path: names[i], Preset: "png", Width: w, Height: h}, nil)
			}
			if err != nil {
				cancel(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, x := range plan.Warnings {
				if !slices.Contains(res.Warnings, x) {
					res.Warnings = append(res.Warnings, x)
				}
			}
		}()
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}

	sheet := image.NewRGBA(image.Rect(0, 0, res.Columns*w, rows*(h+bar)))
	draw.Draw(sheet, sheet.Rect, image.NewUniform(color.RGBA{24, 24, 24, 255}), image.Point{}, draw.Src)
	var fonts text.Fonts
	for i, c := range res.Cells {
		data, err := os.ReadFile(names[i])
		if err != nil {
			return nil, err
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		at := image.Pt(i%res.Columns*w, i/res.Columns*(h+bar))
		draw.Draw(sheet, img.Bounds().Add(at), img, image.Point{}, draw.Src)
		label, err := fonts.Draw(fmt.Sprintf("%d   %s", c.Number, c.Timecode), text.Style{Size: float64(bar) * 0.75, MaxWidth: 1}, w, h)
		if err != nil {
			return nil, err
		}
		p := at.Add(image.Pt((w-label.Rect.Dx())/2, h+(bar-label.Rect.Dy())/2))
		clip := image.Rect(at.X, at.Y+h, at.X+w, at.Y+h+bar).Intersect(label.Rect.Add(p))
		draw.Draw(sheet, clip, label, clip.Min.Sub(p), draw.Over)
		if c.Path != "" {
			if err := project.WriteAtomic(c.Path, data); err != nil {
				return nil, err
			}
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, sheet, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	res.JPEG = buf.Bytes()
	if res.Path == "" {
		return res, nil
	}
	data := res.JPEG
	if strings.EqualFold(filepath.Ext(res.Path), ".png") {
		if data, err = text.PNG(sheet); err != nil {
			return nil, err
		}
	}
	return res, project.WriteAtomic(res.Path, data)
}

// vacant fails if a file is in the way.
func vacant(path string, overwrite bool) error {
	if _, err := os.Lstat(path); err == nil && !overwrite {
		return errs.New(errs.Conflict, "%s already exists", path).WithHint("set overwrite to replace it")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
