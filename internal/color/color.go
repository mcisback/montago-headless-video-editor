// Package color computes color transforms as lookup tables, independent of the
// rendering backend. Values are display-encoded RGB in 0..1 unless noted.
package color

import (
	"bytes"
	"math"
	"strconv"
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
