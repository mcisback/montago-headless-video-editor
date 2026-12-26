"""Animates a portrait with Ditto (https://github.com/antgroup/ditto-talkinghead).

Montago runs this file with the Python of the user's Ditto installation. It reads
one JSON request from standard input, writes raw RGB frames to standard output, and
JSON lines with progress to standard error. It makes no network connections.
"""
import json
import math
import os
import pickle
import random
import sys
import wave

frames_out = os.fdopen(os.dup(1), "wb", buffering=0)
os.dup2(2, 1)  # libraries print to standard output


def say(**fields):
    print(json.dumps({"montago": fields}), file=sys.stderr, flush=True)


class NumpyOnly(pickle.Unpickler):
    """The configuration is a pickle, which could run any code. It needs only arrays."""

    allowed = {
        (m, n)
        for m in ("numpy._core.multiarray", "numpy.core.multiarray", "numpy")
        for n in ("_reconstruct", "scalar", "ndarray", "dtype")
    }

    def find_class(self, module, name):
        if (module, name) not in self.allowed:
            raise pickle.UnpicklingError(f"unexpected {module}.{name} in the configuration")
        return super().find_class(module, name)


def write_all(data):
    view = memoryview(data)
    while view:
        view = view[frames_out.write(view):]


class FrameWriter:
    def __init__(self, *_, **__):
        self.count = 0

    def __call__(self, image, fmt="rgb"):
        write_all((image if fmt == "rgb" else image[..., ::-1]).tobytes())
        self.count += 1
        say(frame=self.count)

    def close(self):
        pass


# MediaPipe's face mesh points that correspond to the common 68-point layout.
MESH68 = [
    162, 234, 93, 58, 172, 136, 149, 148, 152, 377, 378, 365, 397, 288, 323, 454, 389, 71, 63, 105, 66, 107, 336, 296, 334, 293, 301,
    168, 197, 5, 4, 75, 97, 2, 326, 305, 33, 160, 158, 133, 153, 144, 362, 385, 387, 263, 373, 380,
    61, 39, 37, 0, 267, 269, 291, 405, 314, 17, 84, 181, 78, 82, 13, 312, 308, 317, 14, 87,
]


def use_mediapipe(source2info, task):
    """Finds the face with MediaPipe (Apache-2.0) instead of the InsightFace models
    that Ditto comes with, which may be used for non-commercial research only."""
    import numpy as np
    from core.aux_models.modules.landmark478 import Landmark478

    mesh = Landmark478(task)
    found = {}

    class Detector:
        def __init__(self, **_):
            pass

        def __call__(self, img):
            points = mesh.mplmk_to_nplmk(mesh.detect_from_npimage(img.copy()))
            if len(points) == 0:
                return np.zeros((0, 5), np.float32), None
            h, w = img.shape[:2]
            found["points"] = points[0][MESH68, :2] * np.array([w, h], np.float32)
            return np.array([[0, 0, w, h, 1]], np.float32), None

    class Landmarks:
        def __init__(self, **_):
            pass

        def __call__(self, img, box):
            return found["points"]

    source2info.InsightFaceDet = Detector
    source2info.Landmark106 = Landmarks


def main():
    req = json.load(sys.stdin)
    os.environ.setdefault("PYTORCH_ENABLE_MPS_FALLBACK", "1")
    for name in ("HF_HUB_OFFLINE", "TRANSFORMERS_OFFLINE"):
        os.environ[name] = "1"
    sys.path.insert(0, req["code"])

    import numpy as np
    import torch

    device = req.get("device") or ("cuda" if torch.cuda.is_available() else "mps" if torch.backends.mps.is_available() else "cpu")
    say(stage="load", device=device)
    random.seed(req["seed"])
    np.random.seed(req["seed"])
    torch.manual_seed(req["seed"])

    import core.atomic_components.cfg as cfg
    import core.atomic_components.source2info as source2info
    import stream_pipeline_offline as pipeline

    def load(path):
        with open(path, "rb") as f:
            c = NumpyOnly(f).load()
        for part in [*c["base_cfg"].values(), c["audio2motion_cfg"]]:
            if "device" in part:
                part["device"] = device
        return c

    cfg.load_pkl = load
    pipeline.VideoWriterByImageIO = FrameWriter

    use_mediapipe(source2info, os.path.join(req["models"], "aux_models", "face_landmarker.task"))
    sdk = pipeline.StreamSDK(req["config"], req["models"])
    sdk.audio2motion.lmdm.model.device = device  # its own default is cuda
    options = {"max_size": 0}
    if req.get("emotion") is not None:
        options["emo"] = req["emotion"]
    if req.get("steps"):
        options["sampling_timesteps"] = req["steps"]
    say(stage="register")
    original = sdk.avatar_registrar.source2info._crop

    def crop(img, **kw):
        found = original(img, **kw)
        if found is None:
            say(error="no_face")
            sys.exit(3)
        return found

    sdk.avatar_registrar.source2info._crop = crop
    sdk.setup(req["image"], os.path.join(req["work"], "unused.mp4"), **options)

    with wave.open(req["audio"], "rb") as w:
        assert (w.getframerate(), w.getnchannels(), w.getsampwidth()) == (16000, 1, 2)
        audio = np.frombuffer(w.readframes(w.getnframes()), dtype="<i2").astype(np.float32) / 32768
    n = math.ceil(len(audio) / 640)  # 25 frames per second
    sdk.setup_Nd(N_d=n)
    say(stage="animate", frames=n)
    sdk.audio2motion_queue.put(sdk.wav2feat.wav2feat(audio))
    sdk.close()
    say(stage="done", frames=sdk.writer.count)


if __name__ == "__main__":
    main()
