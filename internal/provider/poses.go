package provider

import (
	"bufio"
	"context"
	"encoding/binary"
	"image"
	"image/draw"
	_ "image/png"
	"io"
	"math"
	"math/rand/v2"
	"os"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// mouthPoses is limited animation as in cartoons: it switches between drawings by
// how loud the voice is. It needs no model and works for any character.
type mouthPoses struct{}

func (mouthPoses) Spec() Spec {
	return Spec{ID: "mouth-poses", Name: "Mouth poses", Capability: Talking,
		Description:   "Switches between the actor's drawings with closed, half-open and open mouth by the loudness of the voice, and blinks. For cartoons and characters without a human face. The mouth follows loudness, not the sounds of the language; nothing else moves.",
		Deterministic: true, AnyFace: true, MaxActors: 1, FrameRate: 25, Inputs: []string{"primary picture with closed mouth", "reference mouth_open", "optional references mouth_half and eyes_closed", "voice recording"},
		Controls: []string{"seed: when the actor blinks"}, Hardware: "any", License: "part of Montago"}
}

func (mouthPoses) Status() Status { return Status{Ready: true} }
func (mouthPoses) Model() string  { return "mouth-poses 1" }

func (mouthPoses) Check(r AnimationRequest) error {
	if r.Poses["mouth_open"] == "" {
		return errs.New(errs.Validation, "it needs a reference mouth_open: the same picture with an open mouth").WithHint("add it with avatar reference add")
	}
	if r.Emotion != "" {
		return errs.New(errs.Usage, "mouth-poses has no emotions")
	}
	return nil
}

func (mouthPoses) Animate(ctx context.Context, r AnimationRequest, frames io.Writer, report func(int)) error {
	load := func(path string) ([]byte, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		im, _, err := image.Decode(bufio.NewReader(f))
		if err != nil {
			return nil, err
		}
		rgba := image.NewRGBA(image.Rect(0, 0, r.Width, r.Height))
		draw.Draw(rgba, rgba.Rect, im, im.Bounds().Min, draw.Src)
		out := make([]byte, 0, r.Width*r.Height*3)
		for i := 0; i < len(rgba.Pix); i += 4 {
			out = append(out, rgba.Pix[i:i+3]...)
		}
		return out, nil
	}
	closed, err := load(r.Image)
	if err != nil {
		return err
	}
	open, err := load(r.Poses["mouth_open"])
	if err != nil {
		return err
	}
	half, blink := closed, closed
	if p := r.Poses["mouth_half"]; p != "" {
		if half, err = load(p); err != nil {
			return err
		}
	}
	if p := r.Poses["eyes_closed"]; p != "" {
		if blink, err = load(p); err != nil {
			return err
		}
	}
	levels, err := loudness(r.Audio, r.Frames)
	if err != nil {
		return err
	}
	rnd := rand.New(rand.NewPCG(uint64(r.Seed), 1))
	next := 25 + rnd.IntN(75)
	for i, l := range levels {
		if err := ctx.Err(); err != nil {
			return err
		}
		im := closed
		switch {
		case l > 0.55:
			im = open
		case l > 0.2:
			im = half
		}
		// The drawing with closed eyes has a closed mouth, so blinks wait for a pause.
		if i >= next && l <= 0.2 {
			if im = blink; i >= next+3 {
				next = i + 50 + rnd.IntN(75)
			}
		}
		if _, err := frames.Write(im); err != nil {
			return err
		}
		report(i + 1)
	}
	return nil
}

// loudness returns the level of the voice in each frame, from 0 to 1, relative to
// its loud parts.
func loudness(path string, n int) ([]float64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pcm := wavData(b)
	out := make([]float64, n)
	const size = 640 // samples in a frame
	for i := range out {
		sum, k := 0.0, 0
		for j := i * size; j < (i+1)*size && 2*j+1 < len(pcm); j++ {
			v := float64(int16(binary.LittleEndian.Uint16(pcm[2*j:]))) / 32768
			sum += v * v
			k++
		}
		if k > 0 {
			out[i] = math.Sqrt(sum / float64(k))
		}
	}
	peak := 0.0
	for i := range out { // the 3-frame average leaves out single clicks
		peak = max(peak, (out[max(0, i-1)]+out[i]+out[min(n-1, i+1)])/3)
	}
	for i := range out {
		if out[i] /= max(peak, 0.01); out[i] > 1 {
			out[i] = 1
		}
	}
	return out, nil
}

// wavData returns the samples of a WAV file.
func wavData(b []byte) []byte {
	for i := 12; i+8 <= len(b); {
		n := int(binary.LittleEndian.Uint32(b[i+4:]))
		if string(b[i:i+4]) == "data" {
			return b[i+8 : min(len(b), i+8+n)]
		}
		i += 8 + n + n%2
	}
	return nil
}

// Level returns the number of samples and the peak, 0 to 1, of a mono 16-bit WAV
// file.
func Level(wav []byte) (samples int, peak float64) {
	pcm := wavData(wav)
	for i := 0; i+1 < len(pcm); i += 2 {
		peak = max(peak, math.Abs(float64(int16(binary.LittleEndian.Uint16(pcm[i:])))/32768))
	}
	return len(pcm) / 2, peak
}
