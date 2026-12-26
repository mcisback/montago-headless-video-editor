package engine

import (
	"context"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/speech"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

// TranscribeRequest selects an asset and how to recognize its speech.
type TranscribeRequest struct {
	Project  string
	Asset    string // id or name
	Model    string // empty picks an installed one
	Language string // empty detects it
	Force    bool   // ignore a stored transcript
}

// TranscribeResult summarizes a stored transcript.
type TranscribeResult struct {
	Asset    string `json:"asset"`
	Engine   string `json:"engine"`
	Model    string `json:"model"`
	Language string `json:"language"`
	Segments int    `json:"segments"`
	Words    int    `json:"words"`
	Cached   bool   `json:"cached"` // an earlier transcript was reused
}

// storedTranscript remembers the language that was asked for, which decides
// whether a later request can reuse it.
type storedTranscript struct {
	speech.Transcript
	Requested string `json:"requestedLanguage,omitempty"`
}

func summarize(asset string, t *storedTranscript, cached bool) *TranscribeResult {
	r := &TranscribeResult{Asset: asset, Engine: t.Engine, Model: t.Model, Language: t.Language, Segments: len(t.Segments), Cached: cached}
	for _, s := range t.Segments {
		r.Words += len(s.Words)
	}
	return r
}

// transcription is a checked request, ready to run.
type transcription struct {
	asset, media, file string
	stream             int
	whisper            speech.Whisper
	opts               speech.Options
	requested          string
	origin             *big.Rat
	done               *TranscribeResult // set if a stored transcript answers the request
}

func (e *Engine) prepareTranscription(ctx context.Context, r TranscribeRequest) (*transcription, error) {
	p, s, err := e.Load(r.Project)
	if err != nil {
		return nil, err
	}
	a, err := findAsset(p, r.Asset)
	if err != nil {
		return nil, err
	}
	abs, err := e.assetPath(s, a)
	if err != nil {
		return nil, err
	}
	key, err := contentKey(abs)
	if err != nil {
		return nil, err
	}
	t := &transcription{asset: a.ID, media: abs, file: cacheFile(s, "transcripts", key), whisper: speech.Find(), requested: r.Language}
	var old storedTranscript
	if !r.Force && readCache(t.file, &old) && (r.Model == "" || r.Model == old.Model) && (r.Language == "" || r.Language == old.Requested || r.Language == old.Language) {
		t.done = summarize(a.ID, &old, true)
		return t, nil
	}
	info, _, err := media.Probe(ctx, e.Tools, abs)
	if err != nil {
		return nil, err
	}
	if info.Audio == nil {
		return nil, errs.New(errs.Validation, "asset %s has no audio", a.ID)
	}
	t.stream, t.origin = info.Audio.Index, info.Origin
	t.opts, err = t.whisper.Check(speech.Options{Model: r.Model, Language: r.Language})
	return t, err
}

func (e *Engine) transcribe(ctx context.Context, t *transcription) (*TranscribeResult, error) {
	if t.done != nil {
		return t.done, nil
	}
	dir, err := os.MkdirTemp("", "montago-speech-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	wav := filepath.Join(dir, "speech.wav")
	var from []string
	if t.origin != nil {
		from = []string{"-ss", t.origin.FloatString(6)}
	}
	args := append(append([]string{"-y"}, ffmpeg.Base("error")...), ffmpeg.Input(t.media, from...)...)
	// Fill gaps with silence, so that positions in the WAV file are source times.
	args = append(args, "-map", "0:"+rational.Int(int64(t.stream)).Num().String(), "-af", "aresample=16000:async=1:first_pts=0", "-ac", "1", "-c:a", "pcm_s16le", "file:"+wav)
	if err := ffmpeg.Exec(ctx, e.Tools.FFmpeg, args, nil, nil); err != nil {
		return nil, err
	}
	tr, err := t.whisper.Transcribe(ctx, wav, dir, t.opts)
	if err != nil {
		return nil, err
	}
	st := &storedTranscript{*tr, t.requested}
	return summarize(t.asset, st, false), writeCache(t.file, st)
}

// Transcribe recognizes the speech of an asset and stores the timed words beside
// the project until the file changes. An asset has one transcript at a time.
func (e *Engine) Transcribe(ctx context.Context, r TranscribeRequest) (*TranscribeResult, error) {
	t, err := e.prepareTranscription(ctx, r)
	if err != nil {
		return nil, err
	}
	return e.transcribe(ctx, t)
}

// WordView is a word with its position in frames.
type WordView struct {
	Text       string  `json:"text"`
	Start      int64   `json:"startFrames"`
	End        int64   `json:"endFrames"`
	Confidence float64 `json:"confidence"`
}

// SpokenLine is a phrase. On a timeline it is the part of the phrase a clip plays.
type SpokenLine struct {
	Asset    string     `json:"asset"`
	Clip     string     `json:"clip,omitempty"`
	Track    string     `json:"track,omitempty"`
	Start    int64      `json:"startFrames"`
	End      int64      `json:"endFrames"`
	Timecode string     `json:"timecode"`
	Text     string     `json:"text"`
	Words    []WordView `json:"words,omitempty"`
}

func line(asset string, words []WordView, fps rational.Rational) SpokenLine {
	texts := make([]string, len(words))
	for i, w := range words {
		texts[i] = w.Text
	}
	return SpokenLine{Asset: asset, Start: words[0].Start, End: words[len(words)-1].End,
		Timecode: rational.Timecode(words[0].Start, fps), Text: strings.Join(texts, " "), Words: words}
}

func (e *Engine) storedTranscript(s project.Store, a *project.Asset) (*storedTranscript, error) {
	abs, err := e.assetPath(s, a)
	if err != nil {
		return nil, err
	}
	key, err := contentKey(abs)
	if err != nil {
		return nil, err
	}
	t := &storedTranscript{}
	if !readCache(cacheFile(s, "transcripts", key), t) {
		return nil, errs.New(errs.NotFound, "asset %s has no transcript", a.ID).WithHint("run media transcribe first")
	}
	return t, nil
}

// spoken maps transcripts through the edit: every word that is heard, where it is
// heard. A word belongs to a clip if its middle does. missing lists assets on the
// tracks without a transcript; it is an error if none has one.
func (e *Engine) spoken(p *project.Project, s project.Store, tracks []*project.Track) (lines []SpokenLine, language string, missing []string, err error) {
	known := map[string]*storedTranscript{}
	fps := p.Settings.FrameRate
	var last error
	for _, t := range tracks {
		for _, c := range t.Clips {
			a := p.Asset(c.AssetID)
			if c.Disabled || a == nil {
				continue
			}
			tr, seen := known[a.ID]
			if !seen {
				if tr, err = e.storedTranscript(s, a); err != nil {
					if errs.From(err).Code != errs.NotFound {
						return nil, "", nil, err
					}
					last, missing = err, append(missing, a.ID)
				}
				known[a.ID] = tr
			}
			if tr == nil {
				continue
			}
			if language == "" {
				language = tr.Language
			}
			frame := func(sec float64) int64 {
				return max(c.TimelineStartFrames, min(c.End(), rational.Round(timeline.FrameOf(c, sec, fps))))
			}
			start, end := rational.Int(c.TimelineStartFrames), rational.Int(c.End())
			for _, seg := range tr.Segments {
				var words []WordView
				for _, w := range seg.Words {
					mid := timeline.FrameOf(c, (w.Start+w.End)/2, fps)
					if mid.Cmp(start) < 0 || mid.Cmp(end) >= 0 {
						continue
					}
					v := WordView{w.Text, frame(w.Start), frame(w.End), w.Confidence}
					if v.End <= v.Start { // shorter than a frame
						v.Start = min(v.Start, c.End()-1)
						v.End = v.Start + 1
					}
					words = append(words, v)
				}
				if len(words) > 0 {
					l := line(a.ID, words, fps)
					l.Clip, l.Track = c.ID, t.ID
					lines = append(lines, l)
				}
			}
		}
	}
	if last != nil && len(missing) == len(known) {
		return nil, "", nil, last
	}
	slices.SortStableFunc(lines, func(a, b SpokenLine) int { return int(a.Start - b.Start) })
	return lines, language, missing, nil
}

// TranscriptQuery selects the source transcript of an asset or, without one, what
// is heard on a sequence.
type TranscriptQuery struct {
	Project, Sequence, Asset string
	From, To                 string
	Words                    bool // include the timing of every word
	Limit                    int  // lines; 0 means 200
}

// TranscriptView holds source positions for an asset, timeline positions for a
// sequence.
type TranscriptView struct {
	Asset    string       `json:"asset,omitempty"`
	Sequence string       `json:"sequence,omitempty"`
	Language string       `json:"language"`
	Lines    []SpokenLine `json:"lines"`
	// Next is the value of from that continues a result cut off by the limit.
	Next    string   `json:"next,omitempty"`
	Missing []string `json:"withoutTranscript,omitempty"`
}

func (e *Engine) Transcript(q TranscriptQuery) (*TranscriptView, error) {
	p, s, err := e.Load(q.Project)
	if err != nil {
		return nil, err
	}
	fps := p.Settings.FrameRate
	from, to := int64(0), int64(math.MaxInt64)
	if q.From != "" {
		if from, err = rational.ParseFrames(q.From, fps); err != nil {
			return nil, err
		}
	}
	if q.To != "" {
		if to, err = rational.ParseFrames(q.To, fps); err != nil {
			return nil, err
		}
	}
	v := &TranscriptView{Lines: []SpokenLine{}}
	var lines []SpokenLine
	if q.Asset != "" {
		a, err := findAsset(p, q.Asset)
		if err != nil {
			return nil, err
		}
		t, err := e.storedTranscript(s, a)
		if err != nil {
			return nil, err
		}
		v.Asset, v.Language = a.ID, t.Language
		for _, seg := range t.Segments {
			var words []WordView
			for _, w := range seg.Words {
				r := media.NewRange(w.Start, w.End, fps)
				words = append(words, WordView{w.Text, r.StartFrames, max(r.EndFrames, r.StartFrames+1), w.Confidence})
			}
			lines = append(lines, line(a.ID, words, fps))
		}
	} else {
		seq, err := (&timeline.Editor{P: p}).Sequence(q.Sequence)
		if err != nil {
			return nil, err
		}
		tracks, err := heard(seq, nil, nil)
		if err != nil {
			return nil, err
		}
		v.Sequence = seq.ID
		if lines, v.Language, v.Missing, err = e.spoken(p, s, tracks); err != nil {
			return nil, err
		}
	}
	if q.Limit <= 0 {
		q.Limit = 200
	}
	for _, l := range lines {
		// Lines are selected by their start, so that pages do not repeat any.
		if l.Start < from || l.Start >= to {
			continue
		}
		if n := len(v.Lines); n >= q.Limit && l.Start > v.Lines[n-1].Start {
			v.Next = rational.Int(l.Start).Num().String() + "f"
			break
		}
		if !q.Words {
			l.Words = nil
		}
		v.Lines = append(v.Lines, l)
	}
	return v, nil
}

// normalize reduces a word to what is compared: letters, digits and apostrophes.
func normalize(s string) string {
	return strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r == '’':
			return '\''
		case unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsMark(r), r == '\'':
			return unicode.ToLower(r)
		}
		return -1
	}, s), "'")
}
