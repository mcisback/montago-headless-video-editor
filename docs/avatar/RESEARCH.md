# Full-body actors: research

How Montago can produce footage of an actor who walks, gestures and talks, with the
whole body in the picture. As of 2026-12-27. **Nothing here is built** except what
[virtual actors](../avatars.md) describes: faces with Ditto and drawn mouth poses.

Marks used below:

- **[P]** read in a primary source: the project's repository, or the service's or host's
  own page
- **[S]** from a search summary or a third party; check before relying on it
- **[T]** tried for this document
- **[J]** our judgement, not measured

No paid service was called. Quality was not compared; choosing by quality needs the test
at the end.

## Summary

1. **No single method is enough.** Each trades realism, control, cost and hardware. Montago
   should offer several behind one contract and let the user or agent choose.
2. **Build the code-rendered actor first.** A rigged 3D character, rendered frame by frame
   in a headless browser, can walk and talk for any length, looks the same in every shot,
   has transparency, costs nothing per second and needs no GPU. A prototype rendered 4.9 s
   of a walking character in 6 s without a GPU, twice with identical frames. **[T]**
3. **For realistic people, add one hosted adapter next**, with two operations: *picture +
   own voice → talking body*, and *picture + motion video → moving body*. Several current
   models are reachable with one fal.ai key.
4. **Walking and talking together is best made in two steps**: make the body move, then
   sync the lips to the real voice. This keeps the actor's own voice and lets either step
   be repeated alone.
5. **Do not build on one model.** OpenAI's video API closed on 2026-09-24 and Veo 3.1 in
   the Gemini API on 2026-10-22; fal removes Wan 2.2 Animate on 2027-01-04. **[P]**
6. **Montago needs no language model for any of this.** The caller supplies the action, as
   a clip name, a motion file, a video or a text that is passed on unread.

## What has to be solved

| Part | Question |
|---|---|
| Identity | Is it the same person, in the same clothes, in every shot? |
| Locomotion | Do the feet stay on the ground, does the body move through space? |
| Acting | Are gestures and gaze right for what is said? |
| Speech | Does the mouth follow *our* recording? A model that invents its own voice breaks continuity |
| Camera and place | Can it be put on a background, or followed by a camera? |
| Length | Most models make 5 to 30 s; a lesson lasts minutes |

"Full body" on a product page may only mean that legs are visible while the person stands.
Walking has to be tested separately.

## The methods

| | Method | Realism | Control | Walks | Own voice | Needs | Cost of 10 s |
|---|---|---|---|---|---|---|---|
| A | 3D character by code | stylized | exact | yes | yes | a browser | none |
| B | 2D puppet by code | drawn | exact | side view | yes | nothing more | none |
| C | Picture + voice → video | high | text only | some | yes | key, or large GPU | $0.80–1.60 |
| D | Motion video → actor | high | by example | yes | after lip sync | key, or large GPU | $0.50–2.25 |
| E | Video from text and references | high | text only | yes | depends | key | about $0.70–3.00 |
| F | Moving body, then lip sync | high | medium | yes | yes | D or E, plus lip sync | about $2–4 |
| G | Tricks of editing | as the source | exact | seems to | yes | nothing more | none |

Realism and control are **[J]**. Costs are the list prices given below.

### A. A 3D character rendered by code

A character with a skeleton plays motion clips, while the voice drives its mouth. This
is how games do it.

