// studio.html に撮ったアプリの画面(promo/app)を重ねて 1 フレームずつ描き、
// ナレーション(promo/voice)と BGM を混ぜて promo/out/promo.mp4 にする。
// 先に capture-app.mjs でアプリの画面を撮っておくこと。
// 使い方: cd frontend && node ../promo/render.mjs             (全フレーム → mp4)
//         cd frontend && node ../promo/render.mjs 2 10.5 20   (指定秒だけ → promo/preview/studio-*.png)
import { createRequire } from "node:module"
import { mkdirSync, readFileSync, rmSync } from "node:fs"
import { spawnSync } from "node:child_process"
import { dirname, join } from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"
import { buildTimeline } from "./timeline.mjs"

const here = dirname(fileURLToPath(import.meta.url))
const require = createRequire(join(here, "..", "frontend", "package.json"))
const { chromium } = require("@playwright/test")

const tl = buildTimeline()
const events = JSON.parse(readFileSync(join(here, "app", "events.json"), "utf8"))
const times = process.argv.slice(2).map(Number)
const preview = times.length > 0
const outDir = join(here, preview ? "preview" : "frames")
if (!preview) rmSync(outDir, { recursive: true, force: true })
mkdirSync(outDir, { recursive: true })

const browser = await chromium.launch({ channel: "chrome" })
const page = await browser.newPage({ viewport: { width: 1920, height: 1080 }, deviceScaleFactor: 1 })
await page.goto(pathToFileURL(join(here, "studio.html")).href)
await page.evaluate(() => document.fonts.ready)
await page.evaluate(([a, b]) => window.setup(a, b, "app"), [tl, events])

const total = Math.round(tl.length * tl.fps)
const list = preview
  ? times.map((t) => ({ t, name: `studio-${t.toFixed(2)}.png` }))
  : Array.from({ length: total }, (_, i) => ({ t: i / tl.fps, name: `${String(i).padStart(4, "0")}.jpg` }))
let n = 0
for (const { t, name } of list) {
  await page.evaluate((t) => window.render(t), t)
  await page.screenshot({ path: join(outDir, name), type: preview ? "png" : "jpeg", ...(preview ? {} : { quality: 95 }) })
  if (++n % 100 === 0) console.log(`${n}/${list.length}`)
}
await browser.close()
if (preview) {
  console.log(`done: ${list.length} frames → ${outDir}`)
  process.exit(0)
}

const run = (cmd, args) => {
  const r = spawnSync(cmd, args, { stdio: "inherit" })
  if (r.status !== 0) throw new Error(`${cmd} が失敗しました`)
}
// BGM: アプリの場面でキックが入り、エンドカードで抜ける
const music = join(here, "music.wav")
run("python3", [join(here, "music.py"), music, String(tl.length), String(tl.musicDrop), String(tl.musicOutro)])

// 入力は 0: フレーム、1: BGM、2〜: 台詞。ナレーションを台詞の時刻に置き、声が出ている間は BGM を下げる
const voices = tl.lines.map((l) => ({ ...l, file: join(here, "voice", `${l.id}.wav`) }))
const inputs = ["-i", music, ...voices.flatMap((v) => ["-i", v.file])]
const vf = voices.map((v, i) => `[${i + 2}]aresample=48000,aformat=channel_layouts=stereo,loudnorm=I=-16:TP=-2:LRA=7,aresample=48000,adelay=${Math.round(v.start * 1000)}:all=1[v${i}]`)
const filter = [
  ...vf,
  `${voices.map((_, i) => `[v${i}]`).join("")}amix=inputs=${voices.length}:normalize=0,apad=whole_dur=${tl.length}[vo]`,
  `[vo]asplit[vk][vm]`,
  `[1]aresample=48000,volume=0.2[m]`,
  `[m][vk]sidechaincompress=threshold=0.015:ratio=4:attack=60:release=700[md]`,
  `[md][vm]amix=inputs=2:normalize=0,loudnorm=I=-16:TP=-1.5:LRA=11,aresample=48000[a]`,
].join(";")
mkdirSync(join(here, "out"), { recursive: true })
run("ffmpeg", [
  "-v", "error", "-y",
  "-framerate", String(tl.fps), "-i", join(outDir, "%04d.jpg"),
  ...inputs,
  "-filter_complex", filter,
  "-map", "0:v", "-map", "[a]",
  "-c:v", "libx264", "-preset", "slow", "-crf", "20", "-pix_fmt", "yuv420p", "-movflags", "+faststart",
  "-c:a", "aac", "-b:a", "192k",
  "-t", String(tl.length),
  join(here, "out", "promo.mp4"),
])
console.log(`done: ${total} frames, ${tl.length.toFixed(2)}s → promo/out/promo.mp4`)
