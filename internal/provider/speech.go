package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// run executes a local program with text on its standard input.
func run(ctx context.Context, bin string, args []string, in io.Reader, out io.Writer) error {
	c := exec.CommandContext(ctx, bin, args...)
	c.Stdin, c.Stdout = in, out
	var log tail
	c.Stderr = &log
	c.WaitDelay = 5 * time.Second
	if err := c.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e := errs.New(errs.Media, "%s failed: %s", filepath.Base(bin), err)
		e.Details = log.lines()
		return e
	}
	return nil
}

// tail keeps the end of a program's messages.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 8192 {
		t.b = append([]byte{}, t.b[len(t.b)-4096:]...)
	}
	return len(p), nil
}

func (t *tail) lines() []string {
	l := strings.FieldsFunc(string(t.b), func(r rune) bool { return r == '\n' || r == '\r' })
	return l[max(0, len(l)-8):]
}

func onlySettings(id string, s map[string]float64, known ...string) error {
	for k := range s {
		ok := false
		for _, n := range known {
			ok = ok || n == k
		}
		if !ok {
			return errs.New(errs.Usage, "provider %s has no voice setting %q", id, k).WithHint("it has: %s", strings.Join(append(known, ""), " "))
		}
	}
	return nil
}

func recorded(path, model string) (*Recording, error) {
	if st, err := os.Stat(path); err != nil || st.Size() < 100 {
		return nil, errs.New(errs.Media, "speech synthesis wrote no recording")
	}
	return &Recording{Path: path, Model: model}, nil
}

// say uses the voices of macOS.
type say struct{ bin string }

func newSay(map[string]string) Provider { return say{"/usr/bin/say"} }

func (say) Spec() Spec {
	return Spec{ID: "say", Name: "macOS voices", Capability: Speech, Description: "The system voices of macOS. Works at once and offline; sounds synthetic.",
		Deterministic: true, Inputs: []string{"text"}, Controls: []string{"voice: a name listed by say -v '?'", "setting rate: words per minute"},
		Hardware: "any Mac", License: "Apple's macOS license has limited system voices to personal, non-commercial use; read the one of your version"}
}

func (s say) Status() Status {
	if runtime.GOOS != "darwin" {
		return Status{Problem: "it exists only on macOS", Hint: "use speech-command with a local program such as Piper"}
	}
	if _, err := exec.LookPath(s.bin); err != nil {
		return Status{Problem: "the say command was not found"}
	}
	return Status{Ready: true}
}

func (s say) Check(r SpeechRequest) error {
	if err := onlySettings("say", r.Settings, "rate"); err != nil {
		return err
	}
	if v, ok := r.Settings["rate"]; ok && (v < 50 || v > 500) {
		return errs.New(errs.Usage, "the rate must be 50 to 500 words per minute")
	}
	if r.Voice == "" {
		return nil
	}
	var out bytes.Buffer
	if err := run(context.Background(), s.bin, []string{"-v", "?"}, nil, &out); err != nil {
		return err
	}
	for l := range strings.Lines(out.String()) {
		name, _, _ := strings.Cut(l, "#")
		if m := voiceLine.FindStringSubmatch(strings.TrimSpace(name)); m != nil && strings.EqualFold(m[1], r.Voice) {
			return nil
		}
	}
	// say itself would silently use another voice.
	return errs.New(errs.NotFound, "macOS has no voice %q", r.Voice).WithHint("say -v '?' lists the installed voices")
}

var voiceLine = regexp.MustCompile(`^(.*?)\s+[a-z]{2,3}[_-]\S+$`)

func (s say) Speak(ctx context.Context, r SpeechRequest) (*Recording, error) {
	out := filepath.Join(r.Dir, "say.wav")
	args := []string{"-o", out, "--file-format=WAVE", "--data-format=LEI16@22050", "-f", "-"}
	if r.Voice != "" {
		args = append(args, "-v", r.Voice)
	}
	if v := r.Settings["rate"]; v > 0 {
		args = append(args, "-r", strconv.Itoa(int(v)))
	}
	if err := run(ctx, s.bin, args, strings.NewReader(r.Text), nil); err != nil {
		return nil, err
	}
	return recorded(out, "")
}

