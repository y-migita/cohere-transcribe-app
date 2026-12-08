// promo.html を 1 フレームずつ描いて PNG にする。
// 使い方: cd frontend && node ../promo/render.mjs            (全 900 フレーム → promo/frames)
//         cd frontend && node ../promo/render.mjs 2 10.5 20  (指定秒だけ → promo/preview)
import { createRequire } from "node:module"
import { mkdirSync, rmSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"

const here = dirname(fileURLToPath(import.meta.url))
const frontend = join(here, "..", "frontend")
const require = createRequire(join(frontend, "package.json"))
const { chromium } = require("@playwright/test")

const FPS = 30
const DURATION = 30
const times = process.argv.slice(2).map(Number)
const preview = times.length > 0
const outDir = join(here, preview ? "preview" : "frames")
if (!preview) rmSync(outDir, { recursive: true, force: true })
mkdirSync(outDir, { recursive: true })

const browser = await chromium.launch({ channel: "chrome" })
const page = await browser.newPage({ viewport: { width: 1920, height: 1080 }, deviceScaleFactor: 1 })
await page.goto(pathToFileURL(join(here, "promo.html")).href)
await page.evaluate(() => document.fonts.ready)

const list = preview ? times.map((t) => ({ t, name: `t${t.toFixed(2)}.png` })) : Array.from({ length: FPS * DURATION }, (_, i) => ({ t: i / FPS, name: `${String(i).padStart(4, "0")}.png` }))
let n = 0
for (const { t, name } of list) {
  await page.evaluate((t) => window.render(t), t)
  await page.screenshot({ path: join(outDir, name), type: "png" })
  if (++n % 100 === 0) console.log(`${n}/${list.length}`)
}
await browser.close()
console.log(`done: ${list.length} frames → ${outDir}`)
