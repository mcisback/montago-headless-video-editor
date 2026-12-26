package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/speech/speechtest"
)

func TestMain(m *testing.M) { speechtest.Main(m) }

// Not parallel: the recognizer is chosen by environment variables.
func TestTranscriptFollowsTheEdit(t *testing.T) {
	runs := speechtest.Install(t,
		[]speechtest.Word{{Word: " Um,", Start: 1, End: 1.2, Confidence: 0.5}, {Word: " Hello", Start: 1.2, End: 1.6, Confidence: 0.9}, {Word: " world.", Start: 1.6, End: 2, Confidence: 0.9}},
		[]speechtest.Word{{Word: " Um", Start: 4, End: 4.2, Confidence: 0.5}, {Word: " it’s", Start: 4.2, End: 4.5, Confidence: 0.9}, {Word: " done.", Start: 4.5, End: 5, Confidence: 0.9}})
	r := newRig(t, "30")
	r.talk()
	ctx := context.Background()
	r.fails(errs.NotFound, "timeline_remove_words", RemoveWordsArgs{Phrases: []string{"um"}})
	if _, err := r.eng.Transcript(TranscriptQuery{Asset: "talk.mkv"}); errs.From(err).Code != errs.NotFound {
		t.Error(err)
	}
	for i, q := range []TranscribeRequest{{}, {Model: "small"}, {Language: "en"}, {Force: true, Language: "en"}} {
		q.Asset = "talk.mkv"
		v, err := r.eng.Transcribe(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if cached := i == 1 || i == 2; v.Cached != cached || v.Words != 6 || v.Language != "en" || v.Model != "small" {
			t.Errorf("%d: %+v", i, v)
		}
	}
	if got := runs(); len(got) != 2 || strings.Contains(got[0], "--language") || !strings.Contains(got[1], "--language en") {
		t.Errorf("%q", got)
	}

	said := func() string {
		v, err := r.eng.Transcript(TranscriptQuery{Words: true})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range v.Lines {
			for _, w := range l.Words {
				out = append(out, fmt.Sprintf("%s@%d-%d", w.Text, w.Start, w.End))
			}
		}
		return strings.Join(out, " ")
	}
	expect := func(what, want string) {
		t.Helper()
		if got := said(); got != want {
			t.Errorf("%s: %s\nwant %s", what, got, want)
		}
	}
	expect("whole", "Um,@30-36 Hello@36-48 world.@48-60 Um@120-126 it’s@126-135 done.@135-150")
	r.fails(errs.Conflict, "timeline_remove_words", RemoveWordsArgs{Phrases: []string{"um"}})
	r.fails(errs.NotFound, "timeline_remove_words", RemoveWordsArgs{Phrases: []string{"hello there"}})
	r.do("timeline_remove_words", RemoveWordsArgs{Phrases: []string{"UM"}, All: true})
	expect("without um", "Hello@30-42 world.@42-54 it’s@114-123 done.@123-138")
	// Trimmed to source frames 40 to 60 and slowed to half speed.
	r.do("timeline_remove_words", RemoveWordsArgs{Phrases: []string{"it's done"}})
	expect("without the end", "Hello@30-42 world.@42-54")
	r.do("clip_add", ClipAddArgs{Asset: "talk.mkv", Track: "A1", ID: "slow", At: "10s", In: "41f", Out: "60f"})
	r.do("clip_speed", ClipSpeedArgs{Clip: "slow", Speed: "0.5"})
	// The middle of "Hello" is inside; what is heard of it starts with the clip.
	expect("slow", "Hello@30-42 world.@42-54 Hello@300-314 world.@314-338")

	res := r.do("caption_from_speech", CaptionFromSpeechArgs{}).(CaptionTrackResult)
	track, err := r.eng.Captions("", res.Track)
	if err != nil {
		t.Fatal(err)
	}
	if len(track.Cues) != 2 || track.Language != "en" || track.Cues[0].Text != "Hello world." || track.Cues[0].StartFrames != 30 || track.Cues[0].EndFrames != 60 {
		t.Errorf("%+v %+v", track, track.Cues[0])
	}
	// Pages continue where the last one ended.
	v, err := r.eng.Transcript(TranscriptQuery{Limit: 1})
	if err != nil || len(v.Lines) != 1 || v.Next != "300f" || v.Lines[0].Words != nil {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err = r.eng.Transcript(TranscriptQuery{Limit: 1, From: v.Next}); err != nil || v.Next != "" || v.Lines[0].Start != 300 {
		t.Errorf("%+v %v", v, err)
	}
}

func TestCaptionGrouping(t *testing.T) {
	t.Parallel()
	var words []WordView
	add := func(text string, start, end int64) {
		words = append(words, WordView{Text: text, Start: start, End: end})
	}
	for i, w := range strings.Fields("One two three four five six seven. Next sentence") {
		add(w, int64(i*10), int64(i*10+10))
	}
	add("later", 200, 210)
	var got []string
	for _, g := range groupWords(words, 20, 300, 20) {
		got = append(got, breakLine(g, 20))
	}
	if want := []string{"One two three four\nfive six seven.", "Next sentence", "later"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
