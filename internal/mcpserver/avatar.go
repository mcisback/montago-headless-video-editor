package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mcisback/montago-headless-video-editor/internal/actor"
	"github.com/mcisback/montago-headless-video-editor/internal/engine"
)

type actorArgs struct {
	projectArg
	Scope string `json:"scope,omitempty" jsonschema:"actor library: project or user; default both, the project first"`
	Actor string `json:"actor" jsonschema:"actor id or name"`
}

func (a actorArgs) query() engine.ActorQuery {
	return engine.ActorQuery{Project: a.Project, Scope: a.Scope, Actor: a.Actor}
}

type pictureArgs struct {
	Picture string     `json:"picture" jsonschema:"picture file in the workspace"`
	Crop    *actor.Box `json:"crop,omitempty" jsonschema:"use only this part, in pixels"`
	Face    int        `json:"face,omitempty" jsonschema:"use head and shoulders of this person, counted from the left as avatar_faces shows"`
	Role    string     `json:"role,omitempty" jsonschema:"face (default), full_body, pose, expression, costume; or mouth_open, mouth_half, eyes_closed: drawings of the same picture for the mouth-poses provider"`
	Label   string     `json:"label,omitempty" jsonschema:"name for choosing the picture, such as winter-coat"`
}

func (a pictureArgs) request() engine.PictureRequest {
	return engine.PictureRequest{File: a.Picture, Crop: a.Crop, Face: a.Face, Role: a.Role, Label: a.Label}
}

