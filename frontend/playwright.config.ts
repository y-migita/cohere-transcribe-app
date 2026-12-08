import { defineConfig } from "@playwright/test"
import { existsSync, mkdirSync, realpathSync } from "node:fs"
import { isAbsolute, join, sep } from "node:path"
import {
  APP_PORT,
  AUDIO_DONE,
  FAKE_DIARIZE_SECONDS,
  FAKE_PORT,
  FAKE_URL,
  MODELS_DIR,
  SPEECH_FILE,
  TMP,
  VITE_PORT,
} from "./e2e/env.ts"

// E2E_REAL=1 なら、偽サーバーではなく本物のモデル(~/Library/Application Support/LiveTranscribe/models)で
// 文字起こしと話者分離をする(real-local.spec.ts 用)
const real = process.env.E2E_REAL === "1"

// 本物の会議音声(real-local.spec.ts 用)。アプリは別のフォルダから起動するので絶対パスに限り、
// 起動のたびに片付ける .tmp の中に置かれていたら、消す前に止める(大文字小文字やリンクの違いも同じ場所とみなす)
function audioFile(): string {
  const input = process.env.E2E_AUDIO_FILE
  if (!input) return SPEECH_FILE
  if (!isAbsolute(input)) throw new Error(`E2E_AUDIO_FILE は絶対パスで指定してください(${input})`)
  if (!existsSync(input)) throw new Error(`E2E_AUDIO_FILE が見つかりません(${input})`)
  mkdirSync(TMP, { recursive: true })
  const real = realpathSync(input).toLowerCase()
  const tmp = realpathSync(TMP).toLowerCase()
  if (real === tmp || real.startsWith(tmp + sep)) {
    throw new Error(`E2E_AUDIO_FILE を ${TMP} の外に置いてください(E2E の起動のたびに片付けます)`)
  }
  return input
}

// アプリ本体(Go)を開発モード + e2e タグでビルドして動かし、ブラウザから Go のバインディング越しに操作する。
// マイクの代わりに WAV を、文字起こしのエンジンの代わりに偽サーバーを使うので、マイクやモデルは要らない。
export default defineConfig({
  testDir: "./e2e",
  timeout: 90_000,
  workers: 1,
  fullyParallel: false,
  reporter: [["list"]],
  use: {
    baseURL: `http://localhost:${APP_PORT}`,
    channel: "chrome",
    headless: true,
    viewport: { width: 1100, height: 780 },
    trace: "retain-on-failure",
  },
  webServer: [
    {
      command: "node e2e/fake-server.mjs",
      url: `${FAKE_URL}/health`,
      reuseExistingServer: false,
      env: { FAKE_SERVER_PORT: String(FAKE_PORT) },
    },
    {
      command: `npx vite --port ${VITE_PORT} --strictPort`,
      url: `http://localhost:${VITE_PORT}`,
      reuseExistingServer: false,
    },
    {
      // 開発モードのアプリは devserver に Go のバインディングを出し、画面は Vite から取る
      command: "sh e2e/start-app.sh",
      url: `http://localhost:${APP_PORT}`,
      timeout: 240_000,
      reuseExistingServer: false,
      env: {
        devserver: `localhost:${APP_PORT}`,
        frontenddevserverurl: `http://localhost:${VITE_PORT}`,
        loglevel: "Warning",
        LIVE_TRANSCRIBE_CONFIG_DIR: join(TMP, "config"),
        // real-local.spec.ts では本物の会議音声に差し替える
        LIVE_TRANSCRIBE_AUDIO_FILE: audioFile(),
        LIVE_TRANSCRIBE_AUDIO_SPEED: "4",
        LIVE_TRANSCRIBE_AUDIO_DONE: AUDIO_DONE,
        // 「取り込む」で選ぶファイル(録音と同じ音声)
        LIVE_TRANSCRIBE_IMPORT_FILE: audioFile(),
        ...(real
          ? {}
          : {
              LIVE_TRANSCRIBE_ASR_URL: FAKE_URL,
              LIVE_TRANSCRIBE_MODELS_DIR: MODELS_DIR,
              LIVE_TRANSCRIBE_FAKE_DIARIZE: String(FAKE_DIARIZE_SECONDS),
            }),
      },
    },
  ],
})
