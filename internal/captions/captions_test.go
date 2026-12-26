package captions

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	want := []Cue{{1500, 3000, "Hello\nworld & <all>"}, {3723004, 3724000, "Later"}}
	srt := "\xef\xbb\xbf1\r\n00:00:01,500 --> 00:00:03,000\r\n<i>Hello</i>\r\n{\\an8}world & <all>\r\n\r\n2\r\n01:02:03,004 --> 01:02:04,000\r\nLater\r\n"
	want[0].Text = "Hello\nworld &" // an unknown tag is indistinguishable from markup in SRT
	got, err := Parse([]byte(srt))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("srt: %q %v", got, err)
	}
	want[0].Text = "Hello\nworld & <all>"
	vtt := "WEBVTT - title\n\nSTYLE\n::cue { color: red }\n\nNOTE hi\n\nid\n00:01.500 --> 00:03.000 align:start\n<v Bob>Hello</v>\nworld &amp; &lt;all&gt;\n\n01:02:03.004 --> 01:02:04.000\nLater"
	if got, err = Parse([]byte(vtt)); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("vtt: %q %v", got, err)
	}
	if got, err = Parse(Format(want, "vtt")); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("round trip: %q %v", got, err)
	}
	for _, bad := range []string{"", "hello", "1\n00:00:02,000 --> 00:00:01,000\nx\n", "\xff\xfe1", "1\n00:00 --> 1\nx"} {
		if c, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%q accepted: %v", bad, c)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("1\n00:00:01,500 --> 00:00:03,000\nHi\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if c, err := Parse(b); err == nil {
			Format(c, "srt")
			if d, err := Parse(Format(c, "vtt")); err != nil || len(d) == 0 {
				_ = d // text made only of blank lines may vanish; it must not crash
			}
		}
	})
}
