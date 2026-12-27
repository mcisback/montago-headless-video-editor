# Command line

`montago <group> <command> --help` documents every flag.

| Group | Commands |
|---|---|
| `project` | `init`, `inspect`, `validate`, `undo`, `redo`, `history`, `schema` |
| `media` | `import`, `inspect`, `analyze`, `contact-sheet`, `transcribe`, `transcript`, `relink`, `remove` |
| `timeline` | `create`, `inspect`, `contact-sheet`, `transcript`, `remove-ranges`, `remove-silence`, `remove-words` |
| `track` | `add`, `update`, `remove`, `close-gaps` |
| `clip` | `add`, `trim`, `split`, `move`, `remove`, `duplicate`, `slip`, `roll`, `slide`, `speed`, `update`, `link`, `unlink` |
| `title` | `add`, `update` |
| `effect` | `add`, `update`, `remove`, `list` |
| `animation` | `add` |
| `keyframe` | `add`, `remove`, `copy` |
| `caption` | `from-speech`, `import`, `export`, `list`, `add`, `update`, `remove`, `style`, `remove-track` |
| `transition` | `add`, `remove`, `list` |
| `bus` | `add`, `update`, `remove`, `effect` |
| `audio` | `duck`, `normalize`, `limit`, `master-gain` |
| `marker` | `add`, `remove` |
| `avatar` | `add`, `list`, `inspect`, `update`, `copy`, `remove`, `faces`, `reference`, `voice`, `export`, `import`, `speak`; see [virtual actors](avatars.md) |
| `provider` | `list`, `inspect`, `prefer`, `allow`, `deny`, `configure` |
| `job` | `list`, `status`, `cancel` |
| `render` | (render), `plan`, `check`, `frame`, `scope`, `presets` |
| `transaction` | `apply`, `ops` |
| `mcp` | `serve` |
| `agent-instructions` | detailed instructions for AI agents; optionally one topic: `guide`, `commands`, `operations`, `effects`, `presets` |
| `doctor` | |

## Conventions

- `--project` selects a project file or directory; the default is
  `./montago.json`. `-C dir` resolves all relative paths from `dir`.
- `--json` prints exactly one document to stdout: `{"ok":true,"data":...}` or
  `{"ok":false,"error":{"code","message","hint","details"}}`. Progress goes to
  stderr (`--progress text|json|none`).
- `--dry-run` on edits checks and prints the result without saving. On `render`
  it plans without rendering.
- Commands never prompt. Existing outputs are kept unless `--overwrite` is set.
- Exit codes are listed in [SPECIFICATION.md](../SPECIFICATION.md#errors).
- `MONTAGO_FFMPEG` and `MONTAGO_FFPROBE` select the binaries.
- `MONTAGO_WHISPER` selects the [openai-whisper](https://github.com/openai/whisper)
  command, by default `whisper` on the `PATH`, and `MONTAGO_WHISPER_MODELS` the folder
  with its models, by default Whisper's own cache. Montago never downloads a model.
- `MONTAGO_HOME` selects the folder with the user's actors and provider configuration,
  and `ELEVENLABS_API_KEY` is the key for that service.
- `render check` exits with 0 even if it finds problems: read `passed` and `findings`.

## Transactions

```bash
montago transaction ops --json     # operations and their argument schemas
montago transaction apply edit.json
```

`edit.json` is an array of `{"op": "clip_add", "args": {...}}`, applied as one
revision or not at all. See [the example](../examples/quickstart/edit.json).
