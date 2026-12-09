// 本物のアプリの画面(?mock で動かす)を、動画の 1 フレームずつ撮る。
// Playwright の時計を止めて 1/30 秒ずつ進めるので、何度撮っても同じ絵になる。
// 押した場所や寄りたい範囲は promo/app/events.json に書き出し、render.mjs がカメラとカーソルに使う。
// 使い方: cd frontend && node ../promo/capture-app.mjs          (全フレーム → promo/app)
//         cd frontend && node ../promo/capture-app.mjs 3 9.5   (動画のその秒だけ → promo/preview/app-*.png)
import { createRequire } from "node:module"
import { mkdirSync, rmSync, writeFileSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"
import { buildTimeline } from "./timeline.mjs"

const here = dirname(fileURLToPath(import.meta.url))
const frontend = join(here, "..", "frontend")
const require = createRequire(join(frontend, "package.json"))
const { createServer } = await import(require.resolve("vite"))
const { chromium } = require("@playwright/test")

export const W = 1280
export const H = 800
const DPR = 2
const tl = buildTimeline()
const A = tl.actions
const t0 = tl.scenes.app - 0.2 // ウィンドウが出はじめる少し前から
const t1 = tl.scenes.appEnd + 1.0 // 引いていく途中まで
const frames = Math.round((t1 - t0) * tl.fps)
const picks = process.argv.slice(2).map(Number)
const preview = picks.length > 0
const outDir = join(here, preview ? "preview" : "app")
if (!preview) rmSync(outDir, { recursive: true, force: true })
mkdirSync(outDir, { recursive: true })

// モックを動画向けに少し変える(アプリのソースは変えない)
function patchMock(code) {
  const rules = [
    // 話者分離のモデルも入っていることにして、案内のバナーを出さない
    [`installed: kind === "transcribe" && !id.includes("nano")`, `installed: !id.includes("nano") && !id.includes("sortformer")`],
    // 4 行目は聞き違えた形で出し、あとで直す
    [`"ありがとうございます。リリースは来週の水曜を予定しています。"`, `"ありがとうございます。リリースは来週の推量を予定しています。"`],
    // 話者は止めたあとに分ける(本物のアプリと同じ)。録音中は話者なしで出す
    [`utterances: [{ speaker: (i % 2) + 1, start: seg.start, end: seg.end, text }]`, `utterances: undefined`],
    [`emit("live:state", { state: "idle", backlog: 0, file: "", title: "", startedAt: "", error: "", rec, audio: "mock.m4a", editable: true })`,
      `emit("live:state", { state: "speakers", backlog: 0, file: "", title: "", startedAt: "", error: "", rec })
      setTimeout(() => {
        for (const [seq, s] of segs) {
          if (s.status === "done") emit("live:segment", { ...s, utterances: [{ speaker: (seq % 2) + 1, start: s.start, end: s.end, text: s.text }] })
        }
        emit("live:state", { state: "idle", backlog: 0, file: "", title: "", startedAt: "", error: "", rec, audio: "mock.m4a", editable: true })
      }, 1500)`],
    // 再実行すると、少し待って文字になる
    [`Retry: async () => {},`, `Retry: async (seq) => {
      const s = segs.get(seq)
      emit("live:segment", { ...s, status: "pending", error: "", attempts: (s.attempts || 1) + 1 })
      const text = "テストは全部パスしていて、今日中にマージできる見込みです。"
      setTimeout(() => emit("live:segment", { ...s, status: "done", error: "", text }), 1100)
    },`],
    // 書き出すと、書き出した先を返す
    [`Export: async () => "",`, `Export: async (f) => "~/Documents/LiveTranscribe/2026-12-08_1000_週次定例." + f,`],
  ]
  for (const [a, b] of rules) {
    if (!code.includes(a)) throw new Error(`モックに ${a.slice(0, 40)}… が見つかりません`)
    code = code.replace(a, b)
  }
  return code
}

// <audio> を止めた時計で動かす(本物の再生は時計と関係なく進んでしまうため)
function fakeMedia() {
  const st = new WeakMap()
  const s = (el) => {
    if (!st.has(el)) st.set(el, { playing: false, base: 0, at: 0, rate: 1, timer: 0 })
    return st.get(el)
  }
  const now = (el) => {
    const x = s(el)
    return x.playing ? x.base + ((performance.now() - x.at) / 1000) * x.rate : x.base
  }
  const P = HTMLMediaElement.prototype
  Object.defineProperty(P, "paused", { get() { return !s(this).playing } })
  Object.defineProperty(P, "currentTime", {
    get() { return now(this) },
    set(v) { const x = s(this); x.base = v; x.at = performance.now(); this.dispatchEvent(new Event("timeupdate")) },
  })
  P.play = function () {
    const x = s(this)
    if (!x.playing) {
      x.base = now(this); x.at = performance.now(); x.playing = true
      this.dispatchEvent(new Event("play"))
      x.timer = setInterval(() => this.dispatchEvent(new Event("timeupdate")), 100)
    }
    return Promise.resolve()
  }
  P.pause = function () {
    const x = s(this)
    if (x.playing) {
      x.base = now(this); x.playing = false; clearInterval(x.timer)
      this.dispatchEvent(new Event("pause"))
    }
  }
}

// モックの書き換えは、TypeScript を変換する前のソースに当てる(変換後は書式が変わるため)
const patchPlugin = { name: "promo-mock", enforce: "pre", transform: (code, id) => (id.endsWith("/src/dev/mockWails.ts") ? patchMock(code) : null) }
const server = await createServer({ root: frontend, configFile: join(frontend, "vite.config.ts"), plugins: [patchPlugin], server: { port: 5199, strictPort: true, hmr: false }, logLevel: "error" })
await server.listen()
const browser = await chromium.launch({ channel: "chrome" })
const page = await browser.newPage({ viewport: { width: W, height: H }, deviceScaleFactor: DPR, colorScheme: "light" })
await page.clock.install({ time: new Date("2026-12-08T10:00:00+09:00") })
await page.addInitScript(fakeMedia)
// 動きは時計で決めるので、CSS のトランジションは切る(撮るのが遅く、途中の絵がばらつくため)
const NO_TRANSITION = `*, *::before, *::after { transition-duration: 0s !important; transition-delay: 0s !important; caret-color: transparent; }`

const events = [] // { t, kind: "click" | "move", x, y, name }
const rects = {} // name → { t, x, y, w, h }
const center = async (loc) => {
  const b = await loc.boundingBox()
  if (!b) throw new Error(`${loc} が見えません`)
  return { x: b.x + b.width / 2, y: b.y + b.height / 2, b }
}
const rect = async (name, t, loc) => {
  const b = await loc.boundingBox()
  if (b) rects[name] = { t, x: b.x, y: b.y, w: b.width, h: b.height }
}
const click = async (t, name, loc) => {
  const c = await center(loc)
  events.push({ t, kind: "click", x: c.x, y: c.y, name })
  await page.mouse.click(c.x, c.y)
}
const move = async (t, name, loc) => {
  const c = await center(loc)
  events.push({ t, kind: "move", x: c.x, y: c.y, name })
  await page.mouse.move(c.x, c.y)
}

const btn = (name) => page.getByRole("button", { name, exact: true })
const STEPS = [
  [A.record - 0.9, (t) => move(t, "record-near", btn("録音開始"))],
  [A.record, (t) => click(t, "record", btn("録音開始"))],
  [A.record + 0.3, (t) => rect("transcript", t, page.getByRole("region", { name: "文字起こし" }))],
  [A.retry - 1.0, (t) => move(t, "retry-near", btn("再実行"))],
  [A.retry, (t) => click(t, "retry", btn("再実行"))],
  [A.stop, (t) => click(t, "stop", btn("停止"))],
  [A.play - 0.1, (t) => rect("player", t, page.getByRole("region", { name: "音声の再生" }))],
  [A.play, (t) => click(t, "play", btn("再生"))],
  [A.edit - 0.7, (t) => move(t, "row4", page.getByText("推量を予定"))],
  [A.edit, (t) => click(t, "edit", page.getByRole("button", { name: /の区間を編集$/ }).nth(3))],
  [A.select - 0.05, async (t) => {
    const box = page.getByRole("textbox", { name: "1 件目の文" })
    const r = await box.evaluate((el) => {
      const b = el.closest("div.flex.flex-col.gap-3").getBoundingClientRect()
      return { x: b.x, y: b.y, w: b.width, h: b.height }
    })
    rects.editor = { t, ...r }
    const c = await center(box)
    events.push({ t, kind: "move", x: c.x - 60, y: c.y, name: "select" })
    await box.evaluate((el) => {
      const i = el.value.indexOf("推量")
      el.focus()
      el.setSelectionRange(i, i + 2)
    })
  }],
  [A.type, () => page.keyboard.insertText("水曜")],
  [A.save, async (t) => {
    const c = await center(page.getByRole("button", { name: "保存", exact: true }))
    events.push({ t, kind: "click", x: c.x, y: c.y, name: "save" })
    await page.keyboard.press("Meta+Enter")
  }],
  [A.hoverMd, async (t) => {
    await rect("footer", t, page.locator("footer"))
    await move(t, "md", btn("Markdown"))
  }],
  [A.srt, (t) => click(t, "srt", btn("字幕(SRT)"))],
].sort((a, b) => a[0] - b[0])

try {
  await page.goto("http://localhost:5199/?mock")
  await page.addStyleTag({ content: NO_TRANSITION })
  await page.clock.runFor(800)
  await page.getByRole("textbox", { name: "会議名" }).fill("週次定例")
  await page.mouse.move(W * 0.62, H * 0.55)
  events.push({ t: t0, kind: "move", x: W * 0.62, y: H * 0.55, name: "start" })
  await page.clock.runFor(400)

  let step = 0
  let ms = 0 // 撮りはじめからの経過(時計を進めた量)
  const want = new Set(picks.map((p) => Math.round((p - t0) * tl.fps)))
  for (let i = 0; i <= frames; i++) {
    const t = t0 + i / tl.fps
    while (step < STEPS.length && STEPS[step][0] <= t) {
      await STEPS[step][1](STEPS[step][0])
      step++
    }
    const target = Math.round((i * 1000) / tl.fps)
    if (target > ms) await page.clock.runFor(target - ms)
    ms = target
    if (preview && !want.has(i)) continue
    const name = preview ? `app-${t.toFixed(2)}.png` : `${String(i).padStart(4, "0")}.jpg`
    await page.screenshot({ path: join(outDir, name), type: preview ? "png" : "jpeg", ...(preview ? {} : { quality: 92 }) })
    if (!preview && i % 100 === 0) console.log(`${i}/${frames}`)
  }
  if (!preview) writeFileSync(join(outDir, "events.json"), JSON.stringify({ t0, fps: tl.fps, frames: frames + 1, w: W, h: H, events, rects }, null, 2))
  console.log(`done: ${preview ? picks.length : frames + 1} frames → ${outDir}`)
} finally {
  await browser.close()
  await server.close()
}
