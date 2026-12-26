package engine

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcisback/montago-headless-video-editor/internal/actor"
	"github.com/mcisback/montago-headless-video-editor/internal/actor/actortest"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/provider"
)

// speaker is a paid external service that answers with the test recording.
type speaker struct {
	calls *int
	last  *provider.SpeechRequest
}

func (speaker) Spec() provider.Spec {
	return provider.Spec{ID: "elevenlabs", Name: "Service", Capability: provider.Speech, Cloud: true, Paid: true}
}
func (speaker) Status() provider.Status            { return provider.Status{Ready: true} }
func (speaker) Check(provider.SpeechRequest) error { return nil }
func (s speaker) Speak(_ context.Context, r provider.SpeechRequest) (*provider.Recording, error) {
	*s.calls++
	*s.last = r
	path := filepath.Join(r.Dir, "x.wav")
	return &provider.Recording{Path: path, Model: "m1", Words: []provider.Word{{Text: "Hello.", Start: 0.4, End: 1.2}, {Text: "Bye", Start: 1.6, End: 2}}}, os.WriteFile(path, actortest.Voice(), 0o644)
}

func robot(t *testing.T) (*rig, *ActorView) {
	t.Helper()
	t.Setenv("MONTAGO_HOME", t.TempDir())
	r := newRig(t, "25")
	actortest.Files(t, r.dir)
	a, err := r.eng.AddActor(ActorAdd{Picture: PictureRequest{File: "robot.png"}, ActorChanges: ActorChanges{Name: "Robo", FaceType: "other", Likeness: "fictional", Restrictions: []string{"internal use"}}})
	if err != nil {
		t.Fatal(err)
	}
	if a, err = r.eng.AddReference(ActorQuery{Actor: a.ID}, PictureRequest{File: "robot_open.png", Role: "mouth_open"}, false); err != nil {
		t.Fatal(err)
	}
	return r, a
}

func wantCode(t *testing.T, err error, c errs.Code) {
	t.Helper()
	if err == nil || errs.From(err).Code != c {
		t.Errorf("got %v, want %s", err, c)
	}
}

func (r *rig) assets() int {
	p, _, err := r.eng.Load("")
	if err != nil {
		r.t.Fatal(err)
	}
	return len(p.Assets)
}

