import { expect, test, type Page } from "@playwright/test"
import { readFileSync, readdirSync } from "node:fs"
import { join } from "node:path"
import { CONFIG_FILE, FAKE_URL, OUT_DIR } from "./env.ts"

test.describe.configure({ mode: "serial" })

type Call = {
  seq: number
  fileName: string
  fileType: string
  fileBytes: number
  riff: string
  audioError: string
  pcmSha256: string
  seconds: number
  samples: number
  fixtureOffset: number
  authorization: string
  fields: Record<string, string>
}

async function calls(): Promise<Call[]> {
  return (await fetch(`${FAKE_URL}/__calls`)).json()
}

async function openApp(page: Page) {
  await page.goto("/")
  // Go のバインディングとランタイムが届くまで待つ
  await page.waitForFunction(() => Boolean((window as any).go?.main?.App && (window as any).runtime))
  await expect(page.getByRole("button", { name: "設定" })).toBeVisible()
}

test("E2E 用の一時フォルダと偽サーバーを向いて動いている", async ({ page }) => {
  await openApp(page)
  await expect(page.getByText("Transcribe 2 ・ 日本語")).toBeVisible()
  await page.getByRole("button", { name: "設定" }).click()
  const dialog = page.getByRole("dialog", { name: "設定" })
  await expect(dialog.getByPlaceholder("http://127.0.0.1:8000")).toHaveValue(FAKE_URL)
  await expect(dialog.getByRole("textbox").last()).toHaveValue(OUT_DIR)
  await dialog.getByRole("button", { name: "キャンセル" }).click()
  await expect(dialog).toBeHidden()
  expect(await calls()).toHaveLength(0)
})

