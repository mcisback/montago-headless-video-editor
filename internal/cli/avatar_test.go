package cli

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/actor/actortest"
)

func TestAvatar(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MONTAGO_HOME", t.TempDir())
	footage(t, dir, "a.mp4", "1") // skips without FFmpeg
	actortest.Files(t, dir)
	ok(t, dir, "project", "init", "test")
	ok(t, dir, "avatar", "add", "robot.png", "--name", "Robo", "--face-type", "other", "--description", "A robot", "--appearance", "color=grey")
	ok(t, dir, "avatar", "reference", "add", "Robo", "robot_open.png", "--role", "mouth_open", "--label", "open")
	fails(t, dir, 9, "forbidden", "avatar", "speak", "Robo", "--audio", "voice.wav")
	fails(t, dir, 2, "usage", "avatar", "update", "Robo", "--likeness", "authorized")
	ok(t, dir, "avatar", "update", "Robo", "--likeness", "authorized", "--consent", "release form 7")
	fails(t, dir, 2, "usage", "avatar", "voice", "set", "Robo", "--provider", "ditto")
	fails(t, dir, 5, "conflict", "avatar", "reference", "remove", "Robo", "ref_1")
	fails(t, dir, 2, "usage", "avatar", "add", "robot.png", "--name", "B", "--crop", "1,2,3")

	var plan struct {
		Animation struct{ Provider, Reason string }
		Frames    int
	}
	json.Unmarshal(ok(t, dir, "avatar", "speak", "Robo", "--audio", "voice.wav", "--dry-run"), &plan)
	if plan.Animation.Provider != "mouth-poses" || plan.Frames != 50 {
		t.Errorf("%+v", plan)
	}
	var r struct {
		Asset struct {
			ID        string
			Generated struct{ Actor struct{ Version int } }
		}
		Cached bool
	}
	json.Unmarshal(ok(t, dir, "avatar", "speak", "Robo", "--audio", "voice.wav", "-o", "talk.mp4"), &r)
	if r.Asset.Generated.Actor.Version != 3 || r.Cached {
		t.Errorf("%+v", r)
	}
	ok(t, dir, "track", "add", "--type", "video", "--id", "V1")
	ok(t, dir, "clip", "add", r.Asset.ID, "--track", "V1")
	ok(t, dir, "render", "--output", "out.mp4")

	var jobs struct {
		Jobs []struct{ ID, Kind, State string }
	}
	json.Unmarshal(ok(t, dir, "job", "list"), &jobs)
	if len(jobs.Jobs) != 1 || jobs.Jobs[0].State != "succeeded" {
		t.Errorf("%+v", jobs)
	}
	ok(t, dir, "job", "status", jobs.Jobs[0].ID)

	ok(t, dir, "avatar", "export", "Robo", "-o", "robo.zip")
	ok(t, dir, "avatar", "import", "robo.zip", "--scope", "user")
	ok(t, dir, "avatar", "inspect", "Robo", "-o", "sheet.jpg", "--version", "2")
	ok(t, dir, "avatar", "remove", "Robo")
	ok(t, dir, "avatar", "remove", "Robo")
	fails(t, dir, 4, "not_found", "avatar", "inspect", "Robo")

	ok(t, dir, "provider", "list")
	ok(t, dir, "provider", "prefer", "talking", "mouth-poses")
	ok(t, dir, "provider", "prefer", "talking", "ditto", "--in-project")
	fails(t, dir, 2, "usage", "provider", "configure", "elevenlabs", "key=x")
	// The library works without a project.
	ok(t, t.TempDir(), "avatar", "add", filepath.Join(dir, "robot.png"), "--name", "Alone", "--face-type", "other")
}