// The mouth must be open in exactly the frames in which the recording has sound.
func TestSpeakFollowsTheRecording(t *testing.T) {
	r, a := robot(t)
	ctx := context.Background()
	s, err := r.eng.Speak(ctx, SpeakRequest{Actor: "robo", Audio: "voice.wav", Background: "#00ff00"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pix, err := exec.Command("ffmpeg", "-v", "error", "-i", s.Path, "-f", "rawvideo", "-pix_fmt", "rgb24", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	const size = 256 * 256 * 3
	if len(pix) != size*50 {
		t.Fatalf("%d frames", len(pix)/size)
	}
	for i := range 50 {
		f := pix[i*size:]
		mid := (128*256 + 128) * 3
		if open := f[mid] > 128; open != actortest.Speaks(float64(i)/25) {
			t.Errorf("frame %d: open %v", i, open)
		}
		if f[0] > 40 || f[1] < 215 || f[2] > 40 {
			t.Fatalf("background %v", f[:3])
		}
	}
	g := s.Asset.Generated
	if g == nil || g.Actor.ID != a.ID || g.Actor.Version != 2 || g.Provider != "mouth-poses" || !g.Deterministic || g.Likeness != "fictional" || len(g.Restrictions) != 1 || len(g.Audio) != 64 {
		t.Fatalf("%+v", g)
	}
	if left, _ := filepath.Glob(filepath.Join(r.dir, ".montago", "montago", "speak-*")); len(left) > 0 {
		t.Errorf("temporary files remain: %v", left)
	}

	// The same request is not generated again, unless the footage was lost.
	again, err := r.eng.Speak(ctx, SpeakRequest{Actor: a.ID, Audio: "voice.wav", Background: "#00ff00"}, nil)
	if err != nil || !again.Cached || again.Asset.ID != s.Asset.ID || r.assets() != 1 {
		t.Fatalf("%+v %v", again, err)
	}
	os.Remove(s.Path)
	again, err = r.eng.Speak(ctx, SpeakRequest{Actor: a.ID, Audio: "voice.wav", Background: "#00ff00"}, nil)
	if err != nil || again.Cached || again.Asset.ID != s.Asset.ID || r.assets() != 1 {
		t.Fatalf("%+v %v", again, err)
	}

	// It is an ordinary asset, and another file does not keep its history.
	if _, err := r.eng.Apply(ctx, "", []Call{{"media_relink", []byte(`{"asset":"` + s.Asset.ID + `","path":"voice.wav"}`)}}, false); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := r.eng.Load(""); p.Assets[0].Generated != nil {
		t.Error("another file is described as generated")
	}
}

func TestSpeakText(t *testing.T) {
	r, _ := robot(t)
	ctx := context.Background()
	home, _ := provider.Home()
	reg, err := provider.New(home)
	if err != nil {
		t.Fatal(err)
	}
	calls, last := 0, provider.SpeechRequest{}
	r.eng.Providers = reg.With(speaker{&calls, &last})
	if _, err := r.eng.SetVoice(ActorQuery{Actor: "Robo"}, &actor.Voice{Provider: "elevenlabs", Voice: "v1", Pronunciation: map[string]string{"SQL": "sequel", "C++": "see plus plus"}}); err != nil {
		t.Fatal(err)
	}
	req := SpeakRequest{Actor: "Robo", Text: "sql, SQL C++ mysql"}
	_, err = r.eng.Speak(ctx, req, nil)
	wantCode(t, err, errs.Forbidden)
	if calls != 0 {
		t.Fatal("text was sent without permission")
	}
	if _, err := reg.Allow("elevenlabs", true, 100); err != nil {
		t.Fatal(err)
	}
	_, err = r.eng.Speak(ctx, SpeakRequest{Actor: "Robo", Text: strings.Repeat("a", 101)}, nil)
	wantCode(t, err, errs.Forbidden)
	plan, err := r.eng.PlanSpeech(ctx, req)
	if err != nil || len(plan.Sends) != 1 || calls != 0 {
		t.Fatalf("%+v %v", plan, err)
	}
	s, err := r.eng.Speak(ctx, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	if last.Text != "sequel, sequel see plus plus mysql" || last.Voice != "v1" {
		t.Errorf("%+v", last)
	}
	if g := s.Asset.Generated; g.Speech.Provider != "elevenlabs" || g.Speech.Characters != len(last.Text) || g.Speech.Text != req.Text || g.Deterministic {
		t.Errorf("%+v", g.Speech)
	}
	// The word times of the service serve as the transcript.
	tr, err := r.eng.Transcript(TranscriptQuery{Asset: s.Asset.ID, Words: true})
	if err != nil || len(tr.Lines) != 2 || tr.Lines[0].Start != 10 || tr.Lines[0].End != 30 {
		t.Errorf("%+v %v", tr, err)
	}
	// Footage that exists needs no permission, because nothing is sent.
	if _, err := reg.Allow("elevenlabs", false, 0); err != nil {
		t.Fatal(err)
	}
	if s, err := r.eng.Speak(ctx, req, nil); err != nil || !s.Cached || calls != 1 {
		t.Errorf("%+v %v, %d calls", s, err, calls)
	}
	if p, err := r.eng.PlanSpeech(ctx, req); err != nil || len(p.Sends) != 0 {
		t.Errorf("%+v %v", p, err)
	}
	forced := req
	forced.Force = true
	_, err = r.eng.Speak(ctx, forced, nil)
	wantCode(t, err, errs.Forbidden)
	if calls != 1 {
		t.Fatal("text was sent without permission")
	}
	if _, err := reg.Allow("elevenlabs", true, 100); err != nil {
		t.Fatal(err)
	}
	// Another picture size needs new footage, but not a second paid recording.
	req.Background = "#ff0000"
	if s, err := r.eng.Speak(ctx, req, nil); err != nil || s.Cached || calls != 1 {
		t.Errorf("%+v %v, %d calls", s, err, calls)
	}
}

func TestSpeakRefuses(t *testing.T) {
	r, _ := robot(t)
	ctx := context.Background()
	speak := func(q SpeakRequest) error { _, err := r.eng.Speak(ctx, q, nil); return err }
	wantCode(t, speak(SpeakRequest{Actor: "Robo"}), errs.Usage)
	wantCode(t, speak(SpeakRequest{Actor: "Nobody", Audio: "voice.wav"}), errs.NotFound)
	wantCode(t, speak(SpeakRequest{Actor: "Robo", Audio: "voice.wav", Provider: "ditto"}), errs.Unsupported)
	wantCode(t, speak(SpeakRequest{Actor: "Robo", Audio: "voice.wav", Emotion: "happy"}), errs.Unsupported)
	wantCode(t, speak(SpeakRequest{Actor: "Robo", Audio: "voice.wav", Background: "red"}), errs.Usage)
	wantCode(t, speak(SpeakRequest{Actor: "Robo", Audio: "voice.wav", Output: "voice.wav"}), errs.Usage)
	wantCode(t, speak(SpeakRequest{Actor: "Robo", Audio: "robot.png"}), errs.Validation)
	r.ffmpeg("-f", "lavfi", "-i", "anullsrc", "-t", "1", filepath.Join(r.dir, "silent.wav"))
	wantCode(t, speak(SpeakRequest{Actor: "Robo", Audio: "silent.wav"}), errs.Validation)
	if _, err := r.eng.UpdateActor(ActorQuery{Actor: "Robo"}, ActorChanges{Likeness: "unspecified"}); err != nil {
		t.Fatal(err)
	}
	wantCode(t, speak(SpeakRequest{Actor: "Robo", Audio: "voice.wav"}), errs.Forbidden)
	if files, _ := os.ReadDir(filepath.Join(r.dir, "generated")); len(files) > 0 || r.assets() > 0 {
		t.Error("a refused request left something")
	}
}

// slow animates until it is canceled.
type slow struct{ provider.Animator }

func (slow) Spec() provider.Spec {
	return provider.Spec{ID: "slow", Name: "Slow", Capability: provider.Talking, AnyFace: true, FrameRate: 25}
}
func (slow) Status() provider.Status { return provider.Status{Ready: true} }

func (s slow) Animate(ctx context.Context, r provider.AnimationRequest, w io.Writer, report func(int)) error {
	w.Write(make([]byte, r.Width*r.Height*3))
	report(1)
	<-ctx.Done()
	return ctx.Err()
}

func TestCancelFromAnotherProcess(t *testing.T) {
	r, _ := robot(t)
	ctx := context.Background()
	home, _ := provider.Home()
	reg, err := provider.New(home)
	if err != nil {
		t.Fatal(err)
	}
	poses, err := reg.Get("mouth-poses")
	if err != nil {
		t.Fatal(err)
	}
	r.eng.Providers = reg.With(slow{poses.(provider.Animator)})
	here, there := NewJobs(r.eng, 1), NewJobs(r.eng, 1) // jobs know each other only by files
	defer here.Close()
	defer there.Close()
	j, err := here.Speak(ctx, SpeakRequest{Actor: "Robo", Audio: "voice.wav", Provider: "slow"})
	if err != nil {
		t.Fatal(err)
	}
	if seen, err := there.Get(ctx, "", j.ID, 0); err != nil || seen.done() {
		t.Fatalf("%+v %v", seen, err)
	}
	if seen, err := there.Cancel(ctx, "", j.ID); err != nil || seen.State != Canceled {
		t.Fatalf("%+v %v", seen, err)
	}
	if files, _ := os.ReadDir(filepath.Join(r.dir, "generated")); len(files) > 0 || r.assets() > 0 {
		t.Error("a canceled job left something")
	}

	// A record that nobody refreshes belongs to a process that ended.
	file := filepath.Join(r.dir, ".montago", "montago", "jobs", "job_dead.json")
	os.WriteFile(file, []byte(`{"id":"job_dead","kind":"speak","state":"running"}`), 0o644)
	old := time.Now().Add(-time.Minute)
	os.Chtimes(file, old, old)
	if seen, err := there.Get(ctx, "", "job_dead", 0); err != nil || seen.State != Interrupted {
		t.Errorf("%+v %v", seen, err)
	}
}

func TestActorScopes(t *testing.T) {
	r, a := robot(t)
	u, err := r.eng.CopyActor(ActorQuery{Actor: "Robo"}, "", UserScope)
	if err != nil || u.Scope != UserScope || u.ID == a.ID {
		t.Fatalf("%+v %v", u, err)
	}
	if l, err := r.eng.Actors("", ""); err != nil || len(l.Actors) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	if v, err := r.eng.Actor(ActorQuery{Actor: "robo"}); err != nil || v.Scope != ProjectScope {
		t.Errorf("%+v %v", v, err)
	}
	// A server confined to a workspace does not see the user's actors.
	c, err := NewConfined(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	if l, err := c.Actors("", ""); err != nil || len(l.Actors) != 1 {
		t.Errorf("%+v %v", l, err)
	}
	_, err = c.Actor(ActorQuery{Actor: u.ID})
	wantCode(t, err, errs.NotFound)
	_, err = c.Actors("", UserScope)
	wantCode(t, err, errs.Forbidden)
	outside := filepath.Join(t.TempDir(), "x.png")
	_, err = c.AddActor(ActorAdd{Picture: PictureRequest{File: outside}, ActorChanges: ActorChanges{Name: "X"}})
	wantCode(t, err, errs.Forbidden)
}
