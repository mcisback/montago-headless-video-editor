package engine

import (
	"math"
	"math/big"
	"strings"
	"unicode/utf8"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/text"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

type RemoveWordsArgs struct {
	Phrases    []string `json:"phrases" jsonschema:"words or phrases to cut, as in the transcript; case and punctuation are ignored"`
	All        bool     `json:"all,omitempty" jsonschema:"cut every occurrence; otherwise each phrase must occur once"`
	From       string   `json:"from,omitempty" jsonschema:"only look after this timeline position"`
	To         string   `json:"to,omitempty" jsonschema:"only look before this timeline position"`
	Tracks     []string `json:"tracks,omitempty" jsonschema:"audio tracks to search; default all audible ones not in keepTracks"`
	KeepTracks []string `json:"keepTracks,omitempty" jsonschema:"tracks to leave as they are, such as a music bed"`
	Sequence   string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

type CaptionFromSpeechArgs struct {
	Tracks      []string `json:"tracks,omitempty" jsonschema:"audio tracks to caption; default all audible ones"`
	ID          string   `json:"id,omitempty" jsonschema:"caption track id; default caption_001, ..."`
	Language    string   `json:"language,omitempty" jsonschema:"language code; default that of the transcript"`
	Mode        string   `json:"mode,omitempty" jsonschema:"burn (default), embed or off"`
	MaxChars    int      `json:"maxChars,omitempty" jsonschema:"longest line, 8 to 80; default what fits the picture, at most 42. A caption has up to two lines"`
	MaxDuration string   `json:"maxDuration,omitempty" jsonschema:"longest caption; default 6s"`
	Sequence    string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

func init() {
	define("timeline_remove_words", "Cut spoken words or phrases out of a sequence, on all tracks, and close the gaps. Needs a transcript.", func(e *edit, a RemoveWordsArgs) (RemovedResult, error) {
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return RemovedResult{}, err
		}
		from, err := e.duration(a.From, "0")
		if err != nil {
			return RemovedResult{}, err
		}
		to := int64(math.MaxInt64)
		if a.To != "" {
			if to, err = e.frames(a.To); err != nil {
				return RemovedResult{}, err
			}
		}
		tracks, err := heard(s, a.Tracks, a.KeepTracks)
		if err != nil {
			return RemovedResult{}, err
		}
		// Phrases may span lines but not tracks: speakers can overlap.
		byTrack := map[string][]WordView{}
		lines, _, missing, err := e.eng.spoken(e.P, e.store, tracks)
		if err != nil {
			return RemovedResult{}, err
		}
		for _, l := range lines {
			for _, w := range l.Words {
				if normalize(w.Text) != "" && w.Start >= from && w.End <= to {
					byTrack[l.Track] = append(byTrack[l.Track], w)
				}
			}
		}
		if len(missing) > 0 {
			e.Warnings = append(e.Warnings, "not searched, because they have no transcript: "+strings.Join(missing, ", "))
		}
		var cuts []RemovedRange
		for _, phrase := range a.Phrases {
			var want []string
			for _, w := range strings.Fields(phrase) {
				if w = normalize(w); w != "" {
					want = append(want, w)
				}
			}
			if len(want) == 0 {
				return RemovedResult{}, errs.New(errs.Usage, "%q contains no word", phrase)
			}
			var found []RemovedRange
			for _, t := range tracks {
				words := byTrack[t.ID]
				for i := 0; i+len(want) <= len(words); i++ {
					n := 0
					for n < len(want) && normalize(words[i+n].Text) == want[n] {
						n++
					}
					if n < len(want) {
						continue
					}
					l := line("", words[i:i+n], e.P.Settings.FrameRate)
					found = append(found, RemovedRange{timeline.Span{Start: l.Start, End: l.End}, l.Timecode, l.Text})
					i += n - 1
				}
			}
			if len(found) == 0 {
				return RemovedResult{}, errs.New(errs.NotFound, "%q is not in the transcript of the sequence", phrase).
					WithHint("use the words of the transcript, which may differ from what was meant")
			}
			if len(found) > 1 && !a.All {
				x := errs.New(errs.Conflict, "%q occurs %d times", phrase, len(found)).WithHint("add words, limit the search with from and to, or set all")
				for _, f := range found[:min(len(found), 20)] {
					x.Details = append(x.Details, f.Timecode)
				}
				return RemovedResult{}, x
			}
			cuts = append(cuts, found...)
		}
		var spans []timeline.Span
		for _, c := range cuts {
			spans = append(spans, c.Span)
		}
		r, err := e.removeRanges(a.Sequence, spans, a.KeepTracks)
		for i := range r.Removed {
			var said []string
			for _, c := range cuts {
				if c.Start >= r.Removed[i].Start && c.End <= r.Removed[i].End {
					said = append(said, c.Text)
				}
			}
			r.Removed[i].Text = strings.Join(said, " / ")
		}
		return r, err
	})

	define("caption_from_speech", "Add a caption track with what is said on the timeline, timed to the words. Needs a transcript.", func(e *edit, a CaptionFromSpeechArgs) (CaptionTrackResult, error) {
		var none CaptionTrackResult
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return none, err
		}
		tracks, err := heard(s, a.Tracks, nil)
		if err != nil {
			return none, err
		}
		lines, language, missing, err := e.eng.spoken(e.P, e.store, tracks)
		if err != nil {
			return none, err
		}
		if len(missing) > 0 {
			e.Warnings = append(e.Warnings, "not captioned, because they have no transcript: "+strings.Join(missing, ", "))
		}
		if len(lines) == 0 {
			return none, errs.New(errs.Validation, "nothing is said on the timeline")
		}
		longest, err := e.duration(a.MaxDuration, "6s")
		if err != nil {
			return none, err
		}
		if a.MaxChars == 0 {
			// Letters are about half as wide as the font size.
			st := text.CaptionStyle(e.P.Settings.Height)
			a.MaxChars = max(8, min(42, int(st.MaxWidth*float64(e.P.Settings.Width)/(st.Size*0.52))))
		}
		if a.MaxChars < 8 || a.MaxChars > 80 {
			return none, errs.New(errs.Usage, "maxChars must be within 8..80")
		}
		if a.Language == "" {
			a.Language = language
		}
		fps := e.P.Settings.FrameRate
		t := &project.CaptionTrack{ID: a.ID, Language: a.Language, Mode: a.Mode, Cues: []*project.Cue{}}
		if t.ID == "" {
			t.ID = e.P.NewID("caption", nil)
		}
		reserved := map[string]bool{}
		for _, l := range lines {
			for _, g := range groupWords(l.Words, a.MaxChars, longest, rational.Round(rational.Mul(big.NewRat(3, 4), fps.Rat()))) {
				q := &project.Cue{ID: e.P.NewID("cue", reserved), StartFrames: g[0].Start, EndFrames: g[len(g)-1].End, Text: breakLine(g, a.MaxChars)}
				reserved[q.ID] = true
				t.Cues = append(t.Cues, q)
			}
		}
		sortCues(t)
		// Where there is room, captions stay for at least a second and long enough to
		// be read at 17 characters per second.
		for i, q := range t.Cues {
			least := rational.Ceil(rational.Mul(big.NewRat(max(17, int64(utf8.RuneCountInString(q.Text))), 17), fps.Rat()))
			end := max(q.EndFrames, min(q.StartFrames+least, s.Duration()))
			if i+1 < len(t.Cues) {
				end = max(q.EndFrames, min(end, t.Cues[i+1].StartFrames))
			}
			q.EndFrames = end
		}
		if t.Mode == "" || t.Mode == project.CaptionsBurn {
			for _, q := range t.Cues {
				if err := e.checkText(q.Text, nil); err != nil {
					e.Warnings = append(e.Warnings, "captions cannot be burned in with the built-in font: "+err.Error())
					break
				}
			}
		}
		s.Captions = append(s.Captions, t)
		return CaptionTrackResult{t.ID, len(t.Cues)}, nil
	})
}

// groupWords divides a phrase into captions of at most two lines, breaking after
// sentences, at pauses, and where a caption would get too long.
func groupWords(words []WordView, maxChars int, longest, pause int64) [][]WordView {
	var out [][]WordView
	start := 0
	for i := 1; i <= len(words); i++ {
		if i < len(words) {
			prev := strings.TrimRight(words[i-1].Text, `"'”’)`)
			ends := strings.HasSuffix(prev, ".") || strings.HasSuffix(prev, "?") || strings.HasSuffix(prev, "!") || strings.HasSuffix(prev, "。")
			if !ends && words[i].Start-words[i-1].End < pause && words[i].End-words[start].Start <= longest && fits(words[start:i+1], maxChars) {
				continue
			}
		}
		out = append(out, words[start:i])
		start = i
	}
	return out
}

func width(words []WordView) int {
	n := len(words) - 1
	for _, w := range words {
		n += utf8.RuneCountInString(w.Text)
	}
	return n
}

func join(words []WordView) string { return line("", words, rational.Rational{Num: 1, Den: 1}).Text }

// split finds the most even division into two lines that both fit, or 0.
func split(words []WordView, maxChars int) int {
	best, least := 0, maxChars+1
	for i := 1; i < len(words); i++ {
		if n := max(width(words[:i]), width(words[i:])); n < least {
			best, least = i, n
		}
	}
	return best
}

func fits(words []WordView, maxChars int) bool {
	return width(words) <= maxChars || split(words, maxChars) > 0
}

func breakLine(words []WordView, maxChars int) string {
	if width(words) > maxChars {
		if i := split(words, maxChars); i > 0 {
			return join(words[:i]) + "\n" + join(words[i:])
		}
	}
	return join(words)
}