// command runs any local program that turns text into a sound file.
type command struct {
	raw  string
	args []string
}

func newCommand(set map[string]string) Provider {
	c := command{raw: set["command"]}
	json.Unmarshal([]byte(c.raw), &c.args)
	return c
}

func (command) Spec() Spec {
	return Spec{ID: "speech-command", Name: "Local speech program", Capability: Speech,
		Description: "A program on this computer chosen by the user, such as Piper, Kokoro or eSpeak. It gets the text on standard input.",
		Inputs:      []string{"text"}, Controls: []string{"voice", "language"}, Hardware: "depends on the program", License: "depends on the program and its voices",
		Settings: map[string]string{"command": `the program and its arguments as a JSON list, such as ["piper","-m","en.onnx","-f","{output}"]. {output} is the file to write; {voice} and {language} are those of the actor`}}
}

func (c command) Status() Status {
	if c.raw == "" {
		return Status{Problem: "no program is configured", Hint: "the user can set one with: montago provider configure speech-command command='[\"piper\",\"-m\",\"voice.onnx\",\"-f\",\"{output}\"]'"}
	}
	if len(c.args) == 0 || !strings.Contains(strings.Join(c.args[1:], "\n"), "{output}") {
		return Status{Problem: "its command must be a JSON list with the program and an argument containing {output}"}
	}
	if _, err := exec.LookPath(c.args[0]); err != nil {
		return Status{Problem: "the program " + c.args[0] + " was not found"}
	}
	return Status{Ready: true}
}

func (c command) Check(r SpeechRequest) error {
	for _, v := range []struct{ name, value string }{{"voice", r.Voice}, {"language", r.Language}} {
		if strings.Contains(c.raw, "{"+v.name+"}") && v.value == "" {
			return errs.New(errs.Usage, "the configured speech program needs a %s", v.name)
		}
		if strings.HasPrefix(v.value, "-") {
			return errs.New(errs.Usage, "invalid %s %q", v.name, v.value)
		}
	}
	return onlySettings("speech-command", r.Settings)
}

func (c command) Speak(ctx context.Context, r SpeechRequest) (*Recording, error) {
	out := filepath.Join(r.Dir, "speech.wav")
	fill := strings.NewReplacer("{output}", out, "{voice}", r.Voice, "{language}", r.Language)
	args := make([]string, len(c.args)-1)
	for i, a := range c.args[1:] {
		args[i] = fill.Replace(a)
	}
	if err := run(ctx, c.args[0], args, strings.NewReader(r.Text), nil); err != nil {
		return nil, err
	}
	return recorded(out, c.raw) // so that another command is not mistaken for this one
}

// ElevenLabs uses the documented text-to-speech API.
// https://elevenlabs.io/docs/api-reference/text-to-speech/convert-with-timestamps
type ElevenLabs struct {
	Base  string
	Model string
	Key   func() string
}

func newElevenLabs(set map[string]string) Provider {
	e := ElevenLabs{Base: "https://api.elevenlabs.io", Model: "eleven_multilingual_v2", Key: func() string { return os.Getenv("ELEVENLABS_API_KEY") }}
	if r := set["region"]; r != "" {
		e.Base = elevenRegions[r]
	}
	if m := set["model"]; m != "" {
		e.Model = m
	}
	return e
}

var elevenRegions = map[string]string{"us": "https://api.us.elevenlabs.io", "eu": "https://api.eu.residency.elevenlabs.io",
	"in": "https://api.in.residency.elevenlabs.io", "sg": "https://api.sg.residency.elevenlabs.io"}

func (ElevenLabs) Spec() Spec {
	return Spec{ID: "elevenlabs", Name: "ElevenLabs", Capability: Speech, Description: "Natural voices from a paid external service, with the time of every word.",
		Cloud: true, Paid: true, WordTimes: true, Inputs: []string{"text"},
		Controls: []string{"voice: a voice id of the user's account", "model", "language", "settings stability, similarity_boost, style, speed, use_speaker_boost (0 or 1)", "seed: best effort"},
		Hardware: "none; needs the network", License: "depends on the user's ElevenLabs plan", Docs: "https://elevenlabs.io/docs/api-reference/text-to-speech/convert-with-timestamps",
		Settings: map[string]string{"model": "default model id; eleven_multilingual_v2 if not set", "region": "us, eu, in or sg, for accounts with a fixed region"}}
}

