# Montago

**All the power of a professional video editor. None of the UI.**

Montago is a headless, non-linear video editor: a command line, an MCP server
for AI agents and a Go SDK over one editing engine, with projects stored as
plain, diffable JSON.

**Status: early.** Roadmap phases 1-3 work: multitrack editing, compositing,
effects, transitions, audio mixing, undo, transactions, MCP and the SDK. So do
keyframes, titles, captions and color grading, and a review loop for agents: contact
sheets, local transcription, cutting by words or silence, and technical checks. Virtual
actors, in alpha, can speak a text or a recording. Proxies, nested sequences, interchange formats,
and generating music, pictures or other video do **not** exist yet.
[docs/FEATURES.md](docs/FEATURES.md) lists exactly what does.

## Install

Needs Go 1.25+ to build and FFmpeg 6+ (`ffmpeg`, `ffprobe`) to run.

```bash
brew install ffmpeg        # or: apt install ffmpeg, choco install ffmpeg
go install github.com/mcisback/montago-headless-video-editor/cmd/montago@latest
montago doctor             # shows which presets your FFmpeg supports
```

From a clone, `make build` writes `bin/montago` and `make install` installs it.

Or with Docker: `docker build -t montago . && docker run --rm -v "$PWD:/work" montago doctor`

## Quick start

```bash
montago project init demo --resolution 1920x1080 --fps 30
montago media import a.mp4 b.mp4 music.wav
montago track add --type video
montago track add --type audio
montago track add --type audio

montago clip add a.mp4 --track V1 --audio-track A1 --in 2s --out 10s
montago clip add b.mp4 --track V1 --audio-track A1 --in 1s --out 6s
montago clip add music.wav --track A2 --at 0s --duration 13s
montago timeline inspect                       # shows the clip ids

montago transition add clip_001 clip_003 --type dissolve --duration 500ms
montago effect add clip_003 color-correction --params '{"exposure":0.3}'
montago audio normalize --target-lufs -14

montago render --output final.mp4
```

`make example` generates media, then builds and renders
[examples/quickstart](examples/quickstart). [examples/sdk](examples/sdk) does the
same kind of edit from Go, and [examples/titles](examples/titles/edit.json) shows
titles, captions and animation.

Cut a talk by its words, caption it and check it. Transcription runs on your machine
and needs [openai-whisper](https://github.com/openai/whisper) with a downloaded model:

```bash
montago media transcribe talk.mp4
montago timeline remove-words um uh --all
montago timeline remove-silence
montago caption from-speech
montago render check
montago timeline contact-sheet --output review.jpg
```

## Virtual actors (alpha)

Register a character from a picture and let it speak, on your own machine:

```bash
montago avatar add robot.png --name Robo --face-type other --likeness fictional
montago avatar reference add Robo robot_open.png --role mouth_open
montago avatar speak Robo --audio voice.wav
```

Drawn characters work at once. Portraits need a model that you install yourself. See
[virtual actors](docs/avatars.md) for this, for voices and for the limits.

## AI agents

Montago is an editor that agents can operate, not an agent: it contains no language
model and never interprets instructions.

```json
{ "mcpServers": { "montago": { "command": "montago", "args": ["mcp", "serve", "--workspace", "/path/to/videos"] } } }
```

The server can only read and write inside the workspace. See [docs/mcp.md](docs/mcp.md).

Agents that use a shell can learn everything from the program itself. Tell them:

> Run `montago agent-instructions` and follow it.

It prints a guide with tested examples and a reference generated from the installed
version. This repository also ships a [skill](skills/montago/SKILL.md)
that teaches them the `montago` command. To use it in all your projects, copy the
`skills/montago` folder into your agent's global skills folder, such as
`~/.claude/skills/` for Claude Code. The `montago` command must be on your `PATH`.

To use Montago with an agent without installing a skill, paste
[this prompt](skills/montago/PROMPT.md) into the chat.

## Go SDK

```go
import "github.com/mcisback/montago-headless-video-editor/pkg/montago"
```

[examples/sdk](examples/sdk/main.go) is a complete program.

## Documentation

- [Command line](docs/cli.md), [MCP server](docs/mcp.md), [editing model](docs/editing.md), [virtual actors](docs/avatars.md)
- [Feature matrix](docs/FEATURES.md), [roadmap](ROADMAP.md)
- [Specification](SPECIFICATION.md), [architecture](ARCHITECTURE.md), [project schema](schemas/project.v1.schema.json)

## Development

`make test`, `make race`, `make lint`, `make fuzz`. The render tests decode real
output and compare frames, pixels and samples with what the edit should produce.

## License

[Apache License 2.0](LICENSE). The bundled face detection data comes from
[Pigo](https://github.com/esimov/pigo) under the
[MIT license](internal/actor/facefinder/LICENSE). FFmpeg, Whisper, Ditto and the voices
are not part of Montago and have licenses of their own.
