// Package ffmpeg runs FFmpeg and FFprobe with argument vectors, never a shell.
package ffmpeg

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

// Tools locates the binaries and caches what this FFmpeg build can do.
type Tools struct {
	FFmpeg, FFprobe string

	once     sync.Once
	version  string
	filters  map[string]bool
	encoders map[string]bool
	err      error
}

// Find uses MONTAGO_FFMPEG and MONTAGO_FFPROBE, then PATH. Missing binaries are
// reported on first use, so commands that do not need them still work.
func Find() *Tools {
	get := func(env, name string) string {
		if v := os.Getenv(env); v != "" {
			// Renders run in another directory, so a relative path must be fixed now.
			if abs, err := filepath.Abs(v); err == nil && strings.ContainsAny(v, `/\`) {
				return abs
			}
			return v
		}
		return name
	}
	return &Tools{FFmpeg: get("MONTAGO_FFMPEG", "ffmpeg"), FFprobe: get("MONTAGO_FFPROBE", "ffprobe")}
}

// tail keeps the last bytes written, for error messages.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 8192 {
		t.b = append(t.b[:0], t.b[len(t.b)-4096:]...)
	}
	return len(p), nil
}

// Exec runs a binary, streaming stdout and stderr to the given writers.
func Exec(ctx context.Context, bin string, args []string, stdout, stderr io.Writer) error {
	return ExecIn(ctx, "", bin, args, stdout, stderr)
}

// ExecIn is Exec with a working directory.
func ExecIn(ctx context.Context, dir, bin string, args []string, stdout, stderr io.Writer) error {
	return execFrom(ctx, dir, bin, args, nil, stdout, stderr)
}

func execFrom(ctx context.Context, dir, bin string, args []string, stdin *os.File, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	if stdin != nil { // a nil *os.File must not become a non-nil io.Reader
		cmd.Stdin = stdin
	}
	if runtime.GOOS != "windows" {
		// Interrupt lets FFmpeg close files; WaitDelay kills it if it hangs.
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	}
	cmd.WaitDelay = 5 * time.Second
	last := &tail{}
	cmd.Stdout = stdout
	cmd.Stderr = last
	if stderr != nil {
		cmd.Stderr = io.MultiWriter(last, stderr)
	}
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return errs.New(errs.Unsupported, "%s was not found", bin).
			WithHint("install FFmpeg 6 or later, or set MONTAGO_FFMPEG and MONTAGO_FFPROBE")
	}
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(last.b)), "\n")
		e := errs.New(errs.Render, "%s failed: %s", bin, err)
		e.Details = lines[max(0, len(lines)-8):]
		return e
	}
	return nil
}

// Base are the flags every ffmpeg invocation starts with.
func Base(level string) []string {
	return []string{"-hide_banner", "-nostdin", "-nostats", "-loglevel", level}
}

// Input returns the flags that open a local file and nothing else.
func Input(path string, opts ...string) []string {
	return append(append([]string{"-protocol_whitelist", "file"}, opts...), "-i", "file:"+path)
}

// RunProgress runs ffmpeg and reports the number of output frames and the output
// time in microseconds as it advances. stdin may be nil.
func (t *Tools) RunProgress(ctx context.Context, dir string, args []string, stdin *os.File, report func(frame, micros int64)) error {
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		var frame, us int64
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			k, v, _ := strings.Cut(sc.Text(), "=")
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			switch {
			case k == "frame" && err == nil:
				frame = n
			case k == "out_time_us" && err == nil:
				us = n
			case k == "progress" && report != nil:
				report(frame, us)
			}
		}
		io.Copy(io.Discard, pr)
	}()
	err := execFrom(ctx, dir, t.FFmpeg, append([]string{"-progress", "pipe:1"}, args...), stdin, pw, nil)
	pw.Close()
	<-done
	return err
}

var listRE = regexp.MustCompile(`^\s*[A-Z.|]{2,6}\s+([A-Za-z0-9_-]+)\s`)

func (t *Tools) load() error {
	t.once.Do(func() {
		run := func(arg string) string {
			var b bytes.Buffer
			if err := Exec(context.Background(), t.FFmpeg, []string{"-hide_banner", arg}, &b, nil); err != nil && t.err == nil {
				t.err = err
			}
			return b.String()
		}
		parse := func(s string) map[string]bool {
			m := map[string]bool{}
			for _, l := range strings.Split(s, "\n") {
				if g := listRE.FindStringSubmatch(l); g != nil {
					m[g[1]] = true
				}
			}
			return m
		}
		if f := strings.Fields(run("-version")); len(f) > 2 {
			t.version = f[2]
		}
		t.filters, t.encoders = parse(run("-filters")), parse(run("-encoders"))
	})
	return t.err
}

func (t *Tools) Version() (string, error) { err := t.load(); return t.version, err }

// Major is the major version, or 0 for unversioned development builds.
func (t *Tools) Major() int {
	t.load()
	n, _ := strconv.Atoi(strings.SplitN(strings.TrimPrefix(t.version, "n"), ".", 2)[0])
	return n
}

func (t *Tools) RequireFilters(names ...string) error {
	if err := t.load(); err != nil {
		return err
	}
	for _, n := range names {
		if !t.filters[n] {
			return errs.New(errs.Unsupported, "this FFmpeg build has no %q filter", n).WithHint("run montago doctor")
		}
	}
	return nil
}

func (t *Tools) HasEncoder(name string) bool { return t.load() == nil && t.encoders[name] }
func (t *Tools) HasFilter(name string) bool  { return t.load() == nil && t.filters[name] }
