import { fileURLToPath } from "node:url"
import { dirname, join } from "node:path"

const here = dirname(fileURLToPath(import.meta.url))

export const TMP = join(here, ".tmp")
export const OUT_DIR = join(TMP, "out")
export const CONFIG_FILE = join(TMP, "config", "settings.json")
export const FAKE_PORT = 34156
export const APP_PORT = 34155
export const VITE_PORT = 34157
export const FAKE_URL = `http://127.0.0.1:${FAKE_PORT}`
// アプリが WAV を流し終えたときに作るファイル
export const AUDIO_DONE = join(TMP, "audio-done")
