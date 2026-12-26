package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"

	"github.com/mcisback/montago-headless-video-editor/internal/actor"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/provider"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
	"github.com/mcisback/montago-headless-video-editor/internal/speech"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

// speakVersion changes when the same request would give different footage.
const speakVersion = 1

const (
	maxSpeechSeconds = 30 * 60
	maxText          = 40_000
)

// SpeakRequest asks for footage of an actor who says Text, or whose lips follow the
// recording Audio.
type SpeakRequest struct {
	Project        string `json:"-"`
	Actor          string `json:"actor" jsonschema:"actor id or name"`
	Scope          string `json:"scope,omitempty" jsonschema:"project or user; default both, the project first"`
	Text           string `json:"text,omitempty" jsonschema:"what the actor says; or give audio"`
	Audio          string `json:"audio,omitempty" jsonschema:"asset id, asset name or file with the recorded voice, instead of text"`
	Reference      string `json:"reference,omitempty" jsonschema:"id or label of the picture to animate; default the primary one"`
	Provider       string `json:"provider,omitempty" jsonschema:"provider that animates; default by preference"`
	SpeechProvider string `json:"speechProvider,omitempty" jsonschema:"provider that speaks the text; default the actor's voice"`
	Voice          string `json:"voice,omitempty" jsonschema:"voice of the speech provider; default the actor's"`
	Emotion        string `json:"emotion,omitempty" jsonschema:"such as happy, if the provider supports it"`
	Seed           int64  `json:"seed,omitempty" jsonschema:"another number gives another take; default 0"`
	Size           int    `json:"size,omitempty" jsonschema:"longer side of the footage in pixels, 256 to 2160; default 1080, never more than the picture has"`
	Background     string `json:"background,omitempty" jsonschema:"color behind a transparent picture, such as #00ff00 for keying; default #808080"`
	Output         string `json:"output,omitempty" jsonschema:"MP4 file to write; default in the directory generated beside the project"`
	Overwrite      bool   `json:"overwrite,omitempty" jsonschema:"replace an existing file"`
	Force          bool   `json:"force,omitempty" jsonschema:"generate again even if the project has this footage"`
}

// SpeechPlan is a checked request.
type SpeechPlan struct {
	Actor      string           `json:"actor"`
	Name       string           `json:"name"`
	Version    int              `json:"version"`
	Reference  string           `json:"reference"`
	Animation  *provider.Choice `json:"animation"`
	Speech     *provider.Choice `json:"speech,omitempty"`
	Characters int              `json:"characters,omitempty"`
	Sends      []string         `json:"sends"` // what leaves this computer, and to whom
	Seconds    float64          `json:"seconds,omitempty"`
	Frames     int64            `json:"frames,omitempty"`
	Width      int              `json:"width"`
	Height     int              `json:"height"`
	Output     string           `json:"output"`
	Existing   string           `json:"existingAsset,omitempty"` // it would be reused

	req     SpeakRequest
	store   project.Store
	view    *ActorView
	ref     *actor.Reference
	poses   map[string]*actor.Reference
	bg      color.NRGBA
	audio   string
	info    *project.MediaInfo
	audioID string
	text    provider.SpeechRequest
	key     string
}

// SpeakResult is the generated footage, an ordinary asset.
type SpeakResult struct {
	Asset    *project.Asset `json:"asset"`
	Path     string         `json:"path"`
	Cached   bool           `json:"cached"`
	Words    int            `json:"words,omitempty"` // stored as the asset's transcript
	Revision int            `json:"revision"`
}

