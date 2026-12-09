# narration.json の各行を Irodori-TTS v5 で読み上げて promo/voice/<id>.wav に書き出す。
# 声は voice/style のキャプションで決める(人の声のクローンはしない)。
#
# 準備(リポジトリの外に置く。モデルとコーデックで約 5.2GB):
#   git clone https://github.com/Aratako/Irodori-TTS ~/.cache/irodori-tts/Irodori-TTS
#   cd ~/.cache/irodori-tts/Irodori-TTS && uv sync --extra cpu
# 使い方:
#   HF_HOME=~/.cache/irodori-tts/hf ~/.cache/irodori-tts/Irodori-TTS/.venv/bin/python -I promo/tts.py
#     (全行。seed は narration.json の値)
#   ... promo/tts.py --try record 1 2 3   (record の行を seed 1〜3 で作り、voice/try/ に置く。聞き比べ用。all で全行)
# 前後の無音は切る(台詞の長さで場面の時刻が決まるため)
import json
import os
import sys
from pathlib import Path

# Irodori-TTS はパッケージとして入らないので、clone した場所を読み込み先に足す
sys.path.append(os.environ.get("IRODORI_TTS_DIR", str(Path.home() / ".cache/irodori-tts/Irodori-TTS")))
from irodori_tts.inference_runtime import (
    InferenceRuntime,
    RuntimeKey,
    SamplingRequest,
    download_hf_checkpoint,
    save_wav,
)

HERE = Path(__file__).resolve().parent
CFG = json.loads((HERE / "narration.json").read_text())


def main():
    args = sys.argv[1:]
    trial = args[:1] == ["--try"]
    if trial:
        line_id, seeds = args[1], [int(s) for s in args[2:]]
        jobs = [(ln, s) for ln in CFG["lines"] if line_id in ("all", ln["id"]) for s in seeds]
        out = HERE / "voice" / "try"
    else:
        only = set(args)
        jobs = [(ln, ln["seed"]) for ln in CFG["lines"] if not only or ln["id"] in only]
        out = HERE / "voice"
    out.mkdir(parents=True, exist_ok=True)

    ckpt = download_hf_checkpoint("Aratako/Irodori-TTS-v5-Small")
    rt = InferenceRuntime.from_key(RuntimeKey(checkpoint=ckpt, model_device="mps", codec_device="cpu"))
    for ln, seed in jobs:
        req = SamplingRequest(
            text=ln["tts"],
            voice_caption=CFG["voice"],
            style_caption=CFG["style"],
            seed=seed,
        )
        res = rt.synthesize(req)
        name = f"{ln['id']}-{seed}.wav" if trial else f"{ln['id']}.wav"
        audio = trim(res.audio, res.sample_rate)
        save_wav(str(out / name), audio, res.sample_rate)
        print(f"{name}: {audio.shape[-1] / res.sample_rate:.2f}s", flush=True)


def trim(audio, rate, db=-45.0, pad=0.04):
    """前後の無音(db より小さいところ)を、pad 秒だけ残して切る。"""
    level = audio.abs().amax(dim=0) if audio.dim() > 1 else audio.abs()
    loud = (level > 10 ** (db / 20)).nonzero()
    if len(loud) == 0:
        return audio
    a = max(int(loud[0]) - int(pad * rate), 0)
    b = min(int(loud[-1]) + int(pad * rate), level.shape[-1])
    return audio[..., a:b]


if __name__ == "__main__":
    main()
