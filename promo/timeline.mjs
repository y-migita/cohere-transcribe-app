// ナレーションの長さ(voice/<id>.wav)から、場面と台詞の時刻を決める。
// capture-app.mjs(アプリの画面を撮る)と render.mjs(合成する)の両方がこれを使う。
// 時刻はすべて動画の先頭からの秒。
import { readFileSync, existsSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

const here = dirname(fileURLToPath(import.meta.url))
export const FPS = 30
const cfg = JSON.parse(readFileSync(join(here, "narration.json"), "utf8"))

// WAV のヘッダーから長さ(秒)を読む
function wavSeconds(path) {
  const b = readFileSync(path)
  let off = 12
  let rate = 0, bytesPerSec = 0
  while (off + 8 <= b.length) {
    const id = b.toString("ascii", off, off + 4)
    const size = b.readUInt32LE(off + 4)
    if (id === "fmt ") { rate = b.readUInt32LE(off + 12); bytesPerSec = b.readUInt32LE(off + 16) }
    if (id === "data") return size / bytesPerSec
    off += 8 + size + (size % 2)
  }
  throw new Error(`${path}: data チャンクがありません`)
}

export function buildTimeline() {
  const dur = {}
  for (const l of cfg.lines) {
    const p = join(here, "voice", `${l.id}.wav`)
    dur[l.id] = existsSync(p) ? wavSeconds(p) : 3 // まだ作っていない行は 3 秒として仮に組む
  }
  const lines = []
  const say = (id, at) => {
    const l = cfg.lines.find((x) => x.id === id)
    lines.push({ id, caption: l.caption, start: at, end: at + dur[id] })
    return at + dur[id]
  }

  // 1. つかみ
  let t = 0.6
  const introEnd = say("intro", t)
  // 2. ローカルで動くこと
  const localStart = introEnd + 0.9
  const localEnd = say("local", localStart)
  // 3. アプリの画面(ウィンドウが出てから 0.9 秒で話し始める)
  const app = localEnd + 0.7
  t = app + 0.9
  const rec = t
  t = say("record", t) + 0.5
  const click = rec + 1.1 // 録音開始を押す
  // 失敗の表示(押してから 4.8 秒)が出てから
  const retry = Math.max(t, click + 5.0)
  const retryAt = retry + Math.min(dur.retry * 0.7, 2.4)
  t = say("retry", retry) + 0.5
  // 再実行が文字になってから止める(話者は止めたあとに分ける)
  const speaker = Math.max(t, retryAt + 1.5)
  t = say("speaker", speaker) + 0.6
  const edit = t
  t = Math.max(say("edit", t) + 0.6, edit + 5.0) // 再生して、直して、保存するまで
  const exp = t
  t = say("export", t) + 1.0
  const appEnd = t
  // 4. エンドカード
  const outro = appEnd + 0.6
  const outroEnd = say("outro", outro + 0.5)
  const length = Math.ceil((outroEnd + 1.8) * FPS) / FPS

  // アプリの中の操作(動画の秒)。カーソルはこの時刻に着いて押す
  const actions = {
    record: click,
    retry: retryAt, // 再実行を押す
    stop: speaker + 0.35, // 停止(1.5 秒後に話者が付く)
    play: edit + 0.3, // 再生
    edit: edit + 1.5, // 区間の編集を開く
    select: edit + 2.2, // 直す語を選ぶ
    type: edit + 2.7, // 打ち込む
    save: edit + 3.7, // ⌘↩ で保存
    hoverMd: exp + 0.4,
    srt: exp + Math.min(dur.export * 0.55, 2.6), // 字幕(SRT)で書き出す
  }
  return {
    fps: FPS, length, lines, actions,
    scenes: { intro: 0, local: localStart - 0.35, app, appEnd, outro },
    musicDrop: app, musicOutro: outro,
  }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) console.log(JSON.stringify(buildTimeline(), null, 2))
