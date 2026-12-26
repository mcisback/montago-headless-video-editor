package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mcisback/montago-headless-video-editor/internal/engine"
)

type client struct {
	t *testing.T
	*mcp.ClientSession
}

func workspace(t *testing.T) (string, *mcp.Server) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=6", "-f", "lavfi", "-i", "sine=d=6",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", filepath.Join(dir, "a.mp4")).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, b)
	}
	eng, err := engine.NewConfined(dir)
	if err != nil {
		t.Fatal(err)
	}
	jobs := engine.NewJobs(eng, 1)
	t.Cleanup(jobs.Close)
	return dir, New(eng, jobs, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func connect(t *testing.T, tr mcp.Transport) *client {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return &client{t, cs}
}

func (c *client) raw(name string, args map[string]any) (*mcp.CallToolResult, map[string]any) {
	c.t.Helper()
	r, err := c.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		c.t.Fatalf("%s: %v", name, err)
	}
	m, _ := r.StructuredContent.(map[string]any)
	return r, m
}

func (c *client) call(name string, args map[string]any) map[string]any {
	c.t.Helper()
	r, m := c.raw(name, args)
	if r.IsError {
		b, _ := json.Marshal(r.Content)
		c.t.Fatalf("%s: %s", name, b)
	}
	return m
}

func (c *client) fails(code, name string, args map[string]any) {
	c.t.Helper()
	r, m := c.raw(name, args)
	e, _ := m["error"].(map[string]any)
	if !r.IsError || e["code"] != code {
		c.t.Errorf("%s: error %v, content %v; want %s", name, r.IsError, m, code)
	}
}

type obj = map[string]any

// workflow is the first milestone, over MCP.
func workflow(t *testing.T, c *client, dir string) {
	c.call("project_create", obj{"name": "demo", "width": 320, "height": 180})
	c.call("media_import", obj{"paths": []string{"a.mp4"}})
	c.call("track_add", obj{"type": "video"})
	c.call("track_add", obj{"type": "audio"})
	c.call("transaction_apply", obj{"operations": []obj{
		{"op": "clip_add", "args": obj{"asset": "a.mp4", "track": "V1", "audioTrack": "A1", "in": "1s", "duration": "1s", "id": "one"}},
		{"op": "clip_add", "args": obj{"asset": "a.mp4", "track": "V1", "audioTrack": "A1", "in": "3s", "duration": "1s", "id": "two"}},
		{"op": "transition_add", "args": obj{"from": "one", "to": "two", "type": "dissolve", "duration": "10f"}},
		{"op": "effect_add", "args": obj{"clip": "two", "type": "transform", "params": obj{"scale": 0.5}}},
	}})
	if v := c.call("timeline_inspect", nil); fmt.Sprint(v["durationFrames"]) != "60" {
		t.Errorf("timeline %v", v)
	}
	c.call("render_plan", obj{"output": "out.mp4"})
	job := c.call("render_start", obj{"output": "out.mp4"})
	done := c.call("render_status", obj{"job": job["id"], "waitSeconds": 30})
	if done["state"] != "succeeded" {
		t.Fatalf("job %v", done)
	}
	b, err := exec.Command("ffprobe", "-v", "error", "-count_frames", "-select_streams", "v", "-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", filepath.Join(dir, "out.mp4")).Output()
	if err != nil || strings.TrimSpace(string(b)) != "60" {
		t.Errorf("rendered %s frames, %v", b, err)
	}
}