func (s *server) addAvatarTools() {
	type addArgs struct {
		projectArg
		Scope string `json:"scope,omitempty" jsonschema:"project (default) or user"`
		pictureArgs
		engine.ActorChanges
	}
	tool(s, "avatar_add", "Alpha. Register a virtual actor from a picture. Works offline. If the picture shows several people, choose one with face or crop. State likeness only as the user told you.", false, func(_ context.Context, a addArgs) (any, error) {
		p := a.request()
		p.Label = ""
		return s.eng.AddActor(engine.ActorAdd{Project: a.Project, Scope: a.Scope, Picture: p, ActorChanges: a.ActorChanges})
	})
	type listArgs struct {
		projectArg
		Scope string `json:"scope,omitempty" jsonschema:"project or user; default both"`
	}
	tool(s, "avatar_list", "List virtual actors.", true, func(_ context.Context, a listArgs) (any, error) { return s.eng.Actors(a.Project, a.Scope) })
	type inspectArgs struct {
		actorArgs
		Version int `json:"version,omitempty" jsonschema:"an earlier version; default the current one"`
	}
	tool(s, "avatar_inspect", "Show an actor's description, pictures, voice and rights, with an image of all its pictures in order.", true, func(_ context.Context, a inspectArgs) (any, error) {
		q := a.query()
		q.Version = a.Version
		v, jpeg, err := s.eng.ActorSheet(q)
		if err != nil {
			return nil, err
		}
		r := reply(v)
		r.Content = append(r.Content, &mcp.ImageContent{Data: jpeg, MIMEType: "image/jpeg"})
		return r, nil
	})
	type updateArgs struct {
		actorArgs
		engine.ActorChanges
	}
	tool(s, "avatar_update", "Change an actor. This makes a new version; earlier ones are kept.", false, func(_ context.Context, a updateArgs) (any, error) {
		return s.eng.UpdateActor(a.query(), a.ActorChanges)
	})
	mcp.AddTool(s.Server, &mcp.Tool{Name: "avatar_remove", Description: "Delete an actor with all its versions and pictures. This cannot be undone: do it only when the user asked for it. Generated footage stays.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(false)}},
		func(_ context.Context, _ *mcp.CallToolRequest, a actorArgs) (*mcp.CallToolResult, any, error) {
			v, err := s.eng.RemoveActor(a.query())
			if err != nil {
				return failure(err), nil, nil
			}
			return reply(map[string]string{"id": v.ID, "name": v.Name}), nil, nil
		})
	type refArgs struct {
		actorArgs
		pictureArgs
		Primary bool `json:"primary,omitempty" jsonschema:"animate this picture by default"`
	}
	tool(s, "avatar_reference_add", "Add a picture to an actor: another angle, a costume, or an open mouth.", false, func(_ context.Context, a refArgs) (any, error) {
		return s.eng.AddReference(a.query(), a.request(), a.Primary)
	})
	type editArgs struct {
		actorArgs
		Reference string `json:"reference" jsonschema:"picture id or label"`
		Remove    bool   `json:"remove,omitempty" jsonschema:"take the picture out instead; earlier versions keep it"`
	}
	tool(s, "avatar_reference_update", "Make a picture the one that is animated by default, or remove it.", false, func(_ context.Context, a editArgs) (any, error) {
		return s.eng.EditReference(a.query(), a.Reference, a.Remove)
	})
	type voiceArgs struct {
		actorArgs
		Provider      string             `json:"provider,omitempty" jsonschema:"speech provider, see provider_list; empty removes the voice"`
		Voice         string             `json:"voice,omitempty" jsonschema:"the provider's name or id of the voice"`
		Model         string             `json:"model,omitempty" jsonschema:"the provider's model"`
		Language      string             `json:"language,omitempty" jsonschema:"language code, such as en"`
		Settings      map[string]float64 `json:"settings,omitempty" jsonschema:"the provider's settings, such as rate"`
		Pronunciation map[string]string  `json:"pronunciation,omitempty" jsonschema:"what to say for a word, such as SQL: sequel"`
	}
	tool(s, "avatar_voice_set", "Set who speaks for an actor.", false, func(_ context.Context, a voiceArgs) (any, error) {
		if a.Provider == "" {
			return s.eng.SetVoice(a.query(), nil)
		}
		return s.eng.SetVoice(a.query(), &actor.Voice{Provider: a.Provider, Voice: a.Voice, Model: a.Model, Language: a.Language, Settings: a.Settings, Pronunciation: a.Pronunciation})
	})
	type facesArgs struct {
		Picture string `json:"picture" jsonschema:"picture file in the workspace"`
	}
	tool(s, "avatar_faces", "Find the people in a picture and show them marked; as many dots as the number of the face, counted from the left.", true, func(_ context.Context, a facesArgs) (any, error) {
		v, err := s.eng.FindFaces(a.Picture, "", false)
		if err != nil {
			return nil, err
		}
		r := reply(v)
		r.Content = append(r.Content, &mcp.ImageContent{Data: v.JPEG, MIMEType: "image/jpeg"})
		return r, nil
	})
	type speakArgs struct {
		projectArg
		engine.SpeakRequest
		DryRun      bool `json:"dryRun,omitempty" jsonschema:"check the request and show which providers it would use and what it would send, without generating"`
		WaitSeconds *int `json:"waitSeconds,omitempty" jsonschema:"wait up to this long, at most 50, for the job to finish; default 45"`
	}
	tool(s, "avatar_speak", "Alpha. Generate footage of an actor who says a text, or whose lips follow a recording, and add it to the project as an asset. Place it with clip_add. Returns a job; if it is still running, follow it with render_status. Generation can take minutes.", false, func(ctx context.Context, a speakArgs) (any, error) {
		r := a.SpeakRequest
		r.Project = a.projectArg.Project
		if a.DryRun {
			return s.eng.PlanSpeech(ctx, r)
		}
		j, err := s.jobs.Speak(ctx, r)
		return s.follow(ctx, a.projectArg.Project, j, err, a.WaitSeconds)
	})
	tool(s, "provider_list", "Show the programs and services that generate speech and footage: abilities, limits, license, whether they are ready, and which are preferred. Only the user can set up providers and allow external services.", true, func(_ context.Context, a projectArg) (any, error) {
		return s.eng.ListProviders(a.Project)
	})
	tool(s, "job_list", "List the project's background jobs, newest first.", true, func(_ context.Context, a projectArg) (any, error) {
		if _, _, err := s.eng.Load(a.Project); err != nil {
			return nil, err
		}
		l, err := s.jobs.List(a.Project)
		return map[string]any{"jobs": l}, err
	})
}
