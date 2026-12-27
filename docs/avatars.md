# Virtual actors (alpha)

**This feature is in alpha.** Commands, the actor format and the results can still change.
Only the head moves. Ways to a full body are described in [research](avatar/RESEARCH.md).

An actor is a person or character with pictures, a voice and a record of what may be
done with them. `montago avatar speak` turns a text or a recording into footage of the
actor speaking. The footage is an ordinary asset: cut, key, caption and render it like
any other.

```bash
montago avatar add oliver.png --name Oliver --likeness fictional
montago avatar voice set Oliver --provider say --voice Daniel
montago avatar speak Oliver --text 'Hello, I am Oliver.'
montago avatar speak Oliver --audio lesson.wav --output lesson.mp4
```

Montago does not write the text, choose the actor or judge the result.

## Actors

- Actors live in `actors` beside the project file, or in the user's library, shared by
  all projects of the user (`--scope user`). `avatar copy --to` and `avatar export` and
  `import` move them. Registering needs neither the network nor FFmpeg.
- If a picture shows several people, `avatar add` refuses it until you choose:
  `avatar faces group.jpg --output faces.jpg` numbers them from the left, then use
  `--face 2`, or `--crop x,y,width,height`. Detection finds upright human faces seen from
  the front, also many drawn ones.
- Pictures are stored as PNG without the original's metadata, such as the place where a
  photo was taken.
- `avatar reference add` adds pictures: other angles, costumes, poses. Give one a
  `--label` and animate it with `avatar speak --reference winter-coat`.
- Every change makes a new version. Earlier versions and their pictures are kept until
  the actor is removed, and generated footage records the version it was made from.

### Permission

`likeness` records what the user states: `fictional`, `self`, `public_domain`, or
`authorized` with `--consent` saying where the permission is recorded. Until it is set,
no footage is generated. Montago cannot verify the statement. `--restriction` and
`--attribution` are copied into the record of all footage.

## Providers

`montago provider list` shows what is ready; `provider inspect` shows abilities, limits
and license.

| Provider | Does | Runs | Notes |
|---|---|---|---|
| `mouth-poses` | talking | built in | Switches between drawings by loudness. Any character, no human face needed |
| `ditto` | talking | locally, GPU | Lips, face, eyes and small head movements from one portrait. Installed by the user |
| `say` | speech | locally, macOS | System voices |
| `speech-command` | speech | locally | Any program that reads text and writes a sound file |
| `elevenlabs` | speech | external, paid | Word times, so captions need no transcription |

Which one is used: the one named in the request, else the actor's (`avatar update
--prefer`), else the project's (`provider prefer --in-project`), else the user's
(`provider prefer`). Without any of these the only local provider that is ready is used;
if there are several, the command lists them and asks. If the chosen provider cannot be
used, that is an error: Montago never takes another one instead.

**External services** get data only after `montago provider allow elevenlabs`, which is
stored in the user's configuration. A project, a request or an MCP client cannot grant
it. `--dry-run` shows what would be sent. One request sends at most 2000 characters;
`--max-characters` changes that. A recording that was paid for is kept and reused if a
later step fails. The API key is read from `ELEVENLABS_API_KEY` and never stored.

The configuration and the user's actors are in `montago` in the system's configuration
directory; `MONTAGO_HOME` selects another place.

### Mouth poses

Draw the same picture with an open mouth, and if you like with a half-open mouth and
with closed eyes:

```bash
montago avatar add robot.png --name Robo --face-type other --likeness fictional
montago avatar reference add Robo robot_open.png --role mouth_open
montago avatar reference add Robo robot_half.png --role mouth_half
montago avatar reference add Robo robot_blink.png --role eyes_closed
montago avatar speak Robo --audio voice.wav --provider mouth-poses --background '#00ff00'
```

This is limited animation. The mouth follows loudness, not the sounds of the language.
With a transparent picture, `--background` gives a color for the `chroma-key` effect.

### A local speech program

```bash
montago provider configure speech-command 'command=["piper","-m","/models/en.onnx","-f","{output}"]'
```

The program gets the text on standard input. `{voice}` and `{language}` are filled in
from the actor.

### Installing Ditto

[Ditto](https://github.com/antgroup/ditto-talkinghead) is a separate Python program with
2.3 GB of models. Montago neither contains nor downloads it, and only this provider needs
Python. These steps were tested on an M4 Pro with 24 GB of memory and Python 3.11:

```bash
git clone https://github.com/antgroup/ditto-talkinghead ditto
git -C ditto checkout c3e47eee2e626500017a0556b470d6d4182f85e8
uv venv --python 3.11 ditto-env
uv pip install --python ditto-env/bin/python torch==2.16.0 onnxruntime==1.32.0 mediapipe==1.5.0 \
  numpy==2.4.6 librosa==0.11.0 scikit-image==0.26.0 opencv-python-headless einops filetype \
  imageio imageio-ffmpeg cython tqdm