func TestInMemory(t *testing.T) {
	t.Parallel()
	dir, s := workspace(t)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	c := connect(t, ct)
	ctx := context.Background()
	workflow(t, c, dir)

	r, info := c.raw("render_export_frame", obj{"at": "1s", "width": 160})
	img, ok := r.Content[len(r.Content)-1].(*mcp.ImageContent)
	if !ok || !strings.HasPrefix(string(img.Data), "\x89PNG") || fmt.Sprint(info["height"]) != "90" {
		t.Errorf("frame: %v %v", info, r.IsError)
	}
	r, info = c.raw("render_scope", obj{"at": "1s", "kind": "parade"})
	if img, ok := r.Content[len(r.Content)-1].(*mcp.ImageContent); !ok || !strings.HasPrefix(string(img.Data), "\x89PNG") || info["levels"] == nil {
		t.Errorf("scope: %v %v", info, r.IsError)
	}
	c.fails("usage", "render_scope", obj{"at": "1s", "kind": "radar"})
	c.fails("forbidden", "media_inspect", obj{"path": "../../etc/passwd"})
	c.fails("forbidden", "render_start", obj{"output": filepath.Join(t.TempDir(), "escape.mp4")})
	c.fails("usage", "clip_split", obj{"clip": "one"})
	c.fails("usage", "clip_split", obj{"clip": "one", "at": "10f", "bogus": 1})
	c.fails("not_found", "clip_split", obj{"clip": "nope", "at": "10f"})
	c.fails("not_found", "render_status", obj{"job": "job_nope"})
	c.fails("usage", "render_status", obj{"job": "../../montago"})
	if v := c.call("clip_split", obj{"clip": "one", "at": "10f", "dryRun": true}); v["dryRun"] != true {
		t.Errorf("dry run %v", v)
	}
	if v := c.call("project_undo", nil); !strings.Contains(v["label"].(string), "transition_add") {
		t.Errorf("undo %v", v)
	}
	c.call("project_redo", nil)

	// Cancel a render that cannot finish quickly.
	c.call("clip_speed", obj{"clip": "two", "speed": "0.1", "ripple": true})
	job := c.call("render_start", obj{"output": "slow.webm", "width": 3840, "height": 2160})
	if v := c.call("render_cancel", obj{"job": job["id"]}); v["state"] != "canceled" {
		t.Errorf("cancel %v", v)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*slow*"))
	hidden, _ := filepath.Glob(filepath.Join(dir, ".slow*"))
	if len(files)+len(hidden) > 0 {
		t.Errorf("cancel left %v %v", files, hidden)
	}

	tools, err := c.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, x := range tools.Tools {
		names[x.Name] = true
		if x.Description == "" {
			t.Errorf("%s has no description", x.Name)
		}
	}
	for _, n := range strings.Fields(`project_create project_inspect project_validate media_import media_inspect media_analyze timeline_inspect track_add clip_add
		clip_trim clip_split clip_move clip_remove effect_add effect_update transition_add audio_normalize render_plan render_start render_status render_cancel
		render_export_frame transaction_apply project_undo project_redo`) {
		if !names[n] {
			t.Errorf("no tool %s", n)
		}
	}
	res, err := c.ListResources(ctx, nil)
	if err != nil || len(res.Resources) < 9 {
		t.Fatalf("resources %v %v", res, err)
	}
	for _, x := range res.Resources {
		if v, err := c.ReadResource(ctx, &mcp.ReadResourceParams{URI: x.URI}); err != nil || v.Contents[0].Text == "" {
			t.Errorf("%s: %v", x.URI, err)
		}
	}
	p, err := c.GetPrompt(ctx, &mcp.GetPromptParams{Name: "remove_silence", Arguments: map[string]string{"source": "a.mp4", "output": "b.mp4"}})
	if err != nil || !strings.Contains(p.Messages[0].Content.(*mcp.TextContent).Text, "source: a.mp4") {
		t.Errorf("prompt %v %v", p, err)
	}
}

func TestStreamableHTTP(t *testing.T) {
	t.Parallel()
	dir, s := workspace(t)
	srv := httptest.NewServer(Handler(s, "secret"))
	t.Cleanup(srv.Close) // after the client's cleanup, which is registered later
	r, err := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without token: %v %v", r, err)
	}
	c := connect(t, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer{}}})
	workflow(t, c, dir)
}

type bearer struct{}

func (bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer secret")
	return http.DefaultTransport.RoundTrip(r)
}

func TestStdioProcess(t *testing.T) {
	t.Parallel()
	dir, _ := workspace(t)
	bin := filepath.Join(t.TempDir(), "montago")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if b, err := exec.Command("go", "build", "-o", bin, "github.com/mcisback/montago-headless-video-editor/cmd/montago").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	workflow(t, connect(t, &mcp.CommandTransport{Command: exec.Command(bin, "mcp", "serve", "--workspace", dir)}), dir)
}

func TestRemoteListenNeedsToken(t *testing.T) {
	if err := Serve(context.Background(), Options{Transport: "http", Listen: "0.0.0.0:0", Workspace: t.TempDir(), Log: io.Discard}); err == nil || !strings.Contains(err.Error(), "without authentication") {
		t.Fatal(err)
	}
}
