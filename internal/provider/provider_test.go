package provider

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// The test binary plays the programs that providers run.
func TestMain(m *testing.M) {
	switch mode := os.Getenv("MONTAGO_FAKE"); {
	case mode == "":
		os.Exit(m.Run())
	case mode == "speech":
		text, _ := io.ReadAll(os.Stdin)
		os.WriteFile(os.Args[2], append(bytes.Repeat([]byte("."), 200), text...), 0o644)
	default: // Ditto's worker
		var r struct {
			Image string
			Seed  int
		}
		if json.NewDecoder(os.Stdin).Decode(&r) != nil || filepath.Base(os.Args[1]) != "ditto_worker.py" {
			os.Exit(2)
		}
		switch mode {
		case "no_face":
			os.Stderr.WriteString("bar: 1it\r{\"montago\": {\"error\": \"no_face\"}}\n")
			os.Exit(3)
		case "crash":
			os.Stderr.WriteString("Traceback\nRuntimeError: out of memory\n")
			os.Exit(1)
		case "hang":
			time.Sleep(time.Minute)
		}
		for i := range 3 {
			os.Stdout.Write(bytes.Repeat([]byte{byte(i)}, 12))
			os.Stderr.WriteString("writer: 1it [00:00]{\"montago\": {\"frame\": " + string(rune('1'+i)) + "}}\n")
		}
	}
}

func code(t *testing.T, err error, want errs.Code) {
	t.Helper()
	if err == nil || errs.From(err).Code != want {
		t.Errorf("got %v, want %s", err, want)
	}
}