uvx --from huggingface_hub hf download digital-avatar/ditto-talkinghead --revision e4a2f60328ee7c32af585ac4b3cce299e4c8e254 \
  --include 'ditto_cfg/*pytorch*' --include 'ditto_pytorch/*' \
  --exclude '*det_10g*' --exclude '*2d106det*' --local-dir ditto-models
montago provider configure ditto python="$PWD/ditto-env/bin/python" code="$PWD/ditto" models="$PWD/ditto-models"
montago provider list
```

- One second of speech took 4 to 11 seconds, plus 15 to 30 seconds to start: 6 seconds of
  footage were ready after 1 minute, and 51 seconds after 9.5 minutes, while other programs
  were running. `steps=20`
  uses fewer diffusion steps. NVIDIA GPUs should work through `cuda` but were not tested.
- Ditto publishes its code and models under Apache-2.0. The two files excluded above are
  InsightFace models for non-commercial research only; Montago finds the face with
  MediaPipe instead and never loads them.
- The picture should show one face from the front. Only the head moves: body, hands and
  background stay still.
- Models are data in Python's pickle format, which can contain programs. Montago reads
  Ditto's configuration without running any; PyTorch loads the weights in its safe mode.
  Still, install models only from the source above.

### Voices and their licenses

Apple's license for macOS has limited system voices to personal, non-commercial use, and
excluded publishing recordings of them. Read the license of your version before using
`say` for anything else. What ElevenLabs allows depends on the plan.

## What is recorded

Each generated asset has `generated` in the project file: actor id, version and picture
checksum, providers, models, seed, text, checksum of the recording, time, likeness,
restrictions, attribution and characters paid for. `deterministic` says whether the same
request gives the same footage. The MP4 file's comment names it as synthetic media; such
a comment is easily lost and is no protection against misuse.

The same request returns the existing asset. Use another `--seed` for another take, or
`--force`. Footage is added to the project only when it is complete: all frames were
made, the picture moves, and sound and picture have the same length.

## Jobs

`avatar speak` can be watched and stopped from another terminal with `montago job list`,
`job status` and `job cancel`, also if an MCP server runs it. A job whose process died is
reported as `interrupted` after 15 seconds; repeat the command to continue with the
speech that is already stored.

## Limits

- One actor in each clip, speaking, from one picture. For a conversation, generate each
  line and cut between the actors.
- Not available: walking, gestures or handling things, following the movement of a
  reference video, replacing a person in footage, several people in one generated
  picture, scenes, and creating or cloning voices.
- Montago does not measure identity or lip sync. In a test with Ditto, 24 seconds of speech
  with regular pauses, the mouth closed in the pauses within 3 frames and did not drift.
  How well it matches single sounds was not measured. Look at the result with
  `montago media contact-sheet`, and play it.
- At most 30 minutes at once. Ditto was tested with up to 51 seconds.
