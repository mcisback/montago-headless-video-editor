package mcpserver

import (
	"context"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mcisback/montago-headless-video-editor/internal/actor/actortest"
)

func TestAvatarTools(t *testing.T) {
	t.Setenv("MONTAGO_HOME", t.TempDir())
	dir, s := workspace(t)
	actortest.Files(t, dir)
	ct, st := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	c := connect(t, ct)
	c.call("project_create", map[string]any{"name": "x", "width": 320, "height": 180, "frameRate": "25"})
	a := c.call("avatar_add", map[string]any{"picture": "robot.png", "name": "Robo", "faceType": "other", "likeness": "fictional"})
	if a["face"] != "other" || a["scope"] != "project" {
		t.Fatalf("%v", a)
	}
	id := a["id"].(string)
	c.call("avatar_reference_add", map[string]any{"actor": id, "picture": "robot_open.png", "role": "mouth_open"})
	r, _ := c.raw("avatar_inspect", map[string]any{"actor": "Robo"})
	if r.IsError || len(r.Content) != 2 {
		t.Errorf("%+v", r)
	}
	if r, m := c.raw("avatar_speak", map[string]any{"actor": id, "text": "Hi", "speechProvider": "elevenlabs"}); !r.IsError || m["error"].(map[string]any)["code"] != "forbidden" {
		t.Errorf("%v", m)
	}
	if p := c.call("avatar_speak", map[string]any{"actor": id, "audio": "voice.wav", "dryRun": true}); fmt.Sprint(p["frames"]) != "50" {
		t.Errorf("%v", p)
	}
	j := c.call("avatar_speak", map[string]any{"actor": id, "audio": "voice.wav"})
	if j["state"] != "succeeded" {
		t.Fatalf("%v", j)
	}
	asset := j["result"].(map[string]any)["asset"].(map[string]any)
	c.call("track_add", map[string]any{"type": "video", "id": "V1"})
	c.call("clip_add", map[string]any{"asset": asset["id"], "track": "V1"})
	c.call("provider_prefer", map[string]any{"capability": "talking", "provider": "mouth-poses"})
	if l := c.call("provider_list", nil); l["projectPreferences"].(map[string]any)["talking"] != "mouth-poses" {
		t.Errorf("%v", l["projectPreferences"])
	}
	if l := c.call("job_list", nil); len(l["jobs"].([]any)) != 1 {
		t.Errorf("%v", l)
	}
	if f := c.call("avatar_faces", map[string]any{"picture": "robot.png"}); len(f["faces"].([]any)) != 0 {
		t.Errorf("%v", f)
	}
	c.call("avatar_remove", map[string]any{"actor": id})
	if l := c.call("avatar_list", nil); len(l["actors"].([]any)) != 0 {
		t.Errorf("%v", l)
	}
}
