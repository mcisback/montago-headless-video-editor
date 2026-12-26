package color

import "math"

// Transfer functions, by FFmpeg's names.
const (
	PQ  = "smpte2084"
	HLG = "arib-std-b67"
)

// Levels in candela per square metre: diffuse white (BT.2408), which becomes SDR
// white before the shoulder, and the brightest highlight that keeps detail.
const (
	hdrWhite = 203
	hdrPeak  = 1000
)

func pqToNits(x float64) float64 {
	const m1, m2, c1, c2, c3 = 2610.0 / 16384, 2523.0 / 32, 3424.0 / 4096, 2413.0 / 128, 2392.0 / 128
	p := math.Pow(x, 1/m2)
	return 10000 * math.Pow(max(0, p-c1)/(c2-c3*p), 1/m1)
}

// hlgToNits includes the system gamma of a 1000 nit display.
func hlgToNits(v [3]float64) [3]float64 {
	const a, b, c = 0.17883277, 0.28466892, 0.55991073
	for i, x := range v {
		if x <= 0.5 {
			v[i] = x * x / 3
		} else {
			v[i] = (math.Exp((x-c)/a) + b) / 12
		}
	}
	scale := hdrPeak * math.Pow(0.2627*v[0]+0.6780*v[1]+0.0593*v[2], 0.2)
	for i := range v {
		v[i] *= scale
	}
	return v
}

// shoulder leaves the lower part alone and rolls highlights off, reaching 1 at
// the peak with a continuous slope.
func shoulder(x float64) float64 {
	const knee = 0.6
	if x <= knee {
		return x
	}
	u, top := (x-knee)/(1-knee), (hdrPeak/float64(hdrWhite)-knee)/(1-knee)
	return knee + (1-knee)*min(1, u/(1+u*(1-1/top)))
}

// wideToRec709 converts linear BT.2020 to BT.709 primaries. Colors outside the
// smaller gamut lose saturation instead of being clipped to another hue.
func wideToRec709(v [3]float64) [3]float64 {
	r := 1.660491*v[0] - 0.587641*v[1] - 0.072850*v[2]
	g := -0.124550*v[0] + 1.132900*v[1] - 0.008349*v[2]
	b := -0.018151*v[0] - 0.100579*v[1] + 1.118730*v[2]
	y := clamp(lumaR*r + lumaG*g + lumaB*b)
	s := 1.0
	for _, x := range []float64{r, g, b} {
		if x < 0 {
			s = min(s, y/(y-x))
		} else if x > 1 {
			s = min(s, (1-y)/(x-y))
		}
	}
	return [3]float64{y + s*(r-y), y + s*(g-y), y + s*(b-y)}
}

// ToSDR returns the conversion of a BT.2020 source to BT.709 at gamma 2.4, or nil
// if the source needs none.
func ToSDR(transfer, primaries string) func([3]float64) [3]float64 {
	encode := func(v [3]float64) [3]float64 {
		for i, x := range v {
			v[i] = math.Pow(clamp(x), 1/2.4)
		}
		return v
	}
	if transfer != PQ && transfer != HLG {
		if primaries != "bt2020" {
			return nil
		}
		return func(v [3]float64) [3]float64 {
			for i, x := range v {
				v[i] = math.Pow(x, 2.4)
			}
			return encode(wideToRec709(v))
		}
	}
	return func(v [3]float64) [3]float64 {
		if transfer == PQ {
			for i, x := range v {
				v[i] = pqToNits(x)
			}
		} else {
			v = hlgToNits(v)
		}
		// Scale all channels by what the brightest one needs, to keep hues.
		peak := max(v[0], v[1], v[2]) / hdrWhite
		if peak <= 0 {
			return [3]float64{}
		}
		k := shoulder(peak) / peak / hdrWhite
		for i := range v {
			v[i] *= k
		}
		return encode(wideToRec709(v))
	}
}
