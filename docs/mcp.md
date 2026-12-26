# MCP server

```bash
montago mcp serve --workspace /path/to/videos                    # stdio
montago mcp serve --transport http --listen 127.0.0.1:8765 ...   # http://127.0.0.1:8765/mcp
```

## Security

- All paths, including asset paths inside project files, must resolve inside the
  workspace after following symlinks.
- There is no shell or raw FFmpeg access. Playlist formats, which can refer to
  other files and URLs, are refused.
- HTTP refuses to listen beyond loopback unless `MONTAGO_MCP_TOKEN` is set; the
  token is then required as `Authorization: Bearer ...`. There is no TLS: use a
  reverse proxy for remote access.
- Clients see the actors of the project. `--user-actors` adds the user's own library.
- Clients cannot set up providers or permit an external service to receive data. Only
  the user can, with `montago provider`.

## Tools

Every edit in `montago transaction ops` is a tool of the same name, with two more
arguments: `project` and `dryRun`. The others are:

| Tool | Purpose |
|---|---|
| `project_create`, `project_inspect`, `project_validate`, `project_undo`, `project_redo` | Projects |
| `timeline_inspect`, `effect_list` | Discovery |
| `media_inspect`, `media_analyze` | Files; analysis returns frames usable as in and out points |
| `contact_sheet` | Returns frames of a source or of the timeline on one image, with their times |
| `media_transcribe` | Recognizes speech with the local Whisper, as a job |
| `transcript_inspect` | What is said in a source, or heard on the timeline, with positions |
| `caption_list`, `caption_export` | Captions |
| `transaction_apply` | Several edits as one revision |
| `render_plan`, `render_start`, `render_status`, `render_cancel` | Background renders |
| `render_export_frame` | Returns a frame as an image |
| `render_scope` | Levels of a frame, and a waveform, parade, vectorscope or histogram as an image |
| `render_check` | Finds technical problems in the edit or in an export, as a job |
| `avatar_add`, `avatar_list`, `avatar_inspect`, `avatar_update`, `avatar_remove` | [Virtual actors](avatars.md); inspecting returns their pictures |
| `avatar_faces`, `avatar_reference_add`, `avatar_reference_update`, `avatar_voice_set` | People in a picture; an actor's pictures and voice |
| `avatar_speak` | Generates footage of an actor speaking, as a job; `dryRun` shows what would be used and sent |
| `provider_list`, `job_list` | What can generate media; background jobs |

Failures set `isError` and return `{"error":{"code","message","hint"}}`.

`render_start` works on a snapshot, so editing can continue. `render_status`
can wait up to 50 s. `media_transcribe`, `render_check` and `avatar_speak` wait for their own result
for 45 s by default; after that, follow them with `render_status` too, and stop them with
`render_cancel`. Jobs belong to the server process: when it exits, they are
canceled, and a job whose process died is reported as `interrupted`.

Resources (`montago://project`, `timeline`, `media`, `jobs`, `effects`,
`transitions`, `presets`, `schema/project`, `docs/editing`) describe the default
project, `montago.json` in the workspace. Prompts: `remove_silence`,
`edit_podcast`, `vertical_video`, `social_video`, `add_subtitles`, `assemble_storyboard`.

Montago contains no language model and does not interpret instructions. Every tool does
one documented thing; deciding what to do is up to the agent.