**Tried.** [RobotExpressive](https://github.com/mrdoob/three.js/tree/dev/examples/models/gltf/RobotExpressive)
(CC0), three.js in headless Chrome, 1280×720 at 30 fps, transparent, with a shadow: **[T]**

| Apple M4 Pro | 146 frames (4.9 s) | Start |
|---|---|---|
| Software rendering, no GPU | 6.0–6.1 s | 2–3 s |
| GPU | 1.9 s | 0.6 s |

- Two software runs gave bit-identical frames. GPU frames differed from them, so only
  software rendering can be promised to repeat, and only with the same browser version.
- The alpha channel worked in an overlay with FFmpeg.
- Loudness drove an expression of the face. This robot has no real mouth, so **lip sync
  was not shown**. Foot sliding was not measured. Only macOS was tried. The model is
  simple; a detailed one will be slower.

**Character**

| Source | License | Face for speech | Notes |
|---|---|---|---|
| [MPFB](https://github.com/makehumancommunity/mpfb2) (MakeHuman for Blender) | code GPLv3, bundled assets CC0, no claim on exports **[P]** | with extra work | Human figures; a ready example is in TalkingHead **[P]** |
| [Microsoft Rocketbox](https://github.com/microsoft/Microsoft-Rocketbox) | MIT **[P]** | yes **[S]** | Realistic library; needs re-rigging for TalkingHead |
| VRM models, for example from VRoid | each model states its own; the default forbids commercial use, changes and redistribution **[P]** | standard vowel shapes | Anime style. Montago can read and enforce these [fields](https://github.com/vrm-c/vrm-specification/blob/master/specification/VRMC_vrm-1.0/meta.md) |
| [Meshy](https://docs.meshy.ai/en/api/rigging) API: picture → 3D → rig | read their terms | **none mentioned** | 30 + 5 credits, walking and running included, GLB/FBX **[P]** |
| [TRELLIS.2](https://github.com/microsoft/TRELLIS.2) + [UniRig](https://github.com/VAST-AI-Research/UniRig) | MIT **[P]** | none | Self-hosted picture → 3D → rig; UniRig needs 8 GB of GPU memory |

Ready Player Me closed on 2026-01-31 **[S]**; guides that use it are out of date.

The step from *a picture of my actor* to *a good rigged 3D character with a mouth* is the
weak point of this method. Without a face rig, the mouth can be a texture that is swapped,
as `mouth-poses` does now, or be added by method F.

**Motion**

- *Clip library.* [Quaternius](https://quaternius.com/packs/universalanimationlibrary.html)
  has 120+ clips under CC0, part of them free. **[P]** These could be shipped.
  Mixamo is royalty-free, but its raw files may not be redistributed **[S]**: users can
  import their own downloads; Montago must not bundle or fetch them.
- *Text to motion.* [Kimodo](https://github.com/nv-tlabs/kimodo) (NVIDIA) makes skeletal
  motion from text and constraints such as paths. Code Apache-2.0, most weights under the
  NVIDIA Open Model License; about 17 GB of GPU memory, or under 3 GB with the text encoder
  on the CPU. **[P]** Its SMPL-X variant is for research only.
  [HY-Motion](https://github.com/Tencent-Hunyuan/HY-Motion-1.0) needs 24–26 GB, and its
  license **excludes the EU, the UK and South Korea** **[P]**: not suitable as a default.
- *Motion from video.* [GVHMR](https://github.com/zju3dv/GVHMR) and similar. Its license
  has separate terms for research and personal use, and the SMPL body models need their
  own. **[P]** Leave to users.

**Mouth**

- [Rhubarb](https://github.com/DanielSWolf/rhubarb-lip-sync): recording → 6 to 9 mouth
  shapes with times, as JSON; a command-line program for the CPU, with a mode for languages
  other than English. **[P]** It would also improve `mouth-poses` at once.
- Speech services that return character times, as ElevenLabs does, allow approximate mouth
  shapes without another program. **[J]**
- [TalkingHead](https://github.com/met4citizen/TalkingHead) (MIT) already joins full-body
  GLB characters, Mixamo motion and visemes in the browser. **[P]** Worth studying or using.

**Renderer**

| Option | For | Against |
|---|---|---|
| **three.js + installed Chrome** | MIT; works without a GPU **[T]**; also 2D, SVG, Lottie | Chrome must be present |
| [HyperFrames](https://github.com/heygen-com/hyperframes) | Apache-2.0, HTML → repeatable MP4 **[P]** | Needs Node 22; is a second video composer |
| Blender as a separate program | Best picture; output belongs to the user **[S]** | Large; its Python scripts fall under the GPL **[S]**; needs review |
| [Godot](https://docs.godotengine.org/en/stable/tutorials/animation/creating_movies.html) | `--write-movie`, transparent PNG **[P]**; MIT | Needs a project; use without a display unproven |
| [Remotion](https://www.remotion.dev/docs/license/faq) | Mature | Not open source; companies over 3 people pay **[P]**. Not as a default |

Chrome can be driven from Go over its debugging protocol, with the page and three.js
embedded in Montago. Then users need neither Node nor Python. **[J]** The prototype used
Node, so this still has to be proven.

### B. A 2D puppet by code

The picture is cut into head, body, upper and lower arms and legs. Each part turns about
its joint. A walk is a cycle of angles; the mouth is swapped.

- Fits the actor library as it is: parts are pictures with a role and a pivot.
- Can be written in plain Go, without any new program. **[J]**
- Looks right from the side and for drawn characters. Turning around needs other views.
- The work is in cutting. A layered PSD or separate PNG files are best.
  [See-through](https://github.com/shitagaki-lab/see-through) (Apache-2.0, 8–16 GB of GPU
  memory) splits one anime picture into up to 23 completed layers. **[P/S]** It does not
  make a rig.
- [Animated Drawings](https://github.com/facebookresearch/AnimatedDrawings) (MIT) does all
  of this from one drawing: finds joints, applies BVH motion, renders without a display.
  Transparency only as GIF; no speech; **archived**. **[P]** Usable as an optional tool or a
  model, not as a foundation.
- Spine: every user of a product with its runtime needs a Spine license. **[P]** Avoid.
  Rive's runtime and DragonBones are MIT. **[P]**

### C. Picture and voice → video

One request: a full-body picture, our recording and a text for the action. The model
animates the body to the voice.

| Service | Voice length | Price per second | Notes |
|---|---|---|---|
| [H3 Max Lip Sync](https://fal.ai/models/minimax/h3-max/lip-sync/image-to-video) (fal) | 5 s to 15 min | $0.08 at 768p, $0.16 at 1080p; ×1.2 over 15 s | Length is the attraction **[P]** |
| [OmniHuman 1.5](https://fal.ai/models/fal-ai/bytedance/omnihuman/v1.5/api) (fal) | under 30 s (1080p), 60 s (720p) | $0.16 | Text; a mask chooses who speaks **[P]** |
| [Kling Avatar v2 Pro](https://fal.ai/models/fal-ai/kling-video/ai-avatar/v2/pro) (fal) | not stated | $0.115 | Text for "subtle aspects" **[P]** |
| [HeyGen Avatar 6](https://developers.heygen.com/docs/models/avatar-6) | as the audio | not found | Text for gesture, posture, camera. [WebM with alpha](https://developers.heygen.com/docs/transparent-background-videos.md) if the avatar supports it **[P]** |
| [Wan 3.0](https://www.alibabacloud.com/help/en/model-studio/wan3-video-generation-guide) (Alibaba) | references up to 15 s, output 2–30 s | not verified | Pictures, videos and audio as references **[P]** |

None of the pages read promises walking. Expect standing, gesturing and perhaps a few
steps until tested.

Self-hosted, all for NVIDIA GPUs:

| Model | License | Memory | Notes |
|---|---|---|---|
| [LongCat-Video-Avatar 1.5](https://huggingface.co/meituan-longcat/LongCat-Video-Avatar-1.5) | MIT | not stated | Claims stable full bodies, long video, several people **[P]** |
| [Wan2.2-S2V-14B](https://github.com/Wan-Video/Wan2.2) | Apache-2.0 | 80 GB; less with offloading | Accepts a **pose video together with the voice** **[P]** |
| [InfiniteTalk](https://github.com/MeiGen-AI/InfiniteTalk) | Apache-2.0 | low-memory mode | Picture or existing video + voice; any length **[P]** |
| [EchoMimicV3](https://github.com/antgroup/echomimic_v3) | Apache-2.0 | 12 GB | Smallest; body range to be tested **[P]** |
| [StableAvatar](https://github.com/Francis-Rings/StableAvatar) | MIT | 18 GB | 5 s at 480×832 in 3 min on an RTX 4090 **[P]** |

HunyuanVideo-Avatar's license excludes the EU, the UK and South Korea. **[P]**

### D. A motion video drives the actor

Somebody walks in front of a phone, or method A renders a plain figure walking. The model
moves that motion to the actor's picture. This is the most direct control of a realistic
body.

| Service | Limits | Price per second |
|---|---|---|
| [Kling 3 Motion Control](https://fal.ai/models/fal-ai/kling-video/v3/pro/motion-control/api) (fal) | 30 s, or 10 s when the picture sets the direction; clear body proportions, nothing covered | $0.168 **[P]** |
| [H3 Max Recast](https://fal.ai/models/minimax/h3-max/recast) (fal) | 5–30 s, one shot up to 15 s; keeps the video's place, camera **and sound** | $0.085 at 768p plus input tokens: about $2.25 for 10 s **[P]** |
| [Runway Act-Two](https://docs.dev.runwayml.com/guides/pricing/) | 3–30 s; a face must stay in the picture | $0.05 **[P]** |
| [Wan 2.2 Animate](https://www.alibabacloud.com/help/en/model-studio/wan2-2-animate-move) (Alibaba) | picture + video | $0.12 or $0.18 in Singapore **[P]** |

Self-hosted: [Wan-Animate-2](https://huggingface.co/Wan-AI/Wan-Animate-2-14B) (Apache-2.0;
defaults for 8 data-center GPUs, 480p tested on 2) and
[SCAIL](https://github.com/zai-org/SCAIL) (Apache-2.0, 512p, 5 s; can take poses from a
Blender rig). **[P]** Not for ordinary computers yet.

If the performer also *speaks our text*, the lips are roughly right already. Rights are
needed for the performer as well as for the actor.

### E. Video from text and reference pictures

For acting that nobody filmed: "Oliver parks, gets out and orders a coffee".

- [Seedance 2.0](https://fal.ai/models/bytedance/seedance-2.0/reference-to-video): 4–15 s,
  up to 9 pictures, 3 videos and 3 recordings; $0.30 per second, $0.18 with a video. The
  page does not say that lips follow a supplied recording. **[P]**
- Wan 3.0: see C.
- [Gemini Omni Flash](https://aistudio.google.com/docs/omni): 3–15 s, up to 6 pictures,
  first and last frame, extension to 30 s; about $0.07 per second at 720p. **No own audio**,
  and editing uploaded videos is unavailable in the EEA, Switzerland and the UK. **[P]**

Every shot is a new throw of the dice: plan several takes, keep the same reference sheet,
and join shots with cuts, not with long continuations.

### F. Moving body, then lip sync

1. Make or choose a video with the right movement, by A, D or E, or filmed.
2. Sync the mouth to our recording.
3. Replace the sound by the recording.

| Lip sync | Runs | Notes |
|---|---|---|
| [sync-3](https://sync.so/docs/models/sync-3) | service, about $0.11–0.13 per second **[S]** | Profiles and covered faces; earlier models are cheaper and weaker there **[S]** |
| [MuseTalk](https://github.com/TMElyralab/MuseTalk) | self-hosted | Code MIT **[P]**; check the parts it uses |
| [LatentSync](https://github.com/bytedance/LatentSync) | self-hosted | Code Apache-2.0 **[P]**; check the weights |
| InfiniteTalk, video to video | self-hosted | Adapts head and body too **[P]** |

In a wide shot the face may be only 40 pixels high. Then exact lip sync is neither
possible nor visible. Sync close shots and skip distant ones.

### G. Tricks of editing

Cheap, dependable, and mostly possible with Montago today.

- **Walk on the spot, move the world.** A looped walk cycle on a transparent background,
  while the background slides behind it. One cycle of about a second gives any length.
  Ground speed must match the steps.
- **Talk close, walk wide.** Lip-synced close-up, then a wide shot from behind or the side
  with the same voice. Viewers accept it, and the hardest case disappears.
- **Voice over movement.** The actor walks in, the voice is already heard, lips are not
  visible.
- **Reuse a body library.** Make 10 to 20 good clips of the actor once: idle, walk, sit,
  point, nod. Then only lips are generated for each new text.
- **Head on body.** Ditto's talking head placed on a moving body by keyframes. Works for
  drawn figures and stable shots; on real people the neck shows it.
- **Hide the seams.** Cut on movement, behind a passing object, or with an insert of hands
  or the thing discussed.
- **A car needs no driving.** Actor seated, moving footage behind the window, slight shake.
- **Render on green.** Ask the generator for a plain background and key it, when it has no
  alpha.
- **3D as a stand-in.** Render a grey figure with exact timing and camera by A, and use it
  as the motion video for D. The best of both: precise control, realistic picture.

## Which one for what

| The user wants | Take | Second choice |
|---|---|---|
| A mascot or cartoon teacher, many videos | A or B | G |
| Works offline, no GPU, free | A or B | G |
| Realistic presenter, standing, with gestures | C | D |
| Realistic person **walking and talking** | F, with D for the movement | C, tested first |
| Exact choreography or timing | A, or A → D | D with filmed motion |
| A short story scene | E, then F for the lines | G |
| A 10-minute lesson | body library + lip sync, or A | H3 Max, in parts by paragraph |
| Placed on another background | A, B | HeyGen WebM; green screen |
| Confidential pictures | A, B, or self-hosted C | none hosted |

Montago can show these facts and refuse what cannot work. It should not pick by taste:
that decision belongs to the user or agent.

## Fitting it into Montago

Everything ends as an ordinary asset with provenance, as now. The existing registry,
permissions, jobs, cache and checks stay.

**New capabilities**

| Capability | Input → output | First providers |
|---|---|---|
| `performance` | actor, action or motion, optional voice → footage | `scene3d`, then a hosted one |
| `motion-transfer` | actor, motion video → footage | hosted |
| `lip-sync` | footage, voice → footage | hosted, then self-hosted |
| `motion` | text or video → skeletal motion | later |

`talking` stays for faces. A request for `performance` contains either a named `clip`, a
`motion` file, a `video` or a `prompt`. The prompt is passed on, never interpreted.

**What a provider must declare**, because the choice depends on it: own voice or not;
framing; walking tested or not; longest clip; transparency; largest upload; whether the
input's sound is kept; prices with their date; region limits; license. Unknown must be a
possible answer.

**Commands, as an idea**

```text
montago avatar perform Robo --clip walk --audio voice.wav --provider scene3d
montago avatar perform Oliver --video me-walking.mp4 --provider fal
montago avatar lip-sync CLIP --audio voice.wav
```

**Technical needs**

- Existing providers deliver raw RGB of fixed length. New ones deliver a video file, and
  some need alpha: store as FFV1, ProRes 4444 or QuickTime Animation. Montago's *export*
  has no alpha yet; keying green is the fallback.
- Hosted jobs run for minutes. Their id has to be stored at once and resumed after a
  crash; otherwise the user pays twice. This is missing today.
- Spending limits count characters today. Video needs a price before the start and a limit
  in money.
- Checks: length, frozen picture, a person visible, same size through the shot. Identity
  and foot sliding remain for the eye.

**Rules for many users**

- Montago is installed on Linux, macOS and Windows, mostly without a large GPU. The
  default must work there: A, B and G.
- Users bring their own keys. Montago ships none and proxies nothing.
- No model weights, Chrome, Blender or Mixamo files in the binary. `doctor` says what is
  missing. The Docker image would need an optional variant with Chromium.
- Prices and models change monthly: keep model ids in configuration, date the prices, and
  never switch silently to a successor.
- Only documented APIs. No logging in to web apps by script: it breaks, and terms usually
  forbid it.
- Code scenes run JavaScript. Bundled scenes are safe; scenes from others need a browser
  without network and with access only to listed files, and must not be started through
  MCP without the user's consent.

**Rights and labels**

- Uploading an actor's picture for a body needs the same `likeness` record and the user's
  permission for that service. A filmed performer needs one too.
- Services have rules of their own: HeyGen refuses realistic people in video references
  without an enterprise account. **[P]**
- In the EU, duties to disclose deepfakes apply since 2026-08-02. Sources disagree about
  the date for machine-readable marking. **[S]** Montago records the origin; a visible label
  and C2PA would be useful additions. This is not legal advice.

## Plan

| Step | Result | Proof that it works |
|---|---|---|
| 1 | Mouth shapes from Rhubarb for `mouth-poses` | Shapes match a known recording |
| 2 | `scene3d`: a bundled CC0 character, idle, walk and gestures, a real mouth, transparent | Repeatable frames on Linux, macOS and Windows without a GPU; feet do not slide |
| 3 | Import of the user's GLB or VRM, with a license check | A foreign model walks and talks |
| 4 | Remote jobs that survive a crash; limits in money | Kill and resume against a mock; no second charge |
| 5 | fal adapter: motion transfer, voice + picture, lip sync | Mock tests, then one paid test per operation |
| 6 | 2D puppet from parts | A drawn figure walks past a background |
| 7 | One self-hosted model | Tested on the hardware that is documented |

Steps 1 and 2 give every user a full-body actor who walks and talks, offline and free.
Steps 4 and 5 add realistic people.

### Test before choosing the hosted models

One fictional full-body picture, one 10-second recording, one walking video:

1. standing and explaining (C); 2. walking towards the camera and talking (C, then D + F);
3. walking past from the side (D); 4. the same shot twice, to compare identity.

Judge lips, feet, hands, face, clothing and how many takes were needed. At list prices, one
take each of H3 Lip Sync, OmniHuman, Kling Motion Control and Recast costs about $6 for 10 s;
the whole test with repeats about $25–40. **[J]**

## Not settled

- Kling's own API documentation, BytePlus' pages, HeyGen's prices and Adobe's Mixamo FAQ could not be
  read directly. fal's prices are not those of the makers.
- Commercial terms, storage time and training use of uploads must be read for every
  service before its adapter ships.
- Whether any service in C walks convincingly.
- Speed of software rendering with detailed characters and on slower computers.
- How to give a face rig to a character made from one picture, automatically.
