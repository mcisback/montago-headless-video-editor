package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/docs"
	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/engine"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
)

func instructions(t *testing.T, args ...string) string {
	t.Helper()
	var out, errw bytes.Buffer
	if code := Run(context.Background(), append([]string{"agent-instructions"}, args...), nil, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	return out.String()
}

func TestInstructionsAreComplete(t *testing.T) {
	t.Setenv("PATH", "") // must not need FFmpeg
	all := instructions(t)
	for _, topic := range instructionTopics {
		part := instructions(t, topic.name)
		if !strings.Contains(all, part) {
			t.Errorf("topic %s is missing from the whole", topic.name)
		}
	}
	for _, o := range engine.Ops() {
		if !strings.Contains(all, "\n"+o.Name+": ") {
			t.Errorf("no operation %s", o.Name)
		}
	}
	for _, s := range effects.List() {
		if !strings.Contains(all, "\n"+s.Type+" ("+s.Kind+"): ") {
			t.Errorf("no effect %s", s.Type)
		}
	}
	for _, p := range render.Presets() {
		if !strings.Contains(all, "\n"+p.Name+": ") {
			t.Errorf("no preset %s", p.Name)
		}
	}
	var v struct {
		OK   bool
		Data struct{ Instructions string }
	}
	if err := json.Unmarshal([]byte(instructions(t, "--json")), &v); err != nil || !v.OK || v.Data.Instructions != all {
		t.Errorf("--json: %v", err)
	}
	fails(t, t.TempDir(), 2, "usage", "agent-instructions", "nonsense")
}

// Every command in the guide must exist, with its flags and argument count.
func TestInstructionCommandsExist(t *testing.T) {
	var lines []string
	for _, block := range regexp.MustCompile("(?s)```bash\n(.*?)```").FindAllStringSubmatch(docs.Agent, -1) {
		lines = append(lines, strings.Split(strings.TrimSpace(block[1]), "\n")...)
	}
	for _, m := range regexp.MustCompile("`(montago [a-z]+[^`]*)`").FindAllStringSubmatch(docs.Agent, -1) {
		lines = append(lines, strings.ReplaceAll(m[1], "\n", " "))
	}
	if len(lines) < 25 {
		t.Fatalf("found only %d commands", len(lines))
	}
	quoted := regexp.MustCompile(`'[^']*'|\S+`)
	for _, line := range lines {
		var args []string
		for _, f := range quoted.FindAllString(line, -1)[1:] {
			args = append(args, strings.Trim(f, "'"))
		}
		root := (&app{}).root()
		c, rest, err := root.Find(args)
		if err == nil && c == root {
			err = os.ErrNotExist
		}
		if err == nil {
			err = c.ParseFlags(rest)
		}
		if err == nil && len(rest) > 0 && !c.HasSubCommands() { // a bare name in a sentence is fine
			err = c.Args(c, c.Flags().Args())
		}
		if err == nil && c.HasSubCommands() && len(c.Flags().Args()) > 0 {
			err = unknown(c, c.Flags().Args())
		}
		if err != nil {
			t.Errorf("%s: %v", line, err)
		}
	}
}

// Every example edit must apply to a new project and render.
func TestInstructionExamplesWork(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	footage(t, src, "a.mp4", "8")
	footage(t, src, "b.mp4", "8")
	for _, args := range [][]string{{"-i", "sine=d=10", "music.wav"}, {"-i", "color=red:s=64x64", "-frames:v", "1", "logo.png"}} {
		cmd := exec.Command("ffmpeg", append([]string{"-v", "error", "-nostdin", "-f", "lavfi"}, args...)...)
		cmd.Dir = src
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	}
	blocks := regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(docs.Agent, -1)
	if len(blocks) < 13 {
		t.Fatalf("found only %d examples", len(blocks))
	}
	for _, block := range blocks {
		name, _, _ := strings.Cut(docs.Agent[strings.LastIndex(docs.Agent[:strings.Index(docs.Agent, block[1])], "### ")+4:], "\n")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			ok(t, dir, "project", "init", "x", "--resolution", "320x180", "--fps", "30")
			for _, f := range []string{"a.mp4", "b.mp4", "music.wav", "logo.png"} {
				ok(t, dir, "media", "import", filepath.Join(src, f))
			}
			os.WriteFile(filepath.Join(dir, "edit.json"), []byte(block[1]), 0o644)
			ok(t, dir, "transaction", "apply", "edit.json")
			ok(t, dir, "render", "--from", "1s", "--to", "2s", "--preset", "draft", "--output", "x.mp4")
		})
	}
}
