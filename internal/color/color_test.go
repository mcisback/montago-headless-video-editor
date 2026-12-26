package color

import (
	"math"
	"strings"
	"testing"
)

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s: %.5f, want %.5f", what, got, want)
	}
}

func TestParseCurve(t *testing.T) {
	c, err := ParseCurve("0,0.1 0.25,0.5 0.5,0.5 1,1")
	if err != nil {
		t.Fatal(err)
	}
	for x, y := range map[float64]float64{0: 0.1, 0.25: 0.5, 0.375: 0.5, 0.5: 0.5, 1: 1} {
		near(t, "point", c(x), y, 1e-9)
	}
	for x, last := 0.0, 0.0; x <= 1; x += 0.001 { // never overshoots or turns back
		if y := c(x); y < last-1e-12 {
			t.Fatalf("falls at %v", x)
		} else {
			last = y
		}
	}
	if c, _ = ParseCurve("0,0 1,1"); math.Abs(c(0.37)-0.37) > 1e-12 {
		t.Error("two points should make a line")
	}
	for _, bad := range []string{"0,0", "0,0 0,1", "1,1 0,0", "a,b c,d", "0,0 1,2", "0,0 NaN,1", "0 1"} {
		if _, err := ParseCurve(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestWheelsAndBalance(t *testing.T) {
	if w := Wheel(0.1, 1, 1); math.Abs(w(1)-1) > 1e-12 || math.Abs(w(0)-0.1) > 1e-12 {
		t.Error("lift must move black and keep white")
	}
	if w := Wheel(0, 2, 1); w(0) != 0 || w(1) != 1 || math.Abs(w(0.25)-0.5) > 1e-12 {
		t.Error("gamma must keep both ends")
	}
	r, g, b := Balance(50, 0)
	if !(r > g && g > b) {
		t.Error("warm must favour red")
	}
	near(t, "luma", lumaR*r+lumaG*g+lumaB*b, 1, 1e-12)
}

func TestCube(t *testing.T) {
	invert := "TITLE \"x\"\n# note\nLUT_3D_SIZE 2\r\nDOMAIN_MIN 0 0 0\nDOMAIN_MAX 1 1 1\n1 1 1\n0 1 1\n1 0 1\n0 0 1\n1 1 0\n0 1 0\n1 0 0\n0 0 0\n"
	l, err := ParseCube([]byte(invert))
	if err != nil {
		t.Fatal(err)
	}
	v := l.At([3]float64{0.2, 0.5, 0.9})
	near(t, "red", v[0], 0.8, 1e-9)
	near(t, "blue", v[2], 0.1, 1e-9)
	data, cube := l.Mix(0.5)
	half, err := ParseCube(data)
	if err != nil || !cube {
		t.Fatal(err)
	}
	near(t, "half strength", half.At([3]float64{0.2, 0.5, 1})[0], 0.5, 1e-6)

	l, err = ParseCube([]byte("LUT_1D_SIZE 2\nDOMAIN_MAX 2 2 2\n0 0 0\n1 0.5 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	data, _ = l.Mix(1)
	if l, err = ParseCube(data); err != nil {
		t.Fatal(err)
	}
	near(t, "wide input range", l.At([3]float64{1, 1, 1})[0], 0.5, 1e-6)
	for _, bad := range []string{"", "hello", "0 0 0", "LUT_3D_SIZE 2\n0 0 0", "LUT_3D_SIZE 500", "LUT_1D_SIZE 2\n0 0 0\n1 1 1\n1 1 1", "LUT_1D_SIZE 2\n0 0 NaN\n1 1 1", "LUT_1D_SIZE 2\nDOMAIN_MAX 0 0 0\n0 0 0\n1 1 1"} {
		if _, err := ParseCube([]byte(bad)); err == nil {
			t.Errorf("%.20q accepted", bad)
		}
	}
}

func FuzzParseCube(f *testing.F) {
	f.Add([]byte("LUT_1D_SIZE 2\n0 0 0\n1 1 1\n"))
	f.Add([]byte("LUT_3D_SIZE 2\nDOMAIN_MIN 0 0 0\n" + strings.Repeat("0 1 0.5\n", 8)))
	f.Fuzz(func(t *testing.T, b []byte) {
		if l, err := ParseCube(b); err == nil {
			l.At([3]float64{0.3, 1, 0})
		}
	})
}

func TestToSDR(t *testing.T) {
	// Published reference points: 100 cd/m2 is 50.8% PQ and 203 is 58.1% (BT.2408),
	// where HLG reaches 75%.
	near(t, "PQ 100", pqToNits(0.5081), 100, 0.3)
	near(t, "PQ 203", pqToNits(0.5807), 203, 0.5)
	near(t, "HLG 75%", hlgToNits([3]float64{0.75, 0.75, 0.75})[0], 203, 1)
	near(t, "HLG peak", hlgToNits([3]float64{1, 1, 1})[0], 1000, 1)
	for _, tr := range []string{PQ, HLG, "bt709"} {
		f := ToSDR(tr, "bt2020")
		last := -1.0
		for x := 0.0; x <= 1; x += 0.01 {
			v := f([3]float64{x, x, x})
			if math.Abs(v[0]-v[1]) > 2e-3 || math.Abs(v[1]-v[2]) > 2e-3 {
				t.Fatalf("%s: grey %v became %v", tr, x, v)
			}
			if v[1] < last-1e-9 {
				t.Fatalf("%s: falls at %v", tr, x)
			}
			last = v[1]
		}
		if f([3]float64{})[0] > 1e-6 || last < 0.99 {
			t.Errorf("%s: ends at %v", tr, last)
		}
		// A pure BT.2020 red is outside BT.709; it must stay red and in range.
		if v := f([3]float64{0.6, 0, 0}); !(v[0] > v[1] && v[0] > v[2]) || v[1] < 0 {
			t.Errorf("%s: red became %v", tr, v)
		}
	}
	if ToSDR("bt709", "bt709") != nil || ToSDR("", "") != nil {
		t.Error("SDR needs no conversion")
	}
}
