# プロモ動画の BGM を合成する(120 BPM・Lo-fi ハウス寄り)。numpy だけで作る。
# 使い方: python3 music.py out.wav [長さ] [キックが入る秒] [キックが抜ける秒](既定は 30 8 26)
#   0-DROP     パッドだけ(フィルターが開いていく)+ 4s からハイハット、DROP の 2 秒前からライザー
#   DROP-OUTRO キックが入る(アプリの画面)。16 分のアルペジオとサイドチェイン
#   OUTRO-     キックが抜けて、パッドとアルペジオの余韻で終わる
# DROP と OUTRO は近い小節の頭に合わせる
import sys
import wave

import numpy as np

SR = 44100
BPM = 120
BEAT = 60 / BPM
BAR = BEAT * 4
LENGTH = float(sys.argv[2]) if len(sys.argv) > 2 else 30.0
DROP = round((float(sys.argv[3]) if len(sys.argv) > 3 else 8.0) / BAR) * BAR
OUTRO = round((float(sys.argv[4]) if len(sys.argv) > 4 else 26.0) / BAR) * BAR
N = int(SR * LENGTH)
t = np.arange(N) / SR
rng = np.random.default_rng(7)


def midi(n):
    return 440.0 * 2 ** ((n - 69) / 12)


# Am9 | Fmaj9 | Cmaj9 | G6/9(ベースはルート)
CHORDS = [
    (45, [57, 60, 64, 67, 71]),
    (41, [57, 60, 64, 65, 67]),
    (48, [55, 59, 62, 64, 67]),
    (43, [55, 59, 62, 64, 69]),
]


def env_adsr(n, a, d, s, r, sustain_len):
    """サンプル数で ADSR を作る(秒指定)。"""
    a, d, r = int(a * SR), int(d * SR), int(r * SR)
    hold = max(int(sustain_len * SR) - a - d, 0)
    e = np.concatenate([
        np.linspace(0, 1, a, endpoint=False),
        np.linspace(1, s, d, endpoint=False),
        np.full(hold, s),
        np.linspace(s, 0, r),
    ])
    out = np.zeros(n)
    out[: min(n, len(e))] = e[:n]
    return out


def place(buf, sig, start):
    i = int(start * SR)
    if i >= len(buf):
        return
    j = min(len(buf), i + len(sig))
    buf[i:j] += sig[: j - i]


def feedback_delay(x, delay, fb, mix):
    """y[n] = x[n] + fb*y[n-D] をブロックごとに計算する(D 個ずつまとめて)。"""
    D = int(delay * SR)
    y = x.copy()
    for k in range(D, len(x), D):
        y[k : k + D] += fb * y[k - D : k - D + len(y[k : k + D])]
    return x + mix * (y - x)


# ---- パッド(加算合成のノコギリ波。倍音の量でフィルターの開き具合を表す)----
def bright(time):
    # 0→DROP で開いていき、そのあとはやや開いたまま。最後の 2 秒で少し閉じる
    b = np.clip(time / DROP, 0, 1) ** 1.5 * 0.85 + 0.15
    b = np.where(time > LENGTH - 2, b * np.maximum(1 - (time - LENGTH + 2) / 2 * 0.5, 0.4), b)
    return b


padL = np.zeros(N)
padR = np.zeros(N)
for bar in range(int(np.ceil(LENGTH / BAR))):
    root, notes = CHORDS[bar % 4]
    start = bar * BAR
    seg_len = int((BAR + 1.2) * SR)
    tt = np.arange(seg_len) / SR
    gt = start + tt
    br = bright(gt)
    env = env_adsr(seg_len, 0.25, 0.4, 0.75, 1.0, BAR)
    for note in notes:
        f0 = midi(note)
        for det, pan in ((-0.09, 0.2), (0.0, 0.5), (0.11, 0.8)):
            f = f0 * 2 ** (det / 12)
            phase = rng.uniform(0, 2 * np.pi)
            v = np.zeros(seg_len)
            for k in range(1, 14):
                # 倍音ほど早く消える(明るさが低いと高い倍音が出ない)
                g = np.exp(-(k - 1) / (1 + 10 * br)) / k
                v += g * np.sin(2 * np.pi * f * k * tt + phase * k)
            v *= env * 0.022
            place(padL, v * (1 - pan), start)
            place(padR, v * pan, start)

# パッドに軽い残響(左右で長さを変えた帰還ディレイ)
padL = feedback_delay(padL, 0.113, 0.45, 0.35)
padR = feedback_delay(padR, 0.137, 0.45, 0.35)

# ---- キック ----
kick = np.zeros(N)
kick_env = np.zeros(N)  # サイドチェイン用
kl = int(0.45 * SR)
kt = np.arange(kl) / SR
kfreq = 45 + 85 * np.exp(-kt * 28)
kphase = 2 * np.pi * np.cumsum(kfreq) / SR
ksig = np.sin(kphase) * np.exp(-kt * 7.5) + 0.25 * np.exp(-kt * 300) * rng.normal(size=kl) * 0.3
for b in range(int(DROP / BEAT), int(OUTRO / BEAT)):
    place(kick, ksig * 0.9, b * BEAT)
    place(kick_env, np.exp(-kt * 9), b * BEAT)
