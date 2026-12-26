// Package actortest makes a simple character and a recording for tests, which run
// without a speech or animation model.
package actortest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// Seconds is the length of the recording. It has a tone from 0.4 to 1.2 and from 1.6
// to 2 seconds.
const Seconds = 2

// Speaks tells whether the recording has a tone at a time.
func Speaks(s float64) bool { return s >= 0.4 && s < 1.2 || s >= 1.6 }

// Files writes robot.png, with a transparent background, robot_open.png and
// voice.wav to dir. The open mouth is red, and the closed one is blue; both are in
// the middle of the picture.
func Files(t *testing.T, dir string) {
	t.Helper()
	save := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, mouth := range map[string]color.NRGBA{"robot.png": {0, 0, 255, 255}, "robot_open.png": {255, 0, 0, 255}} {
		im := image.NewNRGBA(image.Rect(0, 0, 256, 256))
		draw.Draw(im, image.Rect(48, 48, 208, 208), image.NewUniform(color.NRGBA{200, 200, 200, 255}), image.Point{}, draw.Src)
		draw.Draw(im, image.Rect(96, 96, 160, 160), image.NewUniform(mouth), image.Point{}, draw.Src)
		var b bytes.Buffer
		if err := png.Encode(&b, im); err != nil {
			t.Fatal(err)
		}
		save(name, b.Bytes())
	}
	save("voice.wav", Voice())
}

// Voice is the recording as a WAV file.
func Voice() []byte {
	const rate = 16000
	n := rate * Seconds
	b := []byte("RIFF")
	b = binary.LittleEndian.AppendUint32(b, uint32(36+2*n))
	b = append(b, "WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00"...)
	b = binary.LittleEndian.AppendUint32(b, rate)
	b = binary.LittleEndian.AppendUint32(b, rate*2)
	b = append(b, 2, 0, 16, 0)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(2*n))
	for i := range n {
		v := 0.0
		if Speaks(float64(i) / rate) {
			v = 12000 * math.Sin(float64(i)*2*math.Pi*220/rate)
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(v)))
	}
	return b
}
