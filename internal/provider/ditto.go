package provider

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

//go:embed ditto/worker.py
var dittoWorker string

// ditto animates a portrait with a model that the user has installed.
type ditto struct{ python, code, models, device, steps string }

func newDitto(set map[string]string) Provider {
	return ditto{set["python"], set["code"], set["models"], set["device"], set["steps"]}
}

var emotions = []string{"angry", "disgust", "fear", "happy", "neutral", "sad", "surprise", "contempt"}

func (ditto) Spec() Spec {
	return Spec{ID: "ditto", Name: "Ditto", Capability: Talking,
		Description: "Animates one portrait from a voice recording: lips, face, eyes and small head movements. The body and background stay still. Needs a face that looks human, photographed or drawn, seen from the front.",
		MaxActors:   1, FrameRate: 25, Inputs: []string{"portrait", "voice recording"}, Controls: []string{"emotion: " + strings.Join(emotions, ", "), "seed"},
		Hardware: "an Apple or NVIDIA GPU; about 4 GB of disk space. On an M4 Pro one second of speech took 4 to 11 seconds, plus 15 to 30 seconds to start. The processor alone works but is much slower",
		License:  "Ditto's code and models are published under Apache-2.0. Montago does not load the InsightFace models that come with them, which are for non-commercial research",
		Docs:     "https://github.com/antgroup/ditto-talkinghead",
		Settings: map[string]string{"python": "the Python program of the environment with Ditto's packages", "code": "directory of the ditto-talkinghead repository",
			"models": "directory with ditto_cfg and ditto_pytorch, from huggingface.co/digital-avatar/ditto-talkinghead", "device": "mps, cuda or cpu; default the best available",
			"steps": "diffusion steps, 5 to 50; default 50"}}
}

func (d ditto) config() string {
	return filepath.Join(d.models, "ditto_cfg", "v0.4_hubert_cfg_pytorch.pkl")
}
func (d ditto) weights() string { return filepath.Join(d.models, "ditto_pytorch") }

func (d ditto) Status() Status {
	const hint = "the user can install it as docs/avatars.md describes, then run: montago provider configure ditto python=... code=... models=.... Montago does not download models"
	if d.python == "" || d.code == "" || d.models == "" {
		return Status{Problem: "it is not set up", Hint: hint}
	}
	if _, err := exec.LookPath(d.python); err != nil {
		return Status{Problem: "Python was not found at " + d.python, Hint: hint}
	}
	for _, f := range []string{filepath.Join(d.code, "stream_pipeline_offline.py"), d.config(),
		filepath.Join(d.weights(), "aux_models", "face_landmarker.task"), filepath.Join(d.weights(), "aux_models", "hubert_streaming_fix_kv.onnx"),
		filepath.Join(d.weights(), "aux_models", "landmark203.onnx"), filepath.Join(d.weights(), "models", "appearance_extractor.pth"),
		filepath.Join(d.weights(), "models", "decoder.pth"), filepath.Join(d.weights(), "models", "lmdm_v0.4_hubert.pth"),
		filepath.Join(d.weights(), "models", "motion_extractor.pth"), filepath.Join(d.weights(), "models", "stitch_network.pth"),
		filepath.Join(d.weights(), "models", "warp_network.pth")} {
		if st, err := os.Stat(f); err != nil || st.Size() == 0 {
			return Status{Problem: "the file " + f + " is missing", Hint: hint}
		}
	}
	if d.device != "" && !slices.Contains([]string{"mps", "cuda", "cpu"}, d.device) {
		return Status{Problem: "unknown device " + d.device, Hint: "use mps, cuda or cpu"}
	}
	if n, err := strconv.Atoi(d.steps); d.steps != "" && (err != nil || n < 5 || n > 50) {
		return Status{Problem: "steps must be 5 to 50"}
	}
	return Status{Ready: true, Version: "v0.4"}
}

func (d ditto) Model() string {
	m := "ditto v0.4 hubert pytorch"
	if d.steps != "" {
		m += ", " + d.steps + " steps"
	}
	return m
}

func (ditto) Check(r AnimationRequest) error {
	if r.Emotion != "" && !slices.Contains(emotions, r.Emotion) {
		return errs.New(errs.Usage, "unknown emotion %q", r.Emotion).WithHint("use one of %s", strings.Join(emotions, ", "))
	}
	return nil
}

func (d ditto) Animate(ctx context.Context, r AnimationRequest, frames io.Writer, report func(int)) error {
	req := map[string]any{"code": d.code, "config": d.config(), "models": d.weights(), "image": r.Image, "audio": r.Audio, "work": r.Dir, "seed": uint32(r.Seed), "device": d.device}
	if r.Emotion != "" {
		req["emotion"] = slices.Index(emotions, r.Emotion)
	}
	if n, _ := strconv.Atoi(d.steps); n > 0 {
		req["steps"] = n
	}
	in, err := json.Marshal(req)
	if err != nil {
		return err
	}
	worker := filepath.Join(r.Dir, "ditto_worker.py")
	if err := os.WriteFile(worker, []byte(dittoWorker), 0o600); err != nil {
		return err
	}
	c := exec.CommandContext(ctx, d.python, worker)
	c.Dir, c.Stdin, c.Stdout, c.WaitDelay = r.Dir, bytes.NewReader(in), frames, 10*time.Second
	msgs, w := io.Pipe()
	c.Stderr = w
	var log tail
	problem := make(chan string, 1)
	go func() {
		p := ""
		// Progress bars end in a carriage return, and messages may follow one directly.
		for b := bufio.NewReader(msgs); ; {
			l, err := b.ReadString('\n')
			if _, m, ok := strings.Cut(l, `{"montago": `); ok {
				var v struct {
					Frame int
					Error string
				}
				if json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimSpace(m), "}")), &v) == nil {
					if v.Frame > 0 {
						report(v.Frame)
					}
					if v.Error != "" {
						p = v.Error
					}
				}
			} else {
				log.Write([]byte(l))
			}
			if err != nil {
				break
			}
		}
		io.Copy(io.Discard, msgs)
		problem <- p
	}()
	err = c.Run()
	w.Close()
	p := <-problem
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case p == "no_face":
		return errs.New(errs.Validation, "Ditto found no face in the picture").
			WithHint("use a picture that shows the face from the front, or provider mouth-poses for a character without a human face")
	case err != nil:
		e := errs.New(errs.Media, "Ditto failed: %s", err)
		e.Details = log.lines()
		return e
	}
	return nil
}
