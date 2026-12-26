package engine

import (
	"slices"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

type AudioDuckArgs struct {
	Tracks    []string `json:"tracks" jsonschema:"audio tracks to lower, such as the music"`
	Voice     []string `json:"voice,omitempty" jsonschema:"audio tracks to listen to; default all other audible ones"`
	Db        float64  `json:"db,omitempty" jsonschema:"change of level while there is sound on the voice tracks, in addition to the clip's own gain; default -12"`
	Attack    string   `json:"attack,omitempty" jsonschema:"time to go down, ending when the voice starts; default 300ms"`
	Release   string   `json:"release,omitempty" jsonschema:"time to come back after the voice ends; default 800ms"`
	Hold      string   `json:"hold,omitempty" jsonschema:"stay down in pauses up to this long; default 1500ms"`
	SilenceDb float64  `json:"silenceDb,omitempty" jsonschema:"level in dBFS from which the voice counts, measured in its source before effects and gain; default -40"`
	Remove    bool     `json:"remove,omitempty" jsonschema:"remove the ducking of these tracks instead"`
	Sequence  string   `json:"sequence,omitempty" jsonschema:"sequence id; default the first"`
}

// DuckedRange is a time at which the tracks are fully lowered.
type DuckedRange struct {
	timeline.Span
	Timecode string `json:"timecode"`
}

type AudioDuckResult struct {
	Ranges []DuckedRange `json:"ranges"`
	Clips  []string      `json:"clips"` // that were changed
}

// duckKeys lowers a clip's level during spans of the timeline. Reach is how far
// outside the clip its sound is used, in transitions.
func duckKeys(c *project.Clip, spans []timeline.Span, db float64, attack, release, reach int64) []*effects.Keyframe {
	var keys []*effects.Keyframe
	for _, s := range spans {
		if s.End+release <= c.TimelineStartFrames-reach || s.Start-attack >= c.End()+reach {
			continue
		}
		at := func(frame int64, v float64) {
			keys = append(keys, &effects.Keyframe{Frame: frame - c.TimelineStartFrames, Value: v})
		}
		// The way back can end exactly where the next way down starts.
		if n := len(keys); n == 0 || keys[n-1].Frame != s.Start-attack-c.TimelineStartFrames {
			at(s.Start-attack, 0)
		}
		at(s.Start, db)
		if s.Len() > 0 {
			at(s.End, db)
		}
		at(s.End+release, 0)
	}
	return keys
}

func init() {
	define("audio_duck", "Lower music while there is sound on the voice tracks. This writes keyframes on a duck effect of each clip. They do not follow later edits: run it again, which replaces them.", func(e *edit, a AudioDuckArgs) (AudioDuckResult, error) {
		r := AudioDuckResult{Ranges: []DuckedRange{}, Clips: []string{}}
		s, err := e.Sequence(a.Sequence)
		if err != nil {
			return r, err
		}
		if len(a.Tracks) == 0 {
			return r, errs.New(errs.Usage, "name the tracks to lower")
		}
		if a.Db == 0 {
			a.Db = -12
		}
		if a.Db < -96 || a.Db > 0 {
			return r, errs.New(errs.Usage, "db must be between -96 and 0")
		}
		if a.SilenceDb == 0 {
			a.SilenceDb = -40
		}
		music, err := heard(s, a.Tracks, nil)
		if err != nil {
			return r, err
		}
		for _, t := range music {
			if t.Locked {
				return r, errs.New(errs.Conflict, "track %s is locked", t.ID)
			}
			if slices.Contains(a.Voice, t.ID) {
				return r, errs.New(errs.Usage, "track %s cannot be lowered under itself", t.ID)
			}
		}
		var spans []timeline.Span
		var attack, release int64
		if !a.Remove {
			if attack, err = e.duration(a.Attack, "300ms"); err != nil {
				return r, err
			}
			if release, err = e.duration(a.Release, "800ms"); err != nil {
				return r, err
			}
			hold, err := e.duration(a.Hold, "1500ms")
			if err != nil {
				return r, err
			}
			attack, release = max(1, attack), max(1, release)
			voice, err := heard(s, a.Voice, a.Tracks)
			if err != nil {
				return r, err
			}
			_, sound, err := e.listen(voice, a.SilenceDb)
			if err != nil {
				return r, err
			}
			for _, x := range timeline.Union(sound) {
				// There must be time to come back and go down again.
				if n := len(spans); n > 0 && x.Start-spans[n-1].End < max(hold+1, attack+release) {
					spans[n-1].End = x.End
				} else {
					spans = append(spans, x)
				}
			}
			for _, x := range spans {
				r.Ranges = append(r.Ranges, DuckedRange{x, rational.Timecode(x.Start, e.P.Settings.FrameRate)})
			}
			if len(spans) == 0 {
				e.Warnings = append(e.Warnings, "no sound was found on the voice tracks, so nothing is lowered")
			}
		}
		for _, t := range music {
			var reach int64
			for _, x := range t.Transitions {
				reach = max(reach, x.DurationFrames)
			}
			for _, c := range t.Clips {
				before := len(c.Effects)
				c.Effects = slices.DeleteFunc(c.Effects, func(x *project.Effect) bool { return x.Type == "duck" })
				keys := duckKeys(c, spans, a.Db, attack, release, reach)
				if keys != nil {
					c.Effects = append(c.Effects, &project.Effect{ID: e.P.NewID("effect", nil), Type: "duck", Keyframes: map[string][]*effects.Keyframe{"db": keys}})
				}
				if keys != nil || len(c.Effects) != before {
					r.Clips = append(r.Clips, c.ID)
				}
			}
		}
		if len(r.Clips) == 0 && len(spans) > 0 {
			e.Warnings = append(e.Warnings, "no clip on the lowered tracks plays while there is a voice")
		}
		return r, nil
	})
}