duck = 1 - 0.55 * np.clip(kick_env, 0, 1)

# ---- ハイハット(差分で高域だけ残したノイズ)----
hats = np.zeros(N)
hl = int(0.06 * SR)
ht = np.arange(hl) / SR
for b in range(int(4 / BEAT), int(min(OUTRO + 2, LENGTH - 2) / BEAT)):
    n = np.diff(rng.normal(size=hl + 1)) * np.exp(-ht * 60)
    vel = 0.10 if b * BEAT < DROP else 0.16
    place(hats, n * vel, b * BEAT + BEAT / 2)  # 裏拍
    if b * BEAT >= DROP:
        place(hats, n * 0.05, b * BEAT + BEAT / 4 * 3)  # 16 分のゴースト

# ---- クラップ(2・4 拍目)----
clap = np.zeros(N)
cl = int(0.25 * SR)
ct = np.arange(cl) / SR
cnoise = np.diff(rng.normal(size=cl + 1))
cenv = sum(np.exp(-np.clip(ct - o, 0, None) * 120) * (ct >= o) for o in (0, 0.011, 0.022)) + 0.4 * np.exp(-ct * 18)
csig = cnoise * cenv * 0.12
for b in range(int(DROP / BEAT), int(OUTRO / BEAT)):
    if b % 4 in (1, 3):
        place(clap, csig, b * BEAT)
clap = feedback_delay(clap, 0.09, 0.3, 0.3)

# ---- ベース(裏拍のハウスベース)----
bass = np.zeros(N)
bl = int(BEAT / 2 * SR)
bt = np.arange(bl) / SR
for bar in range(int(DROP / BAR), int(OUTRO / BAR)):
    root, _ = CHORDS[bar % 4]
    f = midi(root)
    for beat in range(4):
        v = (np.sin(2 * np.pi * f * bt) + 0.3 * np.sin(2 * np.pi * 2 * f * bt)) * env_adsr(bl, 0.005, 0.12, 0.6, 0.05, BEAT / 2 - 0.05)
        place(bass, v * 0.32, bar * BAR + beat * BEAT + BEAT / 2)

# ---- アルペジオ(16 分、和音を上に。付点 8 分のディレイ)----
arpL = np.zeros(N)
arpR = np.zeros(N)
al = int(0.22 * SR)
at = np.arange(al) / SR
D0 = int(DROP / BAR)
for bar in range(D0, int(LENGTH / BAR) + 1):
    _, notes = CHORDS[bar % 4]
    pattern = [0, 2, 4, 3, 1, 3, 4, 2]
    for s in range(16):
        tm = bar * BAR + s * BEAT / 4
        if tm >= LENGTH - 0.8:
            break
        note = notes[pattern[s % 8]] + 12
        f = midi(note)
        v = (np.sin(2 * np.pi * f * at) + 0.18 * np.sin(2 * np.pi * 3 * f * at)) * np.exp(-at * 22)
        vel = 0.045 * (1.0 if s % 4 == 0 else 0.7)
        if bar < D0 + 2:
            vel *= (bar - D0 + 1) / 3  # 入りはだんだん大きく
        pan = 0.3 if s % 2 == 0 else 0.7
        place(arpL, v * vel * (1 - pan), tm)
        place(arpR, v * vel * pan, tm)
arpL = feedback_delay(arpL, BEAT * 0.75, 0.42, 0.5)
arpR = feedback_delay(arpR, BEAT * 0.75 + 0.01, 0.42, 0.5)

# ---- ライザー(DROP の 2 秒前から、ノイズが上がっていく)----
riser = np.zeros(N)
rl = int(2.0 * SR)
rt = np.arange(rl) / SR
rn = rng.normal(size=rl + 1)
rn = rn[1:] - 0.6 * rn[:-1]
riser_sig = rn * (rt / 2.0) ** 2.2 * 0.09
place(riser, riser_sig, DROP - 2.0)
# OUTRO の手前にも短いもの
place(riser, rn[: int(1.0 * SR)] * (rt[: int(1.0 * SR)] / 1.0) ** 2.5 * 0.06, OUTRO - 1.0)

# ---- ミックス ----
L = padL * duck + arpL * duck + bass * duck + kick + hats * 0.9 + clap * 0.9 + riser * 0.9
R = padR * duck + arpR * duck + bass * duck + kick + hats * 1.1 + clap * 1.1 + riser * 1.1

# 頭と最後のフェード
fade_in = np.clip(t / 0.8, 0, 1)
fade_out = np.clip((LENGTH - t) / 2.5, 0, 1) ** 1.5
L *= fade_in * fade_out
R *= fade_in * fade_out

mix = np.stack([L, R], axis=1)
mix /= np.max(np.abs(mix)) + 1e-9
mix = np.tanh(mix * 1.4) / np.tanh(1.4) * 0.89  # 軽いサチュレーションで音圧を整える

out = sys.argv[1] if len(sys.argv) > 1 else "music.wav"
with wave.open(out, "wb") as w:
    w.setnchannels(2)
    w.setsampwidth(2)
    w.setframerate(SR)
    w.writeframes((mix * 32767).astype("<i2").tobytes())
print("wrote", out)
