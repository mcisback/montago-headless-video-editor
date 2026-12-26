// Package rational provides exact time arithmetic and time parsing.
package rational

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// Rational is an exact fraction, used for frame rates, speeds and durations.
type Rational struct {
	Num int64 `json:"num"`
	Den int64 `json:"den"`
}

func (r Rational) Valid() bool    { return r.Num > 0 && r.Den > 0 }
func (r Rational) Rat() *big.Rat  { return big.NewRat(r.Num, r.Den) }
func (r Rational) String() string { return fmt.Sprintf("%d/%d", r.Num, r.Den) }
func (r Rational) Float() float64 { return float64(r.Num) / float64(r.Den) }

// FromRat converts a big.Rat; it fails if the reduced fraction overflows int64.
func FromRat(x *big.Rat) (Rational, error) {
	if !x.Num().IsInt64() || !x.Denom().IsInt64() {
		return Rational{}, errs.New(errs.Validation, "rational value out of range")
	}
	return Rational{x.Num().Int64(), x.Denom().Int64()}, nil
}

// Parse reads "30", "29.97", "30000/1001". The usual decimal spellings of NTSC
// rates are mapped to their exact values.
func Parse(s string) (Rational, error) {
	switch s {
	case "23.976", "23.98":
		return Rational{24000, 1001}, nil
	case "29.97":
		return Rational{30000, 1001}, nil
	case "59.94":
		return Rational{60000, 1001}, nil
	case "119.88":
		return Rational{120000, 1001}, nil
	}
	x, ok := ratFromString(s, true)
	if !ok {
		return Rational{}, errs.New(errs.Usage, "invalid number %q", s).WithHint("use forms like 30, 1.5 or 30000/1001")
	}
	return FromRat(x)
}

var numberRE = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,9})?$`)
var fractionRE = regexp.MustCompile(`^[0-9]{1,12}/[0-9]{1,12}$`)

// ratFromString limits the accepted syntax: big.Rat.SetString alone accepts
// exponents, which would let "1e999999999" exhaust memory.
func ratFromString(s string, fraction bool) (*big.Rat, bool) {
	if !numberRE.MatchString(s) && !(fraction && fractionRE.MatchString(s)) {
		return nil, false
	}
	return new(big.Rat).SetString(s)
}

// Floor, Round (half up) and Ceil convert to integers.
func Floor(x *big.Rat) int64 {
	// Div is Euclidean, which is floor for a positive denominator.
	return new(big.Int).Div(x.Num(), x.Denom()).Int64()
}
func Round(x *big.Rat) int64 { return Floor(new(big.Rat).Add(x, big.NewRat(1, 2))) }
func Ceil(x *big.Rat) int64  { return -Floor(new(big.Rat).Neg(x)) }

func Int(n int64) *big.Rat                        { return new(big.Rat).SetInt64(n) }
func Mul(a, b *big.Rat) *big.Rat                  { return new(big.Rat).Mul(a, b) }
func Quo(a, b *big.Rat) *big.Rat                  { return new(big.Rat).Quo(a, b) }
func Add(a, b *big.Rat) *big.Rat                  { return new(big.Rat).Add(a, b) }
func Sub(a, b *big.Rat) *big.Rat                  { return new(big.Rat).Sub(a, b) }
func Seconds(frames int64, fps Rational) *big.Rat { return Quo(Int(frames), fps.Rat()) }

// Samples is the sample index at which a frame starts.
func Samples(frame int64, fps Rational, rate int) int64 {
	return Round(Mul(Seconds(frame, fps), Int(int64(rate))))
}

var unitRE = regexp.MustCompile(`^([0-9.]+)(ms|s|m|h|f)`)

// ParseFrames converts a time to frames, rounding to the nearest frame.
// Accepted: "0", "90f", "1.5s", "500ms", "1m30s", "HH:MM:SS:FF" and "HH:MM:SS.mmm".
func ParseFrames(s string, fps Rational) (int64, error) {
	orig := s
	bad := func() (int64, error) {
		return 0, errs.New(errs.Usage, "invalid time %q", orig).
			WithHint("use a unit: 90f, 1.5s, 500ms, 1m30s, or a timecode HH:MM:SS:FF")
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	if s == "0" {
		return 0, nil
	}
	var frames int64
	if strings.ContainsAny(s, ":;") {
		if strings.Contains(s, ";") {
			return 0, errs.New(errs.Unsupported, "drop-frame timecode is not supported: %q", orig)
		}
		parts := strings.Split(s, ":")
		if len(parts) != 3 && len(parts) != 4 {
			return bad()
		}
		sec := new(big.Rat)
		for i, p := range parts[:3] {
			v, ok := ratFromString(p, false)
			if !ok || (i < 2 && !v.IsInt()) || (i > 0 && v.Cmp(Int(60)) >= 0) {
				return bad()
			}
			sec = Add(Mul(sec, Int(60)), v)
		}
		if len(parts) == 4 {
			// Non-drop timecode counts nominal frames, e.g. 30 for 29.97.
			nominal := Ceil(fps.Rat())
			ff, err := strconv.ParseInt(parts[3], 10, 32)
			if err != nil || ff < 0 || ff >= nominal || !sec.IsInt() {
				return bad()
			}
			frames = sec.Num().Int64()*nominal + ff
		} else {
			frames = Round(Mul(sec, fps.Rat()))
		}
	} else {
		total := new(big.Rat)
		for s != "" {
			m := unitRE.FindStringSubmatch(s)
			if m == nil {
				return bad()
			}
			v, ok := ratFromString(m[1], false)
			if !ok {
				return bad()
			}
			switch m[2] {
			case "f":
				if !v.IsInt() {
					return bad()
				}
				v = Quo(v, fps.Rat())
			case "ms":
				v = Quo(v, Int(1000))
			case "m":
				v = Mul(v, Int(60))
			case "h":
				v = Mul(v, Int(3600))
			}
			total = Add(total, v)
			s = s[len(m[0]):]
		}
		if orig == "" || orig == "-" {
			return bad()
		}
		frames = Round(Mul(total, fps.Rat()))
	}
	if neg {
		frames = -frames
	}
	return frames, nil
}

// Timecode formats frames as non-drop HH:MM:SS:FF.
func Timecode(frames int64, fps Rational) string {
	n := Ceil(fps.Rat())
	s := frames / n
	return fmt.Sprintf("%02d:%02d:%02d:%02d", s/3600, s/60%60, s%60, frames%n)
}
