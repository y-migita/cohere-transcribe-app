import { fileURLToPath } from "node:url"
import { dirname, join } from "node:path"

const here = dirname(fileURLToPath(import.meta.url))

export const TMP = join(here, ".tmp")
export const OUT_DIR = join(TMP, "out")
export const CONFIG_FILE = join(TMP, "config", "settings.json")
export const MODELS_DIR = join(TMP, "models")
export const SPEECH_FILE = join(TMP, "speech.wav")
// 話者分離の代わりに、この秒数ごとに話者 1・2 を交互に割り当てる(偽サーバーの区間に合わせて 10 秒)
export const FAKE_DIARIZE_SECONDS = 10
export const FAKE_PORT = 34156
export const APP_PORT = 34155
export const VITE_PORT = 34157
export const FAKE_URL = `http://127.0.0.1:${FAKE_PORT}`
// アプリが WAV を流し終えたときに作るファイル
export const AUDIO_DONE = join(TMP, "audio-done")
