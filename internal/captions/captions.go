// Package captions reads and writes SubRip and WebVTT.
package captions

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// Cue times are milliseconds.
type Cue struct {
	Start, End int64
	Text       string
}

var (
	timing = regexp.MustCompile(`^\s*((?:\d+:)?\d{1,2}:\d{2}[,.]\d{1,3})\s*-->\s*((?:\d+:)?\d{1,2}:\d{2}[,.]\d{1,3})(?:\s.*)?$`)
	tags   = regexp.MustCompile(`</?[A-Za-z][^<>]*>|<\d[\d:.]*>|\{\\[^{}]*\}`)
	unesc  = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&nbsp;", " ", "&lrm;", "", "&rlm;", "", "&amp;", "&")
	esc    = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

func millis(s string) (int64, bool) {
	s = strings.Replace(s, ",", ".", 1)
	clock, frac, _ := strings.Cut(s, ".")
	var total int64
	for _, p := range strings.Split(clock, ":") {
		n, err := strconv.ParseInt(p, 10, 32)
		if err != nil {
			return 0, false
		}
		total = total*60 + n
	}
	n, err := strconv.ParseInt((frac + "00")[:3], 10, 32)
	return total*1000 + n, err == nil && total < 1e8
}

// Parse reads SRT or WebVTT, told apart by the WEBVTT header. Formatting tags are
// dropped. Styles, regions and cue placement are ignored.
func Parse(data []byte) ([]Cue, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		return nil, errs.New(errs.Media, "the caption file is not UTF-8").WithHint("convert it, for example with iconv")
	}
	src := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(data))
	vtt := strings.HasPrefix(src, "WEBVTT")
	lines := strings.Split(src, "\n")
	var out []Cue
	for i := 0; i < len(lines); i++ {
		m := timing.FindStringSubmatch(lines[i])
		if m == nil {
			if strings.Contains(lines[i], "-->") {
				return nil, errs.New(errs.Media, "line %d: invalid caption timing %q", i+1, lines[i])
			}
			continue
		}
		a, ok1 := millis(m[1])
		b, ok2 := millis(m[2])
		if !ok1 || !ok2 || b <= a {
			return nil, errs.New(errs.Media, "line %d: invalid caption timing %q", i+1, lines[i])
		}
		var text []string
		for i++; i < len(lines) && strings.TrimSpace(lines[i]) != ""; i++ {
			text = append(text, strings.TrimSpace(tags.ReplaceAllString(lines[i], "")))
		}
		t := strings.TrimSpace(strings.Join(text, "\n"))
		if vtt {
			t = unesc.Replace(t)
		}
		if t != "" {
			out = append(out, Cue{a, b, t})
		}
	}
	if out == nil {
		return nil, errs.New(errs.Media, "no captions found").WithHint("supported formats are SRT and WebVTT")
	}
	return out, nil
}

// Format writes "srt" or "vtt".
func Format(cues []Cue, format string) []byte {
	var b strings.Builder
	sep := ","
	if format == "vtt" {
		b.WriteString("WEBVTT\n\n")
		sep = "."
	}
	at := func(ms int64) string {
		return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, ms/60000%60, ms/1000%60, sep, ms%1000)
	}
	for i, c := range cues {
		// A blank line would end the cue early.
		var lines []string
		for _, l := range strings.Split(c.Text, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		t := strings.Join(lines, "\n")
		if format == "vtt" {
			t = esc.Replace(t)
		} else {
			fmt.Fprintf(&b, "%d\n", i+1)
		}
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", at(c.Start), at(c.End), t)
	}
	return []byte(b.String())
}
