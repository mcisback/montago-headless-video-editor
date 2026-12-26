package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mcisback/montago-headless-video-editor/internal/engine"
)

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
