// サムネイル(1280x720 と 1920x1080)を書き出す。右側の画面は capture-app.mjs で撮ったフレームを使う。
// 使い方: cd frontend && node ../promo/thumb.mjs
import { createRequire } from "node:module"
import { mkdirSync, readFileSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"

const here = dirname(fileURLToPath(import.meta.url))
const require = createRequire(join(here, "..", "frontend", "package.json"))
const { chromium } = require("@playwright/test")

// 直した行を保存して、全部の行に話者が付いたところ
const ev = JSON.parse(readFileSync(join(here, "app", "events.json"), "utf8"))
const save = ev.events.find((e) => e.name === "save")
const frame = String(Math.round((save.t + 1.0 - ev.t0) * ev.fps)).padStart(4, "0")

mkdirSync(join(here, "out"), { recursive: true })
const browser = await chromium.launch({ channel: "chrome" })
for (const [w, scale] of [[1280, 2 / 3], [1920, 1]]) {
  const page = await browser.newPage({ viewport: { width: 1920, height: 1080 }, deviceScaleFactor: scale })
  await page.goto(pathToFileURL(join(here, "studio.html")).href + `?thumb=app/${frame}.jpg`)
  await page.evaluate(() => document.fonts.ready)
  await page.waitForFunction(() => [...document.images].every((i) => i.complete))
  await page.screenshot({ path: join(here, "out", `thumbnail-${w}.png`) })
  await page.close()
}
await browser.close()
console.log("ok")
