// Command sdk joins two files with a dissolve:
//
//	go run ./examples/sdk first.mp4 second.mp4 output.mp4
//
// The project is created in a new temporary directory, which is kept.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/mcisback/montago-headless-video-editor/pkg/montago"
)

func main() {
	if len(os.Args) != 4 {
		log.Fatal("usage: sdk first second output")
	}
	if err := run(context.Background(), os.Args[1], os.Args[2], os.Args[3]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, first, second, output string) error {
	dir, err := os.MkdirTemp("", "montago-sdk-")
	if err != nil {
		return err
	}
	p, err := montago.NewProject(montago.ProjectOptions{Name: "Demo", Path: dir,
		Width: 1280, Height: 720, FPS: montago.Rational{Num: 30, Den: 1}})
	if err != nil {
		return err
	}
	assets, err := p.ImportMedia(ctx, first, second)
	if err != nil {
		return err
	}
	track, err := p.AddTrack(ctx, montago.TrackAdd{Type: "video"})
	if err != nil {
		return err
	}
	var ids []string
	for _, a := range assets {
		c, err := p.AddClip(ctx, montago.ClipAdd{Asset: a.ID, Track: track, In: "1s", Duration: "2s"})
		if err != nil {
			return err
		}
		ids = append(ids, c[0].ID)
	}
	if _, err := p.AddTransition(ctx, montago.TransitionAdd{From: ids[0], To: ids[1], Type: "dissolve", Duration: "1s"}); err != nil {
		return err
	}
	r, err := p.Render(ctx, montago.RenderOptions{Output: montago.Output{Path: output}})
	if err != nil {
		return err
	}
	fmt.Printf("%s: %d frames (project: %s)\n", r.Path, r.Frames, p.Path())
	return nil
}
