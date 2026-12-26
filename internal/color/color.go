// Package color computes color transforms as lookup tables, independent of the
// rendering backend. Values are display-encoded RGB in 0..1 unless noted.
package color

import (
	"bytes"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Curve maps one channel.
type Curve func(float64) float64

func clamp(x float64) float64 { return min(1, max(0, x)) }

// Table writes per-channel curves as a one-dimensional .cube file.
func Table(r, g, b Curve, size int) []byte {
	var out bytes.Buffer
	out.WriteString("LUT_1D_SIZE " + strconv.Itoa(size) + "\n")
	for i := range size {
		x := float64(i) / float64(size-1)
		row(&out, [3]float64{r(x), g(x), b(x)})
	}
	return out.Bytes()
}

func row(out *bytes.Buffer, v [3]float64) {
	var buf [16]byte
	for i, x := range v {
		if i > 0 {
			out.WriteByte(' ')
		}
		out.Write(strconv.AppendFloat(buf[:0], clamp(x), 'f', 6, 64))
	}
	out.WriteByte('\n')
}

// Correction is exposure in stops, contrast around the middle, offset and gamma.
func Correction(exposure, contrast, brightness, gamma float64) Curve {
	gain := math.Pow(2, exposure)
	return func(x float64) float64 {
		return math.Pow(clamp((x*gain-0.5)*contrast+0.5+brightness), 1/gamma)
	}
}

// Balance returns channel gains that warm (positive) or cool the picture, and
// shift it to magenta (positive) or green, both from -100 to 100. Luma is kept.
func Balance(temperature, tint float64) (r, g, b float64) {
	r, g, b = 1+0.3*temperature/100, 1-0.3*tint/100, 1-0.3*temperature/100
	luma := lumaR*r + lumaG*g + lumaB*b
	return r / luma, g / luma, b / luma
}

// Rec. 709 luma weights.
const lumaR, lumaG, lumaB = 0.2126, 0.7152, 0.0722

// Wheel is one channel of a lift, gamma, gain correction: lift moves black and
// leaves white, gain scales and leaves black, gamma moves the middle.
func Wheel(lift, gamma, gain float64) Curve {
	return func(x float64) float64 { return math.Pow(clamp(gain*(x+lift*(1-x))), 1/gamma) }
}

// Then applies a and then b.
func Then(a, b Curve) Curve { return func(x float64) float64 { return b(a(x)) } }

// Identity leaves values alone.
func Identity(x float64) float64 { return x }

// ParseCurve reads control points "x,y x,y ..." with increasing x, all in 0..1.
// The curve passes through them smoothly without overshooting, and is flat
// outside them. An empty string is the identity.
func ParseCurve(s string) (Curve, error) {
	if strings.TrimSpace(s) == "" {
		return Identity, nil
	}
	var xs, ys []float64
	for _, f := range strings.Fields(s) {
		a, b, ok := strings.Cut(f, ",")
		x, err1 := strconv.ParseFloat(a, 64)
		y, err2 := strconv.ParseFloat(b, 64)
		if !ok || err1 != nil || err2 != nil || !(x >= 0 && x <= 1 && y >= 0 && y <= 1) {
			return nil, fmt.Errorf(`%q is not a point; write "0,0 0.5,0.6 1,1" with values from 0 to 1`, f)
		}
		if n := len(xs); n > 0 && x <= xs[n-1] {
			return nil, fmt.Errorf("point %q does not lie to the right of the one before", f)
		}
		xs, ys = append(xs, x), append(ys, y)
	}
	n := len(xs)
	if n < 2 || n > 64 {
		return nil, fmt.Errorf("a curve needs 2 to 64 points, got %d", n)
	}
	// Monotone cubic interpolation (Fritsch and Butland).
	d := make([]float64, n-1)
	for i := range d {
		d[i] = (ys[i+1] - ys[i]) / (xs[i+1] - xs[i])
	}
	m := make([]float64, n)
	m[0], m[n-1] = d[0], d[n-2]
	for i := 1; i < n-1; i++ {
		if d[i-1]*d[i] > 0 {
			h0, h1 := xs[i]-xs[i-1], xs[i+1]-xs[i]
			m[i] = 3 * (h0 + h1) / ((2*h1+h0)/d[i-1] + (h1+2*h0)/d[i])
		}
	}
	return func(x float64) float64 {
		if x <= xs[0] {
			return ys[0]
		}
		if x >= xs[n-1] {
			return ys[n-1]
		}
		i := sort.SearchFloat64s(xs, x) - 1
		h := xs[i+1] - xs[i]
		t := (x - xs[i]) / h
		return clamp((1+2*t)*(1-t)*(1-t)*ys[i] + t*(1-t)*(1-t)*h*m[i] + t*t*(3-2*t)*ys[i+1] + t*t*(t-1)*h*m[i+1])
	}, nil
}
