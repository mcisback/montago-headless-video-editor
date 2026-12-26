package rational

import "testing"

func TestParseFrames(t *testing.T) {
	ntsc := Rational{30000, 1001}
	for _, c := range []struct {
		in   string
		fps  Rational
		want int64
	}{
		{"0", Rational{30, 1}, 0}, {"90f", ntsc, 90}, {"1.5s", Rational{30, 1}, 45},
		{"500ms", Rational{25, 1}, 13}, {"1m30s", Rational{24, 1}, 2160},
		{"00:01:00:05", ntsc, 1805}, {"00:00:02.500", Rational{30, 1}, 75},
		{"-2s", Rational{30, 1}, -60}, {"1001s", ntsc, 30000}, {"1s5f", Rational{30, 1}, 35},
	} {
		got, err := ParseFrames(c.in, c.fps)
		if err != nil || got != c.want {
			t.Errorf("%s: got %d, %v; want %d", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"", "-", "5", "s", "1e9s", "1.5f", "00:61:00:00", "00:00:00:30", "00:00:01;02", "1..2s"} {
		if v, err := ParseFrames(in, Rational{30, 1}); err == nil {
			t.Errorf("%q accepted as %d", in, v)
		}
	}
}

func TestLongTimelineDoesNotDrift(t *testing.T) {
	// 24 h of 29.97: a float accumulating 1/29.97 would be off by samples.
	fps := Rational{30000, 1001}
	if got := Samples(30000*24, fps, 48000); got != 1001*24*48000 {
		t.Fatal(got)
	}
}

func FuzzParseFrames(f *testing.F) {
	f.Add("1m30s")
	f.Add("00:00:01:02")
	f.Fuzz(func(t *testing.T, s string) { ParseFrames(s, Rational{30000, 1001}) })
}