func digest(v ...any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

// PlanSpeech checks everything that can be checked without generating or sending
// anything.
func (e *Engine) PlanSpeech(ctx context.Context, r SpeakRequest) (*SpeechPlan, error) {
	pr, s, err := e.Load(r.Project)
	if err != nil {
		return nil, err
	}
	if (strings.TrimSpace(r.Text) == "") == (r.Audio == "") {
		return nil, errs.New(errs.Usage, "give either text or audio")
	}
	v, err := e.Actor(ActorQuery{Project: r.Project, Scope: r.Scope, Actor: r.Actor})
	if err != nil {
		return nil, err
	}
	if err := v.Usable(); err != nil {
		return nil, err
	}
	p := &SpeechPlan{Actor: v.ID, Name: v.Name, Version: v.Actor.Version, Sends: []string{}, req: r, store: s, view: v, poses: map[string]*actor.Reference{}}
	if p.ref, err = v.Actor.Reference(r.Reference); err != nil {
		return nil, err
	}
	p.Reference = p.ref.ID
	if _, err := v.library.File(v.Actor, p.ref); err != nil {
		return nil, err
	}
	for _, role := range []string{"mouth_open", "mouth_half", "eyes_closed"} {
		for i := range v.References {
			// Drawings belong to the picture of the same proportions.
			if x := &v.References[i]; x.Role == role && p.poses[role] == nil && x.Width*p.ref.Height == x.Height*p.ref.Width {
				p.poses[role] = x
			}
		}
	}
	if r.Size == 0 {
		r.Size = 1080
	}
	if r.Size < 256 || r.Size > 2160 {
		return nil, errs.New(errs.Usage, "the size must be 256 to 2160 pixels")
	}
	if r.Background == "" {
		r.Background = "#808080"
	}
	if n, err := fmt.Sscanf(strings.ToLower(r.Background)+"|", "#%02x%02x%02x|", &p.bg.R, &p.bg.G, &p.bg.B); err != nil || n != 3 || len(r.Background) != 7 {
		return nil, errs.New(errs.Usage, "invalid color %q", r.Background).WithHint("use a form like #00ff00")
	}
	p.bg.A = 255
	scale := min(1, float64(r.Size)/float64(max(p.ref.Width, p.ref.Height)))
	even := func(n int) int { return max(2, int(math.Round(float64(n)*scale/2))*2) }
	p.Width, p.Height = even(p.ref.Width), even(p.ref.Height)

	reg, err := e.providers()
	if err != nil {
		return nil, err
	}
	poses := map[string]string{}
	for k := range p.poses {
		poses[k] = k
	}
	p.Animation, err = reg.Pick(provider.Talking, []provider.Preference{{From: "request", Provider: r.Provider}, {From: "actor", Provider: v.Providers[provider.Talking]}, {From: "project", Provider: pr.Providers[provider.Talking]}},
		func(x provider.Provider) error {
			if !x.Spec().AnyFace && v.Face != "human" {
				return errs.New(errs.Validation, "%s needs a human face, and actor %s has none", x.Spec().Name, v.Name)
			}
			return x.(provider.Animator).Check(provider.AnimationRequest{Poses: poses, Emotion: r.Emotion})
		})
	if err != nil {
		return nil, err
	}
	an := p.Animation.Provider.(provider.Animator)
	voice := any(nil)
	if r.Audio != "" {
		if err := e.planAudio(ctx, pr, p); err != nil {
			return nil, err
		}
		voice = p.audioID
	} else {
		if voice, err = e.planText(reg, pr, p); err != nil {
			return nil, err
		}
	}
	pics := []string{p.ref.SHA256}
	for _, role := range []string{"mouth_open", "mouth_half", "eyes_closed"} {
		if x := p.poses[role]; x != nil && an.Spec().AnyFace {
			pics = append(pics, role, x.SHA256)
		}
	}
	p.key = digest(speakVersion, pics, p.Width, p.Height, p.bg, p.Animation.ID, an.Model(), r.Emotion, r.Seed, voice)

	if r.Output != "" {
		if p.Output, err = e.Path(r.Output); err != nil {
			return nil, err
		}
	} else {
		name := strings.Trim(notName.ReplaceAllString(strings.ToLower(v.Name), "-"), "-")
		if name == "" {
			name = "actor"
		}
		if p.Output, err = e.within(filepath.Dir(s.Path), filepath.Join("generated", name+"-"+p.key[:10]+".mp4")); err != nil {
			return nil, err
		}
	}
	if strings.ToLower(filepath.Ext(p.Output)) != ".mp4" {
		return nil, errs.New(errs.Usage, "generated footage is an .mp4 file")
	}
	if !r.Force {
		for _, a := range pr.Assets {
			if a.Generated == nil || a.Generated.Key != p.key || a.Media == nil {
				continue
			}
			abs, err := e.assetPath(s, a)
			if err != nil || r.Output != "" && abs != p.Output {
				continue
			}
			if f, err := media.Fingerprint(abs); err == nil && f == a.Media.Fingerprint {
				p.Existing, p.Output, p.Sends = a.ID, abs, []string{}
				return p, nil
			}
		}
	}
	for _, c := range []*provider.Choice{p.Animation, p.Speech} {
		if c != nil && c.Blocked != nil {
			return nil, c.Blocked
		}
	}
	// A file at the default path was made from the same inputs.
	if err := vacant(p.Output, r.Overwrite || r.Output == ""); err != nil {
		return nil, err
	}
	return p, nil
}

var notName = regexp.MustCompile(`[^a-z0-9]+`)

func (e *Engine) planAudio(ctx context.Context, pr *project.Project, p *SpeechPlan) error {
	if p.req.SpeechProvider != "" || p.req.Voice != "" {
		return errs.New(errs.Usage, "a speech provider and voice are for text, not for a recording")
	}
	var err error
	if a, aerr := findAsset(pr, p.req.Audio); aerr == nil {
		p.audio, err = e.assetPath(p.store, a)
	} else {
		p.audio, err = e.Path(p.req.Audio)
	}
	if err != nil {
		return err
	}
	if p.info, _, err = media.Probe(ctx, e.Tools, p.audio); err != nil {
		return err
	}
	if p.info.Audio == nil {
		return errs.New(errs.Validation, "%s has no audio", p.req.Audio)
	}
	if d := p.info.Duration; d != nil {
		p.Seconds, _ = d.Rat().Float64()
		if p.Seconds > maxSpeechSeconds {
			return errs.New(errs.Validation, "the recording is %.0f minutes long; at most %d are possible at once", p.Seconds/60, maxSpeechSeconds/60).WithHint("divide it into several files")
		}
		p.Frames = int64(math.Ceil(p.Seconds * float64(p.Animation.Provider.Spec().FrameRate)))
	}
	p.audioID, err = hashFile(p.audio)
	return err
}

func (e *Engine) planText(reg *provider.Registry, pr *project.Project, p *SpeechPlan) (any, error) {
	r, v := p.req, p.view.Voice
	if v == nil {
		v = &actor.Voice{}
	}
	text := strings.TrimSpace(r.Text)
	if len(text) > maxText {
		return nil, errs.New(errs.Usage, "the text is too long: at most %d bytes at once", maxText)
	}
	p.text = provider.SpeechRequest{Text: pronounce(text, v.Pronunciation), Voice: r.Voice, Seed: r.Seed}
	// The actor's voice belongs to one provider and means nothing to another.
	if r.SpeechProvider == "" || r.SpeechProvider == v.Provider {
		p.text.Model, p.text.Language, p.text.Settings = v.Model, v.Language, v.Settings
		if r.Voice == "" {
			p.text.Voice = v.Voice
		}
	}
	c, err := reg.Config()
	if err != nil {
		return nil, err
	}
	p.Characters = provider.Characters(p.text.Text)
	p.Speech, err = reg.Pick(provider.Speech, []provider.Preference{{From: "request", Provider: r.SpeechProvider}, {From: "actor", Provider: v.Provider}, {From: "project", Provider: pr.Providers[provider.Speech]}},
		func(x provider.Provider) error {
			if x.Spec().Paid && p.Characters > c.MaxCharacters {
				return errs.New(errs.Forbidden, "the text has %d characters; at most %d may be sent to a paid service at once", p.Characters, c.MaxCharacters).
					WithHint("shorten or divide it, or the user can raise the limit with: montago provider allow %s --max-characters N", x.Spec().ID)
			}
			return x.(provider.Speaker).Check(p.text)
		})
	if err != nil {
		return nil, err
	}
	if s := p.Speech.Provider.Spec(); s.Cloud {
		p.Sends = append(p.Sends, fmt.Sprintf("the text, %d characters, to %s", p.Characters, s.Name))
	}
	return []any{p.Speech.ID, c.Settings[p.Speech.ID], p.text}, nil
}

// pronounce replaces whole words by what should be spoken.
func pronounce(text string, words map[string]string) string {
	keys := []string{}
	for k := range words {
		if strings.TrimSpace(k) != "" {
			keys = append(keys, regexp.QuoteMeta(k))
		}
	}
	if len(keys) == 0 {
		return text
	}
	slices.SortFunc(keys, func(a, b string) int { return len(b) - len(a) }) // the longest first
	lower := map[string]string{}
	for k, v := range words {
		lower[strings.ToLower(k)] = v
	}
	re := regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])(` + strings.Join(keys, "|") + `)($|[^\p{L}\p{N}])`)
	for range 2 { // neighbours share the character between them
		text = re.ReplaceAllStringFunc(text, func(m string) string {
			g := re.FindStringSubmatch(m)
			return g[1] + "\x00" + lower[strings.ToLower(g[2])] + "\x00" + g[3]
		})
	}
	return strings.ReplaceAll(text, "\x00", "")
}

// Speak generates footage and adds it to the project.
func (e *Engine) Speak(ctx context.Context, r SpeakRequest, report func(render.Progress)) (*SpeakResult, error) {
	p, err := e.PlanSpeech(ctx, r)
	if err != nil {
		return nil, err
	}
	return e.speak(ctx, p, report)
}

type storedSpeech struct {
	File  string          `json:"file"`
	Model string          `json:"model"`
	Words []provider.Word `json:"words"`
}

// synthesize returns a stored recording of the same text and voice if there is one,
// so that a paid request is not repeated when a later step fails.
func (e *Engine) synthesize(ctx context.Context, p *SpeechPlan, dir string, settings map[string]string) (*provider.Recording, error) {
	index := cacheFile(p.store, "speech", p.Speech.ID, settings, p.text)
	var old storedSpeech
	if !p.req.Force && readCache(index, &old) {
		if path := filepath.Join(filepath.Dir(index), filepath.Base(old.File)); old.File != "" {
			if _, err := os.Stat(path); err == nil {
				return &provider.Recording{Path: path, Model: old.Model, Words: old.Words}, nil
			}
		}
	}
	t := p.text
	t.Dir = dir
	rec, err := p.Speech.Provider.(provider.Speaker).Speak(ctx, t)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(rec.Path)
	if err != nil {
		return nil, err
	}
	kept := strings.TrimSuffix(index, ".json") + filepath.Ext(rec.Path)
	if err := project.WriteAtomic(kept, data); err != nil {
		return nil, err
	}
	rec.Path = kept
	return rec, writeCache(index, storedSpeech{filepath.Base(kept), rec.Model, rec.Words})
}

func (e *Engine) speak(ctx context.Context, p *SpeechPlan, report func(render.Progress)) (*SpeakResult, error) {
	if p.Existing != "" {
		pr, s, err := e.Load(p.req.Project)
		if err != nil {
			return nil, err
		}
		a, err := findAsset(pr, p.Existing)
		if err != nil {
			return nil, err
		}
		_, rev, err := s.History()
		return &SpeakResult{Asset: a, Path: p.Output, Cached: true, Revision: rev}, err
	}
	if report == nil {
		report = func(render.Progress) {}
	}
	if err := os.MkdirAll(p.store.StateDir(), 0o755); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(p.store.StateDir(), "speak-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	an := p.Animation.Provider.(provider.Animator)
	spec := an.Spec()
	gen := &project.Generated{Kind: "talking", Key: p.key, Provider: spec.ID, Model: an.Model(), Seed: p.req.Seed, Emotion: p.req.Emotion, Deterministic: spec.Deterministic,
		Actor:    &project.ActorRef{ID: p.view.ID, Name: p.view.Name, Version: p.view.Actor.Version, Picture: p.ref.SHA256},
		Likeness: p.view.Rights.Likeness, Restrictions: p.view.Rights.Restrictions, Attribution: p.view.Rights.Attribution}

	var words []provider.Word
	if p.Speech != nil {
		report(render.Progress{Stage: "speech"})
		reg, err := e.providers()
		if err != nil {
			return nil, err
		}
		c, err := reg.Config()
		if err != nil {
			return nil, err
		}
		rec, err := e.synthesize(ctx, p, dir, c.Settings[p.Speech.ID])
		if err != nil {
			return nil, err
		}
		if p.info, _, err = media.Probe(ctx, e.Tools, rec.Path); err != nil {
			return nil, err
		}
		if p.info.Audio == nil {
			return nil, errs.New(errs.Media, "speech synthesis wrote a file without sound")
		}
		if p.audioID, err = hashFile(rec.Path); err != nil {
			return nil, err
		}
		p.audio, words = rec.Path, rec.Words
		gen.Deterministic = gen.Deterministic && p.Speech.Provider.Spec().Deterministic
		gen.Speech = &project.SpeechOrigin{Provider: p.Speech.ID, Model: rec.Model, Voice: p.text.Voice, Text: strings.TrimSpace(p.req.Text)}
		if p.Speech.Provider.Spec().Paid {
			gen.Speech.Characters = p.Characters
		}
	}
	gen.Audio = p.audioID

	// One recording for the footage and one in the form that models expect, with the
	// same length.
	var from []string
	if p.info.Origin != nil {
		from = []string{"-ss", p.info.Origin.FloatString(6)}
	}
	voice, driver := filepath.Join(dir, "voice.wav"), filepath.Join(dir, "driver.wav")
	args := append(append([]string{"-y"}, ffmpeg.Base("error")...), ffmpeg.Input(p.audio, from...)...)
	stream := "0:" + strconv.Itoa(p.info.Audio.Index)
	args = append(args, "-map", stream, "-af", "aresample=48000:async=1:first_pts=0", "-t", strconv.Itoa(maxSpeechSeconds+1), "-c:a", "pcm_s16le", "file:"+voice)
	if err := ffmpeg.Exec(ctx, e.Tools.FFmpeg, args, nil, nil); err != nil {
		return nil, err
	}
	args = append(append([]string{"-y"}, ffmpeg.Base("error")...), ffmpeg.Input(voice)...)
	args = append(args, "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", "-fflags", "+bitexact", "file:"+driver)
	if err := ffmpeg.Exec(ctx, e.Tools.FFmpeg, args, nil, nil); err != nil {
		return nil, err
	}
	pcm, err := os.ReadFile(driver)
	if err != nil {
		return nil, err
	}
	samples, peak := provider.Level(pcm)
	if samples < 16000/5 || samples > maxSpeechSeconds*16000 {
		return nil, errs.New(errs.Validation, "the recording lasts %.1f s; it must have 0.2 s to %d minutes", float64(samples)/16000, maxSpeechSeconds/60)
	}
	if peak < 0.003 {
		return nil, errs.New(errs.Validation, "the recording is silent")
	}
	frames := (samples*spec.FrameRate + 15999) / 16000

	req := provider.AnimationRequest{Poses: map[string]string{}, Audio: driver, Frames: frames, Width: p.Width, Height: p.Height, Seed: p.req.Seed, Emotion: p.req.Emotion, Dir: dir}
	if req.Image, err = e.still(p, p.ref, dir); err != nil {
		return nil, err
	}
	for role, x := range p.poses {
		if req.Poses[role], err = e.still(p, x, dir); err != nil {
			return nil, err
		}
	}
	tmp := filepath.Join(dir, "footage.mp4")
	if err := e.film(ctx, an, req, voice, tmp, gen, report); err != nil {
		return nil, err
	}
	info, typ, err := media.Probe(ctx, e.Tools, tmp)
	if err != nil {
		return nil, err
	}
	want := float64(frames) / float64(spec.FrameRate)
	got := 0.0
	if info.Duration != nil {
		got, _ = info.Duration.Rat().Float64()
	}
	if typ != project.Video || info.Audio == nil || info.Video.Width != p.Width || info.Video.Height != p.Height || math.Abs(got-want) > 0.1 {
		return nil, errs.New(errs.Media, "the generated footage is not complete: %.2f s instead of %.2f s", got, want)
	}
	gen.Created = time.Now().UTC().Format(time.RFC3339)
	return e.keep(ctx, p, tmp, gen, words)
}

// still prepares a picture for animation: scaled, and without transparency.
func (e *Engine) still(p *SpeechPlan, r *actor.Reference, dir string) (string, error) {
	path, err := p.view.library.File(p.view.Actor, r)
	if err != nil {
		return "", err
	}
	pic, err := actor.Load(path)
	if err != nil {
		return "", err
	}
	out := image.NewRGBA(image.Rect(0, 0, p.Width, p.Height))
	draw.Draw(out, out.Rect, image.NewUniform(p.bg), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Rect, pic.Image, pic.Image.Bounds(), draw.Over, nil)
	var b bytes.Buffer
	if err := png.Encode(&b, out); err != nil {
		return "", err
	}
	path = filepath.Join(dir, r.ID+".png")
	return path, os.WriteFile(path, b.Bytes(), 0o600)
}

// watcher passes frames on and notices whether the picture ever changes.
type watcher struct {
	w          io.Writer
	size, n    int64
	crc, first uint32
	moved      bool
}

func (w *watcher) Write(b []byte) (int, error) {
	total := 0
	for len(b) > 0 {
		k := min(int64(len(b)), w.size-w.n%w.size)
		m, err := w.w.Write(b[:k])
		w.crc = crc32.Update(w.crc, crc32.IEEETable, b[:m])
		w.n += int64(m)
		total += m
		if err != nil {
			return total, err
		}
		if w.n%w.size == 0 {
			if w.n == w.size {
				w.first = w.crc
			}
			w.moved = w.moved || w.crc != w.first
			w.crc = 0
		}
		b = b[k:]
	}
	return total, nil
}

// film runs the animation and encodes its frames together with the voice.
func (e *Engine) film(ctx context.Context, an provider.Animator, r provider.AnimationRequest, voice, out string, gen *project.Generated, report func(render.Progress)) error {
	fps := strconv.Itoa(an.Spec().FrameRate)
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer pr.Close()
	inner, cancel := context.WithCancel(ctx)
	defer cancel()
	w := &watcher{w: pw, size: int64(r.Width * r.Height * 3)}
	done := make(chan error, 1)
	go func() {
		err := an.Animate(inner, r, w, func(n int) {
			report(render.Progress{Stage: "animate", Frame: int64(n), Frames: int64(r.Frames), Percent: math.Round(1000*float64(n)/float64(r.Frames)) / 10})
		})
		pw.Close()
		done <- err
	}()
	// The sound ends within the last frame. The default search of the AAC encoder never
	// ended for a pure tone at this bitrate with FFmpeg 9.1; the fast one has no such loop.
	args := append([]string{"-y"}, ffmpeg.Base("error")...)
	args = append(args, "-f", "rawvideo", "-pixel_format", "rgb24", "-video_size", fmt.Sprintf("%dx%d", r.Width, r.Height), "-framerate", fps, "-i", "pipe:0")
	args = append(args, ffmpeg.Input(voice)...)
	args = append(args, "-map", "0:v", "-map", "1:a", "-vf", "scale=out_color_matrix=bt709:out_range=tv,format=yuv420p",
		"-c:v", "libx264", "-preset", "medium", "-crf", "16", "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv",
		"-c:a", "aac", "-b:a", "192k", "-aac_coder", "fast", "-movflags", "+faststart",
		"-metadata", "comment=Synthetic media: "+gen.Actor.Name+", generated with "+an.Spec().Name+" in Montago", "file:"+out)
	ferr := e.Tools.RunProgress(ctx, r.Dir, args, pr, nil)
	if ferr != nil {
		cancel()
	}
	pr.Close()
	err = <-done
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if ferr != nil && (err == nil || errs.From(err).Code == errs.Canceled) {
		return ferr
	}
	if err != nil {
		return err
	}
	if w.n != w.size*int64(r.Frames) {
		return errs.New(errs.Media, "%s made %d of %d frames", an.Spec().Name, w.n/w.size, r.Frames)
	}
	if !w.moved {
		return errs.New(errs.Media, "%s made a picture that does not move", an.Spec().Name)
	}
	return nil
}

// keep moves complete footage into place and adds it to the project. If that fails,
// neither the file nor the asset remains.
func (e *Engine) keep(ctx context.Context, p *SpeechPlan, tmp string, gen *project.Generated, words []provider.Word) (*SpeakResult, error) {
	if err := vacant(p.Output, p.req.Overwrite || p.req.Output == ""); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(p.Output), 0o755); err != nil {
		return nil, err
	}
	// What is replaced comes back if the project cannot be saved.
	old := p.Output + ".old"
	if os.Rename(p.Output, old) != nil {
		old = ""
	}
	undo := func() {
		os.Remove(p.Output)
		if old != "" {
			os.Rename(old, p.Output)
		}
	}
	if err := os.Rename(tmp, p.Output); err != nil {
		// The output may be on another disk.
		part := p.Output + ".part"
		err := copyFile(tmp, part)
		if err == nil {
			err = os.Rename(part, p.Output)
		}
		if err != nil {
			os.Remove(part)
			undo()
			return nil, err
		}
	}
	res := &SpeakResult{Path: p.Output, Words: len(words)}
	var err error
	res.Revision, err = p.store.Update("avatar_speak", true, func(pr *project.Project) error {
		ed := &edit{Editor: timeline.Editor{P: pr}, ctx: ctx, eng: e, store: p.store}
		as := &project.Asset{}
		if err := ed.probeAsset(as, p.Output); err != nil {
			return err
		}
		as.Generated = gen
		if i := slices.IndexFunc(pr.Assets, func(x *project.Asset) bool { return x.Path == as.Path }); i >= 0 {
			as.ID, as.Name = pr.Assets[i].ID, pr.Assets[i].Name // replaced, as asked
			pr.Assets[i] = as
		} else {
			as.ID = pr.NewID("asset", nil)
			pr.Assets = append(pr.Assets, as)
		}
		res.Asset = as
		return nil
	})
	if err != nil {
		undo()
		return nil, err
	}
	if old != "" {
		os.Remove(old)
	}
	if len(words) > 0 {
		key, err := contentKey(p.Output)
		if err != nil {
			return nil, err
		}
		t := &storedTranscript{Transcript: speech.Transcript{Engine: gen.Speech.Provider, Model: gen.Speech.Model, Language: p.text.Language, Segments: phrases(words)}}
		if err := writeCache(cacheFile(p.store, "transcripts", key), t); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// phrases divides words after the ends of sentences.
func phrases(words []provider.Word) []speech.Segment {
	out := []speech.Segment{{}}
	for _, w := range words {
		s := &out[len(out)-1]
		s.Words = append(s.Words, speech.Word{Text: w.Text, Start: w.Start, End: w.End, Confidence: 1})
		if strings.ContainsAny(w.Text[len(w.Text)-1:], ".!?") {
			out = append(out, speech.Segment{})
		}
	}
	if len(out[len(out)-1].Words) == 0 {
		out = out[:len(out)-1]
	}
	return out
}
