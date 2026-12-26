package render

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
)

// Output describes the file to write.
type Output struct {
	Path         string `json:"path"` // absolute
	Preset       string `json:"preset,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	CRF          *int   `json:"crf,omitempty"`
	VideoBitrate string `json:"videoBitrate,omitempty"`
	AudioBitrate string `json:"audioBitrate,omitempty"`
	Overwrite    bool   `json:"overwrite,omitempty"`
}

func (o Output) size(p *Plan, pr Preset) (int, int) {
	w, h := p.Settings.Width, p.Settings.Height
	if pr.Width > 0 {
		w, h = pr.Width, pr.Height
	}
	if o.Width > 0 {
		w, h = o.Width, o.Height
	}
	return w, h
}

// Progress is reported while a render runs.
type Progress struct {
	Stage   string  `json:"stage"` // measure or encode
	Frame   int64   `json:"frame"`
	Frames  int64   `json:"frames"`
	Percent float64 `json:"percent"`
}

// Result describes a finished file, as measured by probing it.
type Result struct {
	Path     string             `json:"path"`
	Preset   string             `json:"preset"`
	Bytes    int64              `json:"bytes"`
	Frames   int64              `json:"frames"`
	Media    *project.MediaInfo `json:"media"`
	Warnings []string           `json:"warnings"`
}

var bitrateRE = regexp.MustCompile(`^[1-9][0-9]{0,8}[kM]?$`)

// Check resolves the preset and validates the output settings.
func (o Output) Check(t *ffmpeg.Tools, p *Plan) (Preset, error) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(o.Path), "."))
	name := o.Preset
	if name == "" {
		name = defaultPreset(ext)
	}
	i := slices.IndexFunc(presets, func(p Preset) bool { return p.Name == name })
	if i < 0 {
		return Preset{}, errs.New(errs.NotFound, "no preset %q", name).WithHint("available: %s", presetNames())
	}
	pr := presets[i]
	if !slices.Contains(pr.Extensions, ext) {
		return pr, errs.New(errs.Usage, "preset %s cannot write .%s files", name, ext).WithHint("use .%s", strings.Join(pr.Extensions, " or ."))
	}
	if o.Width != 0 || o.Height != 0 {
		if o.Width < 16 || o.Height < 16 || o.Width > 16384 || o.Height > 16384 || o.Width%2 != 0 || o.Height%2 != 0 {
			return pr, errs.New(errs.Usage, "output size %dx%d must be even and within 16..16384", o.Width, o.Height)
		}
	}
	if o.CRF != nil && (*o.CRF < 0 || *o.CRF > 63) {
		return pr, errs.New(errs.Usage, "crf must be within 0..63")
	}
	for _, b := range []string{o.VideoBitrate, o.AudioBitrate} {
		if b != "" && !bitrateRE.MatchString(b) {
			return pr, errs.New(errs.Usage, "invalid bitrate %q", b).WithHint("use forms like 8M or 192k")
		}
	}
	if name == "png" && p.Frames != 1 {
		return pr, errs.New(errs.Usage, "preset png writes a single frame").WithHint("use render frame")
	}
	for _, e := range []string{pr.VideoEncoder, pr.AudioEncoder} {
		if e != "" && !t.HasEncoder(e) {
			if _, err := t.Version(); err != nil {
				return pr, err
			}
			return pr, errs.New(errs.Unsupported, "this FFmpeg build has no %s encoder, needed by preset %s", e, name).WithHint("run montago doctor")
		}
	}
	for _, a := range p.Assets {
		if same(a.Path, o.Path) {
			return pr, errs.New(errs.Conflict, "the output would overwrite source asset %s", a.ID)
		}
	}
	if _, err := os.Stat(o.Path); err == nil && !o.Overwrite {
		return pr, errs.New(errs.Conflict, "%s already exists", o.Path).WithHint("set overwrite to replace it")
	}
	if pr.VideoEncoder != "" && !slices.Contains([]string{"mp4", "mov", "mkv", "webm"}, ext) && ext != "png" {
		for _, c := range p.Captions {
			if c.Mode == project.CaptionsEmbed {
				return pr, errs.New(errs.Unsupported, ".%s files cannot hold caption track %s", ext, c.Track).WithHint("set the track to burn or off")
			}
		}
	}
	return pr, nil
}

func same(a, b string) bool {
	if a == b {
		return true
	}
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

// Preflight probes every source, replacing stored metadata with current facts.
func Preflight(ctx context.Context, t *ffmpeg.Tools, p *Plan) error {
	failures := make([]error, len(p.Assets))
	notes := make([]string, len(p.Assets))
	sem := make(chan struct{}, runtime.NumCPU())
	var wg sync.WaitGroup
	for i := range p.Assets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			a := &p.Assets[i]
			info, typ, err := media.Probe(ctx, t, a.Path)
			if err != nil {
				failures[i] = err
				return
			}
			if a.Media != nil && a.Media.Fingerprint != "" && a.Media.Fingerprint != info.Fingerprint {
				notes[i] = fmt.Sprintf("asset %s changed on disk since it was imported", a.ID)
			}
			if typ != a.Type && !(a.Type == project.Audio && info.Audio != nil) {
				failures[i] = errs.New(errs.Media, "asset %s is declared as %s but the file is %s", a.ID, a.Type, typ)
			}
			a.Media = info
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var bad []string
	var first error
	for i, err := range failures {
		if err != nil {
			first = err
			bad = append(bad, fmt.Sprintf("%s: %s", p.Assets[i].ID, err))
		}
	}
	if len(bad) == 1 {
		return first
	} else if len(bad) > 1 {
		e := errs.New(errs.Media, "%d assets cannot be used", len(bad)).WithHint("fix their paths with media relink")
		e.Details = bad
		return e
	}
	byID := map[string]*project.MediaInfo{}
	for i, a := range p.Assets {
		byID[a.ID] = a.Media
		if notes[i] != "" {
			p.Warnings = append(p.Warnings, notes[i])
		}
	}
	picture := map[string]bool{}
	for _, l := range p.Layers {
		for _, c := range l.Clips {
			picture[c.Asset] = true
		}
	}
	for _, a := range p.Assets {
		if v := a.Media.Video; picture[a.ID] {
			if v == nil {
				return errs.New(errs.Media, "asset %s has no picture", a.ID)
			}
			if v.Transfer == "smpte2084" || v.Transfer == "arib-std-b67" {
				p.Warnings = append(p.Warnings, fmt.Sprintf("asset %s is HDR; it is converted to SDR, with highlights above 203 nits compressed", a.ID))
			}
		}
	}
	for _, it := range p.Audio {
		if byID[it.Asset].Audio == nil {
			return errs.New(errs.Media, "asset %s has no audio", it.Asset)
		}
	}
	return nil
}

// Commands returns the FFmpeg argument vectors a render would run. With
// loudness normalization, the gain in the encode pass is a placeholder of 0 dB.
// Large sequences take several: submixes first, then stretches of the picture,
// whose output is piped to the last command.
func Commands(t *ffmpeg.Tools, p *Plan, o Output) ([][]string, error) {
	pr, err := o.Check(t, p)
	if err != nil {
		return nil, err
	}
	var out [][]string
	add := func(inv *invocation, err error) error {
		if err == nil {
			err = t.RequireFilters(sorted(inv.filters)...)
		}
		if err == nil {
			out = append(out, inv.args)
		}
		return err
	}
	var gain *float64
	if pr.AudioEncoder != "" {
		var mixes []submix
		p, mixes = p.mixdown("")
		for _, m := range mixes {
			if err := add(m.args(), nil); err != nil {
				return nil, err
			}
		}
		if p.Loudness != nil && len(p.Audio) > 0 {
			inv := measureArgs(p)
			if err := add(&inv, nil); err != nil {
				return nil, err
			}
			gain = new(float64)
		}
	}
	cuts := p.stretches()
	piped := pr.VideoEncoder != "" && len(cuts) > 2
	if piped {
		for i := range len(cuts) - 1 {
			if err := add(frameArgs(p.pictures(cuts[i], cuts[i+1]), o, pr)); err != nil {
				return nil, err
			}
		}
	}
	if err := add(encodeArgs(p, o, pr, gain, piped)); err != nil {
		return nil, err
	}
	last := len(out) - 1
	out[last] = append(out[last], "file:"+o.Path)
	return out, nil
}

// workdir writes an invocation's files to a new temporary directory. Long filter
// graphs go there too, because argument vectors are limited (32 KiB in total on
// Windows).
func workdir(t *ffmpeg.Tools, inv *invocation) (dir string, args []string, clean func(), err error) {
	if err := t.RequireFilters(sorted(inv.filters)...); err != nil {
		return "", nil, nil, err
	}
	if dir, err = os.MkdirTemp("", "montago-render-"); err != nil {
		return "", nil, nil, err
	}
	clean = func() { os.RemoveAll(dir) }
	args = slices.Clone(inv.args)
	files := maps.Clone(inv.files)
	if i := slices.Index(args, "-filter_complex"); i >= 0 && len(args[i+1]) > 8000 {
		files["graph.txt"] = []byte(args[i+1])
		args[i], args[i+1] = "-/filter_complex", "graph.txt"
		if v := t.Major(); v > 0 && v < 7 {
			args[i] = "-filter_complex_script"
		}
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			clean()
			return "", nil, nil, err
		}
	}
	return dir, args, clean, nil
}

func sorted(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Run executes a plan that has passed Preflight. The output appears at its final
// path only when complete.
func Run(ctx context.Context, t *ffmpeg.Tools, p *Plan, o Output, report func(Progress)) (*Result, error) {
	pr, err := o.Check(t, p)
	if err != nil {
		return nil, err
	}
	if report == nil {
		report = func(Progress) {}
	}
	warnings := slices.Clone(p.Warnings)
	if pr.AudioEncoder != "" {
		q, clean, err := p.premix(ctx, t)
		if err != nil {
			return nil, err
		}
		defer clean()
		p = q
	}
	var gain *float64
	if p.Loudness != nil && len(p.Audio) > 0 && pr.AudioEncoder != "" {
		report(Progress{Stage: "measure", Frames: p.Frames})
		m, err := MeasureMix(ctx, t, p)
		if err != nil {
			return nil, err
		}
		if m.IntegratedLufs != nil {
			g := p.Loudness.TargetLufs - *m.IntegratedLufs
			gain = &g
		} else {
			warnings = append(warnings, "the mix is silent; loudness was not normalized")
		}
	}
	cuts := p.stretches()
	if pr.VideoEncoder == "" {
		cuts = nil
	}
	inv, err := encodeArgs(p, o, pr, gain, len(cuts) > 2)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(o.Path), 0o755); err != nil {
		return nil, err
	}
	// The name is unique and created by us, so a planted link is never followed.
	ext := filepath.Ext(o.Path)
	f, err := os.CreateTemp(filepath.Dir(o.Path), "."+strings.TrimSuffix(filepath.Base(o.Path), ext)+".partial.*"+ext)
	if err != nil {
		return nil, err
	}
	partial := f.Name()
	f.Close()
	defer os.Remove(partial)
	inv.args = append([]string{"-y"}, append(inv.args, "file:"+partial)...)
	total := float64(rational.Round(micros(rational.Seconds(p.Frames, p.Settings.FrameRate))))
	err = encode(ctx, t, p, o, pr, inv, cuts, func(frame, us int64) {
		pct := 100 * float64(us) / total
		if pr.VideoEncoder != "" {
			pct = 100 * float64(frame) / float64(p.Frames)
		} else {
			frame = int64(float64(p.Frames) * float64(us) / total)
		}
		report(Progress{"encode", max(0, min(frame, p.Frames)), p.Frames, max(0, min(100, pct))})
	})
	if err != nil {
		return nil, err
	}
	info, _, err := media.Probe(ctx, t, partial)
	if err != nil {
		return nil, errs.New(errs.Render, "the rendered file failed verification: %s", err)
	}
	if !o.Overwrite {
		if _, err := os.Stat(o.Path); err == nil {
			return nil, errs.New(errs.Conflict, "%s was created by something else during the render", o.Path)
		}
	}
	if err := os.Chmod(partial, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(partial, o.Path); err != nil {
		return nil, err
	}
	st, err := os.Stat(o.Path)
	if err != nil {
		return nil, err
	}
	return &Result{Path: o.Path, Preset: pr.Name, Bytes: st.Size(), Frames: p.Frames, Media: info, Warnings: warnings}, nil
}
