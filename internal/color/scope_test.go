package color

import (
	"image"
	stdcolor "image/color"
	"testing"
)

func TestScopes(t *testing.T) {
	// Left half black, right half pure red.
	img := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	for y := range 100 {
		for x := range 200 {
			c := stdcolor.NRGBA{A: 255}
			if x >= 100 {
				c.R = 255
			}
			img.SetNRGBA(x, y, c)
		}
	}
	l := Measure(img)
	if l.Red != (Channel{0, 50, 100, 50, 50}) || l.Luma.Max != 21.26 || l.Blue.Crushed != 100 {
		t.Errorf("%+v", l)
	}
	lit := func(s *image.NRGBA, x, y int) bool { return s.NRGBAAt(x, y).R > 100 }
	w, err := Scope(img, "waveform")
	if err != nil {
		t.Fatal(err)
	}
	if y := 511 - 109; !lit(w, 100, 511) || lit(w, 900, 500) || !lit(w, 900, y) || lit(w, 100, y) {
		t.Error("waveform: black left at 0%, red right at 21%")
	}
	p, _ := Scope(img, "parade")
	if !lit(p, 300, 0) || lit(p, 50, 0) {
		t.Error("parade: red reaches the top in the right half of its part")
	}
	v, _ := Scope(img, "vectorscope")
	if !lit(v, 256, 511-256) {
		t.Error("vectorscope: black belongs in the centre")
	}
	if !lit(v, 197, 0) { // Cb of red is -0.1146, Cr is 0.5
		t.Error("vectorscope: red belongs at the top, slightly left")
	}
	h, _ := Scope(img, "histogram")
	if !lit(h, 1, 399) || !lit(h, 1022, 399) || lit(h, 500, 399) {
		t.Error("histogram: only the ends are populated")
	}
	if _, err := Scope(img, "x"); err == nil {
		t.Error("unknown scope accepted")
	}
}
