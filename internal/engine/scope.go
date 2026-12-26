package engine

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"

	"github.com/mcisback/montago-headless-video-editor/internal/color"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

// ScopeResult holds the levels of a frame. PNG is the drawn scope.
type ScopeResult struct {
	Kind     string       `json:"kind"`
	At       string       `json:"at"`
	Levels   color.Levels `json:"levels"`
	Path     string       `json:"path,omitempty"`
	Warnings []string     `json:"warnings,omitempty"`
	PNG      []byte       `json:"-"`
}

// Scope renders a frame and draws a measuring scope of it, saved if output is set.
func (e *Engine) Scope(ctx context.Context, projectPath, sequence, at, kind, output string, overwrite bool) (*ScopeResult, error) {
	s, err := e.Store(projectPath)
	if err != nil {
		return nil, err
	}
	res := &ScopeResult{Kind: kind, At: at}
	if output != "" {
		if res.Path, err = e.Path(output); err != nil {
			return nil, err
		}
		if filepath.Ext(res.Path) != ".png" {
			return nil, errs.New(errs.Usage, "scopes are written as .png, not %q", output)
		}
		if _, err := os.Lstat(res.Path); err == nil && !overwrite {
			return nil, errs.New(errs.Conflict, "%s already exists", res.Path).WithHint("set overwrite to replace it")
		}
	}
	if err := os.MkdirAll(s.StateDir(), 0o755); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(s.StateDir(), "scope-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	frame, err := e.ExportFrame(ctx, projectPath, sequence, at, filepath.Join(dir, "frame.png"), false)
	if err != nil {
		return nil, err
	}
	res.Warnings = frame.Warnings
	f, err := os.Open(frame.Path)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(f)
	f.Close()
	if err != nil {
		return nil, err
	}
	res.Levels = color.Measure(img)
	scope, err := color.Scope(img, kind)
	if err != nil {
		return nil, errs.New(errs.Usage, "%s", err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, scope); err != nil {
		return nil, err
	}
	res.PNG = buf.Bytes()
	if res.Path != "" {
		return res, project.WriteAtomic(res.Path, res.PNG)
	}
	return res, nil
}
