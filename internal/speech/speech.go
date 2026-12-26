// Package speech turns recordings into timed words with a locally installed
// speech recognizer. It never downloads models or sends audio anywhere.
package speech

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
)

// Word times are seconds from the start of the recording.
type Word struct {
	Text       string  `json:"text"`
	Start      float64 `json:"start"`
	End        float64 `json:"end"`
	Confidence float64 `json:"confidence"` // 0..1
}

// Segment is a phrase or sentence, as divided by the recognizer.
type Segment struct {
	Words []Word `json:"words"`
}

type Transcript struct {
	Engine   string    `json:"engine"`
	Model    string    `json:"model"`
	Language string    `json:"language"`
	Segments []Segment `json:"segments"`
}

type Options struct {
	Model    string // empty picks an installed one
	Language string // empty detects it
}

// Whisper runs the command of the openai-whisper Python package.
type Whisper struct {
	Bin    string
	Models string // directory with model files
}

// Find uses MONTAGO_WHISPER and MONTAGO_WHISPER_MODELS, then whisper on PATH and
// Whisper's own model directory.
func Find() Whisper {
	w := Whisper{os.Getenv("MONTAGO_WHISPER"), os.Getenv("MONTAGO_WHISPER_MODELS")}
	if w.Bin == "" {
		w.Bin = "whisper"
	}
	if w.Models == "" {
		cache := os.Getenv("XDG_CACHE_HOME")
		if home, err := os.UserHomeDir(); cache == "" && err == nil {
			cache = filepath.Join(home, ".cache")
		}
		w.Models = filepath.Join(cache, "whisper")
	}
	return w
}

// models in order of preference when none is asked for: small is accurate enough
// for most speech and runs faster than real time on ordinary processors.
var models = []struct{ name, file string }{
	{"small", "small"}, {"medium", "medium"}, {"turbo", "large-v3-turbo"}, {"base", "base"}, {"tiny", "tiny"},
	{"small.en", "small.en"}, {"medium.en", "medium.en"}, {"base.en", "base.en"}, {"tiny.en", "tiny.en"},
	{"large-v3", "large-v3"}, {"large-v2", "large-v2"}, {"large-v1", "large-v1"},
}

// Installed lists the models that can be used without a download.
func (w Whisper) Installed() []string {
	out := []string{}
	for _, m := range models {
		if st, err := os.Stat(filepath.Join(w.Models, m.file+".pt")); err == nil && st.Mode().IsRegular() {
			out = append(out, m.name)
		}
	}
	return out
}

// Available reports whether the command exists.
func (w Whisper) Available() bool { _, err := exec.LookPath(w.Bin); return err == nil }

var languageRE = regexp.MustCompile(`^[a-z]{2,3}$`)

// Check resolves the options, failing early if recognition cannot run.
func (w Whisper) Check(o Options) (Options, error) {
	if o.Language != "" && !languageRE.MatchString(o.Language) {
		return o, errs.New(errs.Usage, "invalid language %q", o.Language).WithHint("use a code such as en, it or pt")
	}
	if !w.Available() {
		return o, errs.New(errs.Unsupported, "speech recognition needs the whisper command, which was not found").
			WithHint("the user can install the openai-whisper Python package, or set MONTAGO_WHISPER; without it, import subtitles with caption import")
	}
	have := w.Installed()
	if o.Model == "" && len(have) > 0 {
		o.Model = have[0]
	}
	for _, m := range have {
		if m == o.Model {
			return o, nil
		}
	}
	known := []string{}
	for _, m := range models {
		known = append(known, m.name)
		if o.Model == m.name {
			return o, errs.New(errs.Unsupported, "speech model %s is not installed in %s", o.Model, w.Models).
				WithHint("installed: %s. Montago does not download models", list(have))
		}
	}
	if o.Model == "" {
		return o, errs.New(errs.Unsupported, "no speech model is installed in %s", w.Models).
			WithHint("Montago does not download models; the user can run whisper once with --model small, or set MONTAGO_WHISPER_MODELS")
	}
	return o, errs.New(errs.Usage, "unknown speech model %q", o.Model).WithHint("use one of %s", strings.Join(known, ", "))
}

func list(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}

// Transcribe recognizes a WAV file, using dir for temporary files. The options
// must have passed Check.
func (w Whisper) Transcribe(ctx context.Context, wav, dir string, o Options) (*Transcript, error) {
	args := []string{wav, "--model", o.Model, "--model_dir", w.Models, "--output_format", "json", "--output_dir", dir,
		"--word_timestamps", "True", "--verbose", "False"}
	if o.Language != "" {
		args = append(args, "--language", o.Language)
	}
	fail := func(err error) error {
		e := errs.New(errs.Media, "speech recognition failed")
		e.Details = errs.From(err).Details
		return e
	}
	var out, log strings.Builder
	if err := ffmpeg.Exec(ctx, w.Bin, args, &out, &log); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, fail(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, strings.TrimSuffix(filepath.Base(wav), filepath.Ext(wav))+".json"))
	if err != nil { // Whisper exits with 0 after skipping a file it could not process
		lines := strings.Split(strings.TrimSpace(out.String()+"\n"+log.String()), "\n")
		return nil, fail(&errs.Error{Details: lines[max(0, len(lines)-8):]})
	}
	t, err := parse(data)
	if err != nil {
		return nil, err
	}
	t.Model = o.Model
	return t, nil
}

func parse(data []byte) (*Transcript, error) {
	var in struct {
		Language string
		Segments []struct {
			Words []struct {
				Word                    string
				Start, End, Probability float64
			}
		}
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, errs.New(errs.Media, "unexpected output from whisper: %s", err)
	}
	t := &Transcript{Engine: "whisper", Language: in.Language, Segments: []Segment{}}
	ms := func(x float64) float64 { return math.Round(x*1000) / 1000 }
	for _, s := range in.Segments {
		seg := Segment{}
		for _, w := range s.Words {
			if text := strings.TrimSpace(w.Word); text != "" && w.Start >= 0 {
				seg.Words = append(seg.Words, Word{text, ms(w.Start), ms(max(w.Start, w.End)), ms(w.Probability)})
			}
		}
		if len(seg.Words) > 0 {
			t.Segments = append(t.Segments, seg)
		}
	}
	return t, nil
}