func (e ElevenLabs) Status() Status {
	if e.Key() == "" {
		return Status{Problem: "no API key", Hint: "the user can set ELEVENLABS_API_KEY in the environment; Montago does not store keys"}
	}
	if e.Base == "" {
		return Status{Problem: "unknown region", Hint: "use us, eu, in or sg"}
	}
	return Status{Ready: true}
}

var elevenVoice = regexp.MustCompile(`^[A-Za-z0-9]{8,64}$`)

func (e ElevenLabs) Check(r SpeechRequest) error {
	if !elevenVoice.MatchString(r.Voice) {
		return errs.New(errs.Usage, "ElevenLabs needs a voice id, not %q", r.Voice).WithHint("copy the id of a voice from the user's ElevenLabs account")
	}
	return onlySettings("elevenlabs", r.Settings, "stability", "similarity_boost", "style", "speed", "use_speaker_boost")
}

func (e ElevenLabs) Speak(ctx context.Context, r SpeechRequest) (*Recording, error) {
	body := map[string]any{"text": r.Text, "model_id": e.Model, "seed": uint32(r.Seed)}
	if r.Model != "" {
		body["model_id"] = r.Model
	}
	if r.Language != "" {
		body["language_code"] = r.Language
	}
	if len(r.Settings) > 0 {
		s := map[string]any{}
		for k, v := range r.Settings {
			if s[k] = v; k == "use_speaker_boost" {
				s[k] = v != 0
			}
		}
		body["voice_settings"] = s
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", e.Base+"/v1/text-to-speech/"+url.PathEscape(r.Voice)+"/with-timestamps?output_format=mp3_44100_128", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("xi-api-key", e.Key())
	// Not repeated after a failure: the request may have been charged.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errs.New(errs.Media, "ElevenLabs could not be reached: %s", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 200<<20))
	if err != nil {
		return nil, errs.New(errs.Media, "the answer of ElevenLabs was cut off: %s", err)
	}
	if res.StatusCode != http.StatusOK {
		er := errs.New(errs.Media, "ElevenLabs refused the request: %s", res.Status)
		if res.StatusCode == http.StatusUnauthorized {
			er.Hint = "check ELEVENLABS_API_KEY and the permissions of the key"
		}
		er.Details = []string{string(data[:min(len(data), 500)])}
		return nil, er
	}
	var out struct {
		Audio     string `json:"audio_base64"`
		Alignment *struct {
			Characters []string  `json:"characters"`
			Starts     []float64 `json:"character_start_times_seconds"`
			Ends       []float64 `json:"character_end_times_seconds"`
		} `json:"alignment"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, errs.New(errs.Media, "unexpected answer from ElevenLabs: %s", err)
	}
	audio, err := base64.StdEncoding.DecodeString(out.Audio)
	if err != nil {
		return nil, errs.New(errs.Media, "unexpected answer from ElevenLabs: %s", err)
	}
	path := filepath.Join(r.Dir, "elevenlabs.mp3")
	if err := os.WriteFile(path, audio, 0o600); err != nil {
		return nil, err
	}
	rec, err := recorded(path, body["model_id"].(string))
	if a := out.Alignment; err == nil && a != nil && len(a.Starts) == len(a.Characters) && len(a.Ends) == len(a.Characters) {
		rec.Words = words(a.Characters, a.Starts, a.Ends)
	}
	return rec, err
}

// words joins timed characters.
func words(chars []string, starts, ends []float64) []Word {
	var out []Word
	open := false
	for i, c := range chars {
		if strings.TrimSpace(c) == "" {
			open = false
			continue
		}
		if !open {
			out = append(out, Word{Start: starts[i]})
			open = true
		}
		w := &out[len(out)-1]
		w.Text += c
		w.End = ends[i]
	}
	return out
}

// Characters counts text as paid services do.
func Characters(s string) int { return utf8.RuneCountInString(s) }
