// サムネイル(1280x720 と 1920x1080)を書き出す。使い方: cd frontend && node ../promo/thumb.mjs
import { createRequire } from "node:module"
import { mkdirSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"

const here = dirname(fileURLToPath(import.meta.url))
const require = createRequire(join(here, "..", "frontend", "package.json"))
const { chromium } = require("@playwright/test")

mkdirSync(join(here, "out"), { recursive: true })
const browser = await chromium.launch({ channel: "chrome" })
for (const [w, scale] of [[1280, 2 / 3], [1920, 1]]) {
  const page = await browser.newPage({ viewport: { width: 1920, height: 1080 }, deviceScaleFactor: scale })
  await page.goto(pathToFileURL(join(here, "promo.html")).href + "?thumb")
  await page.evaluate(() => document.fonts.ready)
  await page.waitForFunction(() => [...document.images].every((i) => i.complete))
  await page.screenshot({ path: join(here, "out", `thumbnail-${w}.png`) })
  await page.close()
}
await browser.close()
console.log("ok")
