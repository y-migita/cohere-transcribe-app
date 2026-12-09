# narration.json の各行を Irodori-TTS v5 で読み上げて promo/voice/<id>.wav に書き出す。
# 声は voice/style のキャプションで決める(人の声のクローンはしない)。
#
# 同じキャプションでも、シードによって 10kHz より上がほぼない、こもった声が出ることがある。
# そこで 2 段階で作る:
#   1. ref: キャプションで ref.text を候補いくつか読ませ、いちばん帯域の広いものを voice/ref.wav にする
#   2. 各行: voice/ref.wav をリファレンスにして候補をいくつか作り、いちばん帯域の広いものを使う
#      (リファレンスの録音状態が引き継がれるので、帯域も声も揃いやすい)
#
# 準備(リポジトリの外に置く。モデルとコーデックで約 5.2GB):
#   git clone https://github.com/Aratako/Irodori-TTS ~/.cache/irodori-tts/Irodori-TTS
#   cd ~/.cache/irodori-tts/Irodori-TTS && uv sync --extra cpu
# 使い方:
#   HF_HOME=~/.cache/irodori-tts/hf ~/.cache/irodori-tts/Irodori-TTS/.venv/bin/python -I promo/tts.py
#     (ref を作り直してから全行。ref だけなら「ref」、行だけなら id を並べる。voice/ref.wav があれば使う)
#   ... promo/tts.py --try record 1 2 3   (record の行を seed 1〜3 で作り、voice/try/ に置く。聞き比べ用。all で全行)
# 前後の無音は切る(台詞の長さで場面の時刻が決まるため)
import json
import os
import sys
from pathlib import Path

import torch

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
REF = HERE / "voice" / "ref.wav"


def main():
    args = sys.argv[1:]
    ckpt = download_hf_checkpoint("Aratako/Irodori-TTS-v5-Small")
    rt = InferenceRuntime.from_key(RuntimeKey(checkpoint=ckpt, model_device="mps", codec_device="cpu"))

    if args[:1] == ["--try"]:
        line_id, seeds = args[1], [int(s) for s in args[2:]]
        out = HERE / "voice" / "try"
        out.mkdir(parents=True, exist_ok=True)
        for ln in CFG["lines"]:
            if line_id not in ("all", ln["id"]):
                continue
            for seed in seeds:
                write(rt, ln, seed, out / f"{ln['id']}-{seed}.wav")
        return

    only = set(args)
    if not only or "ref" in only or not REF.exists():
        make_ref(rt)
    for ln in CFG["lines"]:
        if not only or ln["id"] in only:
            write(rt, ln, ln["seed"], HERE / "voice" / f"{ln['id']}.wav")


def make_ref(rt):
    ref = CFG["ref"]
    res = rt.synthesize(
        SamplingRequest(
            text=ref["text"],
            voice_caption=CFG["voice"],
            style_caption=CFG["style"],
            seed=ref["seed"],
            num_candidates=ref["candidates"],
        )
    )
    audio = best(res.audios, res.sample_rate, "ref")
    REF.parent.mkdir(parents=True, exist_ok=True)
    save_wav(str(REF), trim(audio, res.sample_rate), res.sample_rate)


def write(rt, ln, seed, path):
    res = rt.synthesize(
        SamplingRequest(
            text=ln["tts"],
            ref_wav=str(REF),
            style_caption=CFG["style"],
            seed=seed,
            num_candidates=CFG["candidates"],
        )
    )
    audio = trim(best(res.audios, res.sample_rate, path.stem), res.sample_rate)
    save_wav(str(path), audio, res.sample_rate)
    print(f"{path.name}: {audio.shape[-1] / res.sample_rate:.2f}s", flush=True)


def best(audios, rate, name):
    """候補のうち、10kHz より上の成分がいちばん多い(こもっていない)ものを返す。"""
    scores = [highband_db(a, rate) for a in audios]
    i = max(range(len(audios)), key=lambda k: scores[k])
    print(f"{name}: 10kHz より上 {' '.join(f'{s:.0f}' for s in scores)} dB → 候補 {i}", flush=True)
    return audios[i]


def highband_db(audio, rate, cut=10000):
    """全体のパワーに対する、cut Hz より上のパワーの割合(dB)。"""
    x = audio.float().flatten()
    power = torch.fft.rfft(x).abs() ** 2
    freqs = torch.fft.rfftfreq(x.numel(), 1 / rate)
    return 10 * torch.log10(power[freqs > cut].sum() / power.sum() + 1e-12).item()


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
