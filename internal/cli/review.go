package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mcisback/montago-headless-video-editor/internal/engine"
)

func (a *app) transcribeCmd() *cobra.Command {
	var r engine.TranscribeRequest
	c := command("transcribe <asset>", "Recognize speech with the locally installed Whisper and store the timed words", cobra.ExactArgs(1), func(c *cobra.Command, args []string) error {
		r.Project, r.Asset = a.project, args[0]
		if !a.json {
			fmt.Fprintln(a.err, "recognizing speech; long recordings take minutes")
		}
		v, err := a.eng.Transcribe(c.Context(), r)
		if err != nil {
			return err
		}
		return a.emit(v, func(w io.Writer) {
			how := "transcribed"
			if v.Cached {
				how = "already transcribed"
			}
			fmt.Fprintf(w, "%s %s: %d words, language %s, model %s\n", v.Asset, how, v.Words, v.Language, v.Model)
		})
	})
	c.Flags().StringVar(&r.Model, "model", "", "Whisper model, such as small or medium (default an installed one; none is downloaded)")
	c.Flags().StringVar(&r.Language, "language", "", "spoken language, such as en or it (default detected)")
	c.Flags().BoolVar(&r.Force, "force", false, "recognize again even if a transcript is stored")
	return c
}

// transcriptCmd shows the transcript of an asset, or of the timeline.
func (a *app) transcriptCmd(ofAsset bool) *cobra.Command {
	var q engine.TranscriptQuery
	use, short, count := "transcript", "Show what is heard on the timeline, at timeline positions", cobra.NoArgs
	if ofAsset {
		use, short, count = "transcript <asset>", "Show an asset's transcript, at source positions", cobra.ExactArgs(1)
	}
	c := command(use, short, count, func(_ *cobra.Command, args []string) error {
		q.Project = a.project
		if ofAsset {
			q.Asset = args[0]
		}
		v, err := a.eng.Transcript(q)
		if err != nil {
			return err
		}
		if len(v.Missing) > 0 {
			a.warn([]string{"no transcript for " + strings.Join(v.Missing, ", ")})
		}
		return a.emit(v, func(w io.Writer) {
			for _, l := range v.Lines {
				fmt.Fprintf(w, "%s  frames %d-%d  %s%s\n", l.Timecode, l.Start, l.End, l.Clip+strings.Repeat(" ", min(1, len(l.Clip))), l.Text)
				for _, x := range l.Words {
					fmt.Fprintf(w, "    %d-%d  %s  %.2f\n", x.Start, x.End, x.Text, x.Confidence)
				}
			}
			if v.Next != "" {
				fmt.Fprintf(w, "continue with --from %s\n", v.Next)
			}
		})
	})
	f := c.Flags()
	if !ofAsset {
		f.StringVar(&q.Sequence, "sequence", "", "sequence id (default the first)")
	}
	f.BoolVar(&q.Words, "words", false, "include every word with its position and confidence")
	f.StringVar(&q.From, "from", "", "only lines that start here or later")
	f.StringVar(&q.To, "to", "", "only lines that start before this")
	f.IntVar(&q.Limit, "limit", 200, "lines to show at most")
	return c
}

// sheetCmd makes a contact sheet of a source, or of the timeline.
func (a *app) sheetCmd(ofAsset bool) *cobra.Command {
	var r engine.SheetRequest
	use, short, count := "contact-sheet", "Show frames of the edited timeline on one image, with timecodes", cobra.NoArgs
	if ofAsset {
		use, short, count = "contact-sheet <asset-or-file>", "Show frames of a source on one image, with timecodes", cobra.ExactArgs(1)
	}
	c := command(use, short, count, func(c *cobra.Command, args []string) error {
		r.Project = a.project
		if ofAsset {
			r.Asset = args[0]
		}
		v, err := a.eng.ContactSheet(c.Context(), r)
		if err != nil {
			return err
		}
		a.warn(v.Warnings)
		return a.emit(v, func(w io.Writer) {
			for _, x := range v.Cells {
				fmt.Fprintf(w, "%3d  %s  frame %d  %s\n", x.Number, x.Timecode, x.Frame, strings.Join(x.Clips, " "))
			}
			fmt.Fprintln(w, v.Path)
		})
	})
	f := c.Flags()
	if !ofAsset {
		f.StringVar(&r.Sequence, "sequence", "", "sequence id (default the first)")
	}
	f.StringVarP(&r.Output, "output", "o", "", "image to write, .jpg or .png")
	f.StringSliceVar(&r.At, "at", nil, "exact positions, such as 1s,2.5s,90f, instead of a range")
	f.StringVar(&r.From, "from", "", "start of the range (default the beginning)")
	f.StringVar(&r.To, "to", "", "end of the range, exclusive (default the end)")
	f.IntVar(&r.Count, "count", 0, "frames, evenly spread, at most 48 (default 12)")
	f.BoolVar(&r.Shots, "shots", false, "one frame from the middle of every shot instead of a count")
	f.IntVar(&r.Columns, "columns", 4, "pictures in a row")
	f.IntVar(&r.Width, "width", 320, "width of each picture")
	f.StringVar(&r.Dir, "frames-dir", "", "also write each picture as a PNG into this directory")
	f.BoolVar(&r.Overwrite, "overwrite", false, "replace existing files")
	c.MarkFlagRequired("output")
	return c
}

func (a *app) checkCmd() *cobra.Command {
	var r engine.CheckRequest
	c := command("check", "Find technical problems in the edit: gaps, black, frozen or silent parts, clipping, lost sync, unreadable text", cobra.NoArgs, func(c *cobra.Command, _ []string) error {
		r.Project = a.project
		v, err := a.eng.Check(c.Context(), r)
		if err != nil {
			return err
		}
		return a.emit(v, func(w io.Writer) {
			for _, f := range v.Findings {
				at := f.Timecode
				if at == "" {
					at = "-"
				}
				fmt.Fprintf(w, "%-7s %-11s %s: %s", f.Severity, at, f.Code, f.Message)
				if ids := append(append(append([]string{}, f.Clips...), f.Cues...), f.Assets...); len(ids) > 0 {
					fmt.Fprintf(w, " [%s]", strings.Join(ids, " "))
				}
				fmt.Fprintln(w)
				if f.Hint != "" {
					fmt.Fprintln(w, "        "+f.Hint)
				}
			}
			for code, n := range v.Omitted {
				fmt.Fprintf(w, "and %d more of %s\n", n, code)
			}
			if l := v.Loudness; l != nil && l.IntegratedLufs != nil && l.TruePeakDb != nil {
				fmt.Fprintf(w, "loudness %.1f LUFS, peak %.1f dBFS\n", *l.IntegratedLufs, *l.TruePeakDb)
			}
			fmt.Fprintf(w, "%d errors, %d warnings\n", v.Errors, v.Warnings)
		})
	})
	c.Flags().StringVar(&r.Sequence, "sequence", "", "sequence id (default the first)")
	c.Flags().StringVar(&r.From, "from", "", "start of the range to check")
	c.Flags().StringVar(&r.To, "to", "", "end of the range, exclusive")
	c.Flags().StringVar(&r.File, "file", "", "check this export of the sequence instead of rendering a draft")
	return c
}