test("モデルの変更が settings.json に保存される", async ({ page }) => {
  await openApp(page)
  const dialog = page.getByRole("dialog", { name: "設定" })
  const saved = () => JSON.parse(readFileSync(CONFIG_FILE, "utf8"))

  await page.getByRole("button", { name: "設定" }).click()
  await dialog.getByRole("combobox").first().click()
  await page.getByRole("option", { name: /Nano 8bit/ }).click()
  await dialog.getByRole("button", { name: "保存", exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByText("Transcribe 2 Nano 8bit ・ 日本語")).toBeVisible()
  expect(saved().model).toBe("mlx-community/cohere-transcribe-2.0-nano-8bit")
  expect(saved().serverUrl).toBe(FAKE_URL)

  // 次のテストのために戻す
  await page.getByRole("button", { name: "設定" }).click()
  await dialog.getByRole("combobox").first().click()
  await page.getByRole("option", { name: /約 4\.3GB/ }).click()
  await dialog.getByRole("button", { name: "保存", exact: true }).click()
  await expect(page.getByText("Transcribe 2 ・ 日本語")).toBeVisible()
  expect(saved().model).toBe("CohereLabs/cohere-transcribe-2.0")
})

test("録音→区切って送信→失敗の再送→停止→自動保存まで通る", async ({ page }) => {
  await openApp(page)
  const transcript = page.getByRole("region", { name: "文字起こし" })

  await page.getByRole("textbox", { name: "会議名" }).fill("E2E定例")
  await page.getByRole("button", { name: "録音開始" }).click()
  await expect(page.getByText("録音中", { exact: true })).toBeVisible()
  await expect(page.getByRole("textbox", { name: "会議名" })).toBeDisabled()

  await expect(transcript.getByText("E2E 発話 0")).toBeVisible({ timeout: 20_000 })
  await expect(transcript.getByText("文字起こしサーバーのエラー (400): simulated failure")).toBeVisible({ timeout: 20_000 })
  await expect(transcript.getByText("E2E 発話 2")).toBeVisible({ timeout: 20_000 })

  await page.getByRole("button", { name: "停止" }).click()
  await expect(page.getByText("停止中")).toBeVisible({ timeout: 20_000 })

  await transcript.getByRole("button", { name: "再送" }).click()
  await expect(transcript.getByText("E2E 発話 1")).toBeVisible({ timeout: 20_000 })
  await expect(transcript.getByRole("button", { name: "再送" })).toHaveCount(0)

  // 画面には 3 区間の本文が 1 回ずつ、順番どおりに出ている
  const wanted = ["E2E 発話 0", "E2E 発話 1", "E2E 発話 2"]
  expect(await transcript.locator("li > p").allInnerTexts()).toEqual(wanted)
  const status = await page.evaluate(() => (window as any).go.main.App.GetStatus())
  expect(status.segments.map((s: { text: string }) => s.text)).toEqual(wanted)

  // 偽サーバーが受け取ったリクエスト: 3 区間 + 再送 1 回、フィールドは mlx-audio の仕様どおり
  const got = await calls()
  expect(got.map((c) => c.seq).sort()).toEqual([0, 1, 1, 2])
  for (const c of got) {
    expect(c.fields).toEqual({
      model: "CohereLabs/cohere-transcribe-2.0",
      language: "ja",
      response_format: "verbose_json",
      word_timestamps: "true",
    })
    expect(c.authorization).toBe("")
    expect(c.fileType).toBe("audio/wav")
    expect(c.riff).toBe("RIFF")
    expect(c.audioError).toBe("") // 偽サーバーが WAV として読めた
    // 9 秒前後の区間 = 16kHz × 2 バイト × 秒
    expect(c.fileBytes).toBeGreaterThan(16000 * 2 * 4)
    expect(c.fileBytes).toBeLessThan(16000 * 2 * 26)
    // 44 バイトのヘッダーのあとが、宣言どおりの長さの音声
    expect(c.seconds * 16000 * 2 + 44).toBe(c.fileBytes)
    expect(c.seconds).toBeGreaterThan(4)
  }

  // 再送は、最初に送った区間とまったく同じ音声を送り直している
  // 各区間は、流した音声を前から順に重ならず切り出したもの(全区間に同じ音声を送っていない)
  const firstCalls = [0, 1, 2].map((seq) => got.find((c) => c.seq === seq)!)
  let end = 0
  for (const c of firstCalls) {
    expect(c.fixtureOffset, `区間 ${c.seq} の音声が流した音声と一致しない`).toBeGreaterThanOrEqual(end)
    end = c.fixtureOffset + c.samples
  }
  expect(firstCalls[0].fixtureOffset).toBe(0)
  // 流した音声の発話(トーン)の部分は、どれかの区間にすべて入っている(途中を落としていない)。
  // fake-server.mjs の fixtureAudio: 0.5〜9.5 秒 / 10.5〜19.5 秒 / 20.5〜24.5 秒
  const speech = [
    [0.5, 9.5],
    [10.5, 19.5],
    [20.5, 24.5],
  ].map(([a, b]) => [a * 16000, b * 16000])
  for (const [from, to] of speech) {
    const covered = firstCalls.some((c) => c.fixtureOffset <= from && c.fixtureOffset + c.samples >= to)
    expect(covered, `発話 ${from / 16000}〜${to / 16000} 秒がどの区間にも収まっていない`).toBe(true)
  }
  const retried = got.filter((c) => c.seq === 1)
  expect(retried[0].pcmSha256).not.toBe("")
  expect(retried[1].pcmSha256).toBe(retried[0].pcmSha256)

  // 自動保存の Markdown に、全区間が順番どおり入っている(画面の更新のあとに保存するので、書かれるまで待つ)
  const files = readdirSync(OUT_DIR).filter((f: string) => f.endsWith("_E2E定例.md"))
  expect(files).toHaveLength(1)
  const readMd = () => readFileSync(join(OUT_DIR, files[0]), "utf8")
  await expect.poll(readMd, { timeout: 5_000 }).not.toContain("文字起こしに失敗")
  const md = readMd()
  // 見出しと開始時刻のあとは、区間の段落だけが 3 つ、順番どおりに並ぶ(余分な行や段落はない)
  const head = md.match(/^# E2E定例\n\n開始: \d{4}-\d\d-\d\d \d\d:\d\d:\d\d\n\n/)
  expect(head, "Markdown の見出しと開始時刻").not.toBeNull()
  const parts = md.slice(head![0].length).split(/^\*\*\[\d\d:\d\d:\d\d\]\*\* /m)
  expect(parts[0]).toBe("")
  expect(parts.slice(1)).toEqual(wanted.map((t) => `${t}\n\n`))
  expect(md).not.toContain("文字起こしに失敗")
})
