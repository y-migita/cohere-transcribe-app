// アプリの実際の画面を、モック(?mock)で動かして撮る。
import { createRequire } from "node:module"
import { fileURLToPath } from "node:url"
import { dirname, join } from "node:path"

const here = dirname(fileURLToPath(import.meta.url))
const frontend = join(here, "..", "frontend")
const require = createRequire(join(frontend, "package.json"))
const { createServer } = await import(require.resolve("vite"))
const { chromium } = require("@playwright/test")

const server = await createServer({ root: frontend, configFile: join(frontend, "vite.config.ts"), server: { port: 5199, strictPort: true }, logLevel: "error" })
await server.listen()
const browser = await chromium.launch({ channel: "chrome" })
const page = await browser.newPage({ viewport: { width: 1100, height: 720 }, deviceScaleFactor: 2 })
const shot = (name) => page.screenshot({ path: join(here, "shots", `${name}.png`) })
try {
  await page.goto("http://localhost:5199/?mock")
  await page.getByRole("textbox", { name: "会議名" }).fill("週次定例")
  await page.waitForTimeout(600)
  await shot("01-idle")
  await page.getByRole("button", { name: "録音" }).click()
  await page.waitForTimeout(3500)
  await shot("02-recording")
  await page.waitForTimeout(4500)
  await shot("03-transcribed")
  await page.getByRole("button", { name: "設定" }).first().click()
  await page.waitForTimeout(800)
  await shot("04-settings")
} finally {
  await browser.close()
  await server.close()
}
