package color

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// LUT is a lookup table as found in .cube files: three curves, or a cube with red
// varying fastest.
type LUT struct {
	Size     int
	Cube     bool
	Min, Max [3]float64 // input range
	Values   [][3]float64
}

const (
	maxCube  = 129
	maxTable = 65536
)

// ParseCube reads the Adobe/Resolve .cube format.
func ParseCube(data []byte) (*LUT, error) {
	l := &LUT{Max: [3]float64{1, 1, 1}}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	sc := bufio.NewScanner(bytes.NewReader(bytes.ReplaceAll(data, []byte("\r"), []byte("\n"))))
	want := 0
	for n := 1; sc.Scan(); n++ {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || f[0][0] == '#' || f[0] == "TITLE" {
			continue
		}
		numbers := func(f []string, n int) ([3]float64, error) {
			var v [3]float64
			if len(f) != n {
				return v, fmt.Errorf("expected %d numbers", n)
			}
			for i, s := range f {
				x, err := strconv.ParseFloat(s, 64)
				if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
					return v, fmt.Errorf("%q is not a number", s)
				}
				v[i] = x
			}
			return v, nil
		}
		var err error
		switch f[0] {
		case "LUT_1D_SIZE", "LUT_3D_SIZE":
			if want > 0 {
				return nil, errors.New("tables that combine 1D and 3D parts are not supported")
			}
			l.Cube = f[0] == "LUT_3D_SIZE"
			limit := maxTable
			if l.Cube {
				limit = maxCube
			}
			if len(f) == 2 {
				l.Size, err = strconv.Atoi(f[1])
			}
			if err != nil || l.Size < 2 || l.Size > limit {
				return nil, fmt.Errorf("line %d: the size must be 2 to %d", n, limit)
			}
			if want = l.Size; l.Cube {
				want = l.Size * l.Size * l.Size
			}
		case "DOMAIN_MIN":
			l.Min, err = numbers(f[1:], 3)
		case "DOMAIN_MAX":
			l.Max, err = numbers(f[1:], 3)
		case "LUT_1D_INPUT_RANGE", "LUT_3D_INPUT_RANGE":
			var v [3]float64
			v, err = numbers(f[1:], 2)
			l.Min, l.Max = [3]float64{v[0], v[0], v[0]}, [3]float64{v[1], v[1], v[1]}
		default:
			var v [3]float64
			if v, err = numbers(f, 3); err == nil {
				if want == 0 {
					return nil, errors.New("this is not a .cube file: values come before LUT_1D_SIZE or LUT_3D_SIZE")
				}
				if len(l.Values) == want {
					return nil, fmt.Errorf("more than the %d values its size calls for", want)
				}
				l.Values = append(l.Values, v)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if want == 0 || len(l.Values) != want {
		return nil, fmt.Errorf("%d values where its size calls for %d", len(l.Values), want)
	}
	for i := range 3 {
		if l.Max[i] <= l.Min[i] {
			return nil, errors.New("the input range is empty")
		}
	}
	return l, nil
}

// At looks up a color with (tri)linear interpolation.
func (l *LUT) At(in [3]float64) [3]float64 {
	var lo [3]int
	var t [3]float64
	for i, x := range in {
		p := clamp((x-l.Min[i])/(l.Max[i]-l.Min[i])) * float64(l.Size-1)
		lo[i] = min(int(p), l.Size-2)
		t[i] = p - float64(lo[i])
	}
	var out [3]float64
	if !l.Cube {
		for i := range out {
			out[i] = l.Values[lo[i]][i]*(1-t[i]) + l.Values[lo[i]+1][i]*t[i]
		}
		return out
	}
	for corner := range 8 {
		w, at, stride := 1.0, 0, 1
		for i := range 3 {
			if corner>>i&1 == 1 {
				w *= t[i]
				at += (lo[i] + 1) * stride
			} else {
				w *= 1 - t[i]
				at += lo[i] * stride
			}
			stride *= l.Size
		}
		for i := range out {
			out[i] += w * l.Values[at][i]
		}
	}
	return out
}

// Mix blends the table with the unchanged picture and writes it as a .cube file
// with an input range of 0 to 1. cube reports whether it is three-dimensional.
func (l *LUT) Mix(strength float64) (data []byte, cube bool) {
	blend := func(in [3]float64) [3]float64 {
		v := l.At(in)
		for i := range v {
			v[i] = in[i] + strength*(v[i]-in[i])
		}
		return v
	}
	if !l.Cube {
		curve := func(ch int) Curve { return func(x float64) float64 { return blend([3]float64{x, x, x})[ch] } }
		return Table(curve(0), curve(1), curve(2), 4096), false
	}
	size := l.Size
	if l.Min != [3]float64{} || l.Max != [3]float64{1, 1, 1} {
		size = max(size, 65) // the lattice points move
	}
	return Cube(blend, size), true
}

// Cube samples a color transform as a three-dimensional .cube file.
func Cube(f func([3]float64) [3]float64, size int) []byte {
	var out bytes.Buffer
	out.WriteString("LUT_3D_SIZE " + strconv.Itoa(size) + "\n")
	k := 1 / float64(size-1)
	for b := range size {
		for g := range size {
			for r := range size {
				row(&out, f([3]float64{float64(r) * k, float64(g) * k, float64(b) * k}))
			}
		}
	}
	return out.Bytes()
}