func fakeDitto(t *testing.T, mode string) Provider {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	d := newDitto(map[string]string{"python": bin, "code": dir, "models": dir}).(ditto)
	for _, f := range []string{"stream_pipeline_offline.py", "ditto_cfg/v0.4_hubert_cfg_pytorch.pkl", "ditto_pytorch/aux_models/face_landmarker.task",
		"ditto_pytorch/aux_models/hubert_streaming_fix_kv.onnx", "ditto_pytorch/aux_models/landmark203.onnx", "ditto_pytorch/models/appearance_extractor.pth",
		"ditto_pytorch/models/decoder.pth", "ditto_pytorch/models/lmdm_v0.4_hubert.pth", "ditto_pytorch/models/motion_extractor.pth",
		"ditto_pytorch/models/stitch_network.pth", "ditto_pytorch/models/warp_network.pth"} {
		if s := d.Status(); s.Ready {
			t.Fatalf("ready without %s", f)
		}
		p := filepath.Join(dir, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	if s := d.Status(); !s.Ready {
		t.Fatalf("%+v", s)
	}
	t.Setenv("MONTAGO_FAKE", mode)
	return d
}

func TestDitto(t *testing.T) {
	run := func(mode string, ctx context.Context) (string, []int, error) {
		var out bytes.Buffer
		var seen []int
		err := fakeDitto(t, mode).(Animator).Animate(ctx, AnimationRequest{Dir: t.TempDir()}, &out, func(n int) { seen = append(seen, n) })
		return out.String(), seen, err
	}
	out, seen, err := run("ok", context.Background())
	if err != nil || len(out) != 36 || len(seen) != 3 || seen[2] != 3 {
		t.Errorf("%d bytes, %v, %v", len(out), seen, err)
	}
	_, _, err = run("no_face", context.Background())
	code(t, err, errs.Validation)
	_, _, err = run("crash", context.Background())
	code(t, err, errs.Media)
	if !strings.Contains(strings.Join(errs.From(err).Details, "\n"), "out of memory") {
		t.Errorf("the reason is missing: %+v", errs.From(err))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, err = run("hang", ctx)
	code(t, err, errs.Canceled)
	if time.Since(start) > 20*time.Second {
		t.Error("the worker was not stopped")
	}
}

func TestSpeechCommand(t *testing.T) {
	bin, _ := os.Executable()
	set := func(args ...string) command {
		b, _ := json.Marshal(append([]string{bin}, args...))
		return newCommand(map[string]string{"command": string(b)}).(command)
	}
	for _, c := range []Provider{newCommand(nil), newCommand(map[string]string{"command": "piper -f x"}), set("no-output")} {
		if c.Status().Ready {
			t.Errorf("%+v is ready", c)
		}
	}
	c := set("{voice}", "{output}")
	code(t, c.Check(SpeechRequest{}), errs.Usage)
	code(t, c.Check(SpeechRequest{Voice: "--evil"}), errs.Usage)
	t.Setenv("MONTAGO_FAKE", "speech")
	r, err := c.Speak(context.Background(), SpeechRequest{Text: "hello; $(rm)", Voice: "v", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(r.Path); !strings.HasSuffix(string(b), "hello; $(rm)") {
		t.Errorf("%q", b)
	}
}

func TestElevenLabs(t *testing.T) {
	const voice = "21m00Tcm4TlvDq8ikWAM"
	status := 200
	var got map[string]any
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/text-to-speech/"+voice+"/with-timestamps" || r.Header.Get("xi-api-key") != "secret" || r.Method != "POST" {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
		// In the form of the example in the API reference.
		json.NewEncoder(w).Encode(map[string]any{"audio_base64": bytes.Repeat([]byte("ab"), 100), "alignment": map[string]any{
			"characters": strings.Split("Hi you.", ""), "character_start_times_seconds": []float64{0, .1, .2, .3, .4, .5, .6},
			"character_end_times_seconds": []float64{.1, .2, .3, .4, .5, .6, .7}}})
	}))
	defer srv.Close()
	e := ElevenLabs{Base: srv.URL, Model: "eleven_multilingual_v2", Key: func() string { return "secret" }}
	code(t, e.Check(SpeechRequest{Voice: "../user"}), errs.Usage)
	code(t, e.Check(SpeechRequest{Voice: voice, Settings: map[string]float64{"rate": 1}}), errs.Usage)
	r, err := e.Speak(context.Background(), SpeechRequest{Text: "Hi you.", Voice: voice, Settings: map[string]float64{"stability": .4, "use_speaker_boost": 1}, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Words) != 2 || r.Words[1] != (Word{"you.", .3, .7}) || r.Model != "eleven_multilingual_v2" {
		t.Errorf("%+v", r)
	}
	if s := got["voice_settings"].(map[string]any); got["text"] != "Hi you." || s["use_speaker_boost"] != true || s["stability"] != .4 {
		t.Errorf("%v", got)
	}
	status, calls = 500, 0
	_, err = e.Speak(context.Background(), SpeechRequest{Text: "x", Voice: voice, Dir: t.TempDir()})
	code(t, err, errs.Media)
	if calls != 1 {
		t.Errorf("a request that may be charged was sent %d times", calls)
	}
	e.Key = func() string { return "" }
	if e.Status().Ready {
		t.Error("ready without a key")
	}
}

type fake struct{ s Spec }

func (f fake) Spec() Spec                                               { return f.s }
func (f fake) Status() Status                                           { return Status{Ready: f.s.Docs != "broken", Problem: "broken"} }
func (f fake) Check(SpeechRequest) error                                { return nil }
func (f fake) Speak(context.Context, SpeechRequest) (*Recording, error) { return nil, nil }

func TestChoose(t *testing.T) {
	r := &Registry{file: configFile(t.TempDir())}
	mk := func(id string, cloud bool, docs string) Provider {
		return fake{Spec{ID: id, Name: id, Capability: Speech, Cloud: cloud, Docs: docs}}
	}
	any := func(Provider) error { return nil }
	r.providers = []Provider{mk("a", false, ""), mk("off", false, "broken"), mk("cloud", true, "")}
	c, err := r.Choose(Speech, nil, any)
	if err != nil || c.ID != "a" {
		t.Fatalf("%+v %v", c, err)
	}
	// Naming an external service is not a permission.
	_, err = r.Choose(Speech, []Preference{{"request", "cloud"}}, any)
	code(t, err, errs.Forbidden)
	if _, err := r.Allow("cloud", true, 0); err != nil {
		t.Fatal(err)
	}
	if c, err := r.Choose(Speech, []Preference{{"request", ""}, {"actor", "cloud"}, {"project", "a"}}, any); err != nil || c.ID != "cloud" || c.Reason != "chosen by the actor" {
		t.Errorf("%+v %v", c, err)
	}
	// A permission is not a choice, and a broken choice has no replacement.
	if c, err := r.Choose(Speech, nil, any); err != nil || c.ID != "a" {
		t.Errorf("%+v %v", c, err)
	}
	_, err = r.Choose(Speech, []Preference{{"project", "off"}}, any)
	code(t, err, errs.Unsupported)

	r.providers = append(r.providers, mk("b", false, ""))
	_, err = r.Choose(Speech, nil, any)
	code(t, err, errs.Conflict)
	if d := errs.From(err).Details; len(d) != 4 {
		t.Errorf("%v", d)
	}
	if _, err := r.Prefer(Speech, "b"); err != nil {
		t.Fatal(err)
	}
	if c, err := r.Choose(Speech, nil, any); err != nil || c.ID != "b" || c.Reason != "chosen by the user" {
		t.Errorf("%+v %v", c, err)
	}
	_, err = r.Prefer("dancing", "b")
	code(t, err, errs.Usage)
	_, err = r.Prefer(Talking, "b")
	code(t, err, errs.Usage)
	_, err = r.Allow("a", true, 0)
	code(t, err, errs.Usage)
	_, err = r.Configure("a", map[string]string{"api_key": "x"})
	code(t, err, errs.Usage)
}

func TestSay(t *testing.T) {
	s := newSay(nil).(say)
	if runtime.GOOS != "darwin" {
		if s.Status().Ready {
			t.Error("ready without macOS")
		}
		return
	}
	code(t, s.Check(SpeechRequest{Voice: "No Such Voice"}), errs.NotFound)
	code(t, s.Check(SpeechRequest{Settings: map[string]float64{"rate": 9}}), errs.Usage)
	r, err := s.Speak(context.Background(), SpeechRequest{Text: "-v is not an option here", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(r.Path)
	if n, peak := Level(b); n < 10000 || peak < 0.01 {
		t.Skipf("no usable system voice: %d samples, peak %.3f", n, peak) // as on some CI machines
	}
}

func TestLoudness(t *testing.T) {
	b := []byte("RIFF\x00\x00\x00\x00WAVEdata")
	b = binary.LittleEndian.AppendUint32(b, 640*2*4)
	for i := range 640 * 4 {
		v := 0
		if i/640 == 2 {
			v = 8000 - i%2*16000
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(v)))
	}
	path := filepath.Join(t.TempDir(), "a.wav")
	os.WriteFile(path, b, 0o644)
	l, err := loudness(path, 5)
	if err != nil || l[0] != 0 || l[1] != 0 || l[2] != 1 || l[3] != 0 || l[4] != 0 {
		t.Errorf("%v %v", l, err)
	}
}
