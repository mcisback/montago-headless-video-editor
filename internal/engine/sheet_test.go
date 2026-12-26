package engine

import (
	"bytes"
	"context"
	"image/jpeg"
	"slices"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

func TestContactSheet(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.talk()
	r.do("timeline_remove_ranges", RemoveRangesArgs{Ranges: []string{"30f-90f"}})
	ctx := context.Background()
	shown := func(q SheetRequest) (got []int) {
		t.Helper()
		q.Dir, q.Width, q.Overwrite = "frames", tw, true
		v, err := r.eng.ContactSheet(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(v.JPEG))
		if err != nil || img.Bounds().Dx() != v.Columns*tw {
			t.Errorf("sheet %v %v", img.Bounds(), err)
		}
		for i, c := range v.Cells {
			got = append(got, numbers(r.rgb(c.Path))...)
			// The sheet shows the same picture in the numbered cell.
			x0, y0 := i%v.Columns*tw, i/v.Columns*(th+tw/14)
			n := 0
			for b := range 10 {
				if y, _, _, _ := img.At(x0+b*32+16, y0+th/2).RGBA(); y > 0x8000 {
					n |= 1 << b
				}
			}
			if n != got[i] {
				t.Errorf("cell %d shows %d, not %d", c.Number, n, got[i])
			}
		}
		return got
	}
	equal(t, "source", shown(SheetRequest{Asset: "talk.mkv", At: []string{"5f", "100f", "179f"}}), []int{5, 100, 179})
	equal(t, "file", shown(SheetRequest{Asset: "p.mp4", From: "1s", To: "2s", Count: 3}), []int{35, 45, 55})
	equal(t, "timeline", shown(SheetRequest{At: []string{"5f", "40f"}}), []int{5, 100})
	equal(t, "shots", shown(SheetRequest{Shots: true}), []int{15, 135})
	v, err := r.eng.ContactSheet(ctx, SheetRequest{Output: "s.png", Count: 1})
	if err != nil || len(v.Cells) != 1 || !slices.Equal(v.Cells[0].Clips, []string{"clip_003"}) {
		t.Errorf("%+v %v", v, err)
	}
	for _, x := range []struct {
		code errs.Code
		q    SheetRequest
	}{{errs.Conflict, SheetRequest{Output: "s.png"}}, {errs.Usage, SheetRequest{Output: "s.gif"}}, {errs.Usage, SheetRequest{Count: 99}},
		{errs.Validation, SheetRequest{At: []string{"9s"}}}, {errs.NotFound, SheetRequest{Asset: "nope.mp4"}}} {
		if _, err := r.eng.ContactSheet(ctx, x.q); err == nil || errs.From(err).Code != x.code {
			t.Errorf("%+v: %v", x.q, err)
		}
	}
}
