import { expect, test, type Page } from "@playwright/test"
import { readFileSync, readdirSync } from "node:fs"
import { join } from "node:path"
import { CONFIG_FILE, FAKE_URL, OUT_DIR } from "./env.ts"

const MODEL = "cohere-transcribe-2.0-q8"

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

test("E2E 用の一時フォルダを向き、モデルのダウンロードを求めずに動いている", async ({ page }) => {
  await openApp(page)
  await expect(page.getByText("Cohere Transcribe 2 ・ 日本語")).toBeVisible()
  // 偽サーバーに送るので、モデルはすべてあるものとして扱う
  await expect(page.getByRole("region", { name: "モデルのダウンロード" })).toHaveCount(0)
  await expect(page.getByRole("button", { name: "録音開始" })).toBeEnabled()
  await page.getByRole("button", { name: "設定" }).click()
  const dialog = page.getByRole("dialog", { name: "設定" })
  await expect(dialog.getByRole("radio", { name: /^Cohere Transcribe 2 精度/ })).toBeChecked()
  await expect(dialog.getByRole("radio", { name: /Nemotron/ })).toBeChecked()
  await expect(dialog.getByRole("switch", { name: "話者を分ける" })).toBeChecked()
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
  await dialog.getByRole("radio", { name: /Cohere Transcribe 2 nano/ }).check()
  await dialog.getByRole("button", { name: "保存", exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByText("Cohere Transcribe 2 nano ・ 日本語")).toBeVisible()
  expect(saved().model).toBe("cohere-transcribe-2.0-nano-q8")
  expect(saved()).not.toHaveProperty("serverUrl")

  // 次のテストのために戻す
  await page.getByRole("button", { name: "設定" }).click()
  await dialog.getByRole("radio", { name: /^Cohere Transcribe 2 精度/ }).check()
  await dialog.getByRole("button", { name: "保存", exact: true }).click()
  await expect(page.getByText("Cohere Transcribe 2 ・ 日本語")).toBeVisible()
  expect(saved().model).toBe(MODEL)
})

test("録音→区切って送信→失敗の再実行→停止→自動保存まで通る", async ({ page }) => {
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
  // 文字起こしを終えたら、録音全体の話者を分けてから止まる
  await expect(page.getByText("停止中")).toBeVisible({ timeout: 20_000 })

  await transcript.getByRole("button", { name: "再実行" }).click()
  await expect(transcript.getByText("E2E 発話 1")).toBeVisible({ timeout: 20_000 })
  await expect(transcript.getByRole("button", { name: "再実行" })).toHaveCount(0)

  // 画面には 3 区間の本文が 1 回ずつ、順番どおりに、話者を付けて出ている。
  // 偽の話者分離は 10 秒ごとに話者 1・2 を交互に割り当てる(区間は 0〜10・10〜20・20〜25 秒)。
  // 止めたあとに再送した区間も、分けておいた話者で書く
  const wanted = ["E2E 発話 0", "E2E 発話 1", "E2E 発話 2"]
  const speakers = [1, 2, 1]
  const rows = wanted.map((t, i) => `話者${speakers[i]}${t}`)
  await expect.poll(() => transcript.locator("li p").allInnerTexts()).toEqual(rows)
  const status = await page.evaluate(() => (window as any).go.main.App.GetStatus())
  expect(status.segments.map((s: { text: string }) => s.text)).toEqual(wanted)
  expect(status.speakers).toBe(2)

  // 偽サーバーが受け取ったリクエスト: 3 区間 + 再送 1 回、フィールドは OpenAI 互換の形
  const got = await calls()
  expect(got.map((c) => c.seq).sort()).toEqual([0, 1, 1, 2])
  for (const c of got) {
    expect(c.fields).toEqual({
      model: MODEL,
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
  expectMarkdown(md, "E2E定例", wanted.map((t, i) => [speakers[i], t]))

  // 録音の音声は議事録の隣に m4a で保存し、アセットサーバーから画面に渡して再生できる
  const m4a = files[0].replace(/\.md$/, ".m4a")
  await expect.poll(() => readdirSync(OUT_DIR).includes(m4a), { timeout: 10_000 }).toBe(true)
  const player = page.getByRole("region", { name: "音声の再生" })
  await expect(player.getByRole("button", { name: "再生" })).toBeEnabled({ timeout: 10_000 })
  const served = await page.evaluate(async (rec) => {
    const r = await fetch(`/recording-audio?rec=${rec}`)
    return { status: r.status, type: r.headers.get("content-type"), bytes: (await r.arrayBuffer()).byteLength }
  }, status.rec)
  expect(served).toEqual({ status: 200, type: "audio/mp4", bytes: readFileSync(join(OUT_DIR, m4a)).length })

  // 区間を直すと、自動保存の Markdown に反映する
  await transcript.getByRole("listitem").filter({ hasText: "E2E 発話 1" }).hover()
  await transcript.getByRole("button", { name: /の区間を編集$/ }).nth(1).click()
  const text = transcript.getByRole("textbox", { name: "1 件目の文" })
  await text.fill("E2E で直した文")
  await transcript.getByRole("button", { name: "保存" }).click()
  await expect(transcript.getByText("E2E で直した文")).toBeVisible()
  await expect.poll(readMd, { timeout: 5_000 }).toContain("E2E で直した文")
})

test("音声ファイルを取り込むと、最後まで文字起こしして止まり、話者を分けて保存する", async ({ page }) => {
  await openApp(page)
  const before = (await calls()).length
  await page.getByRole("button", { name: "音声ファイルを取り込む" }).click()
  // ファイルを流し終えたら自分で止まり、話者を分けてから停止中に戻る
  await expect(page.getByText("停止中")).toBeVisible({ timeout: 60_000 })

  const transcript = page.getByRole("region", { name: "文字起こし" })
  const wanted = ["E2E 発話 0", "E2E 発話 1", "E2E 発話 2"]
  const speakers = [1, 2, 1]
  await expect
    .poll(() => transcript.locator("li p").allInnerTexts())
    .toEqual(wanted.map((t, i) => `話者${speakers[i]}${t}`))

  // 録音と同じ音声を、前から順に重ならず送っている(取り込みは送れる分だけ待ちながら流すので、落としていない)
  const got = (await calls()).slice(before)
  expect(got.map((c) => c.seq)).toEqual([0, 1, 2])
  let end = 0
  for (const c of got) {
    expect(c.audioError).toBe("")
    expect(c.fixtureOffset).toBeGreaterThanOrEqual(end)
    end = c.fixtureOffset + c.samples
  }

  // ファイル名を会議名にして保存する
  const status = await page.evaluate(() => (window as any).go.main.App.GetStatus())
  expect(status.title).toBe("speech")
  expect(status.file).toMatch(/_speech\.md$/)
  await expect.poll(() => readFileSync(status.file, "utf8")).toContain("話者2:")
  expectMarkdown(readFileSync(status.file, "utf8"), "speech", wanted.map((t, i) => [speakers[i], t]))
})

// expectMarkdown は、見出しと開始時刻のあとに、話者つきの区間の段落だけが順番どおりに並ぶことを確かめる
// (余分な行や段落はない)
function expectMarkdown(md: string, title: string, lines: [number, string][]) {
  const head = md.match(new RegExp(`^# ${title}\\n\\n開始: \\d{4}-\\d\\d-\\d\\d \\d\\d:\\d\\d:\\d\\d\\n\\n`))
  expect(head, "Markdown の見出しと開始時刻").not.toBeNull()
  const parts = md.slice(head![0].length).split(/^\*\*\[\d\d:\d\d:\d\d\] /m)
  expect(parts[0]).toBe("")
  expect(parts.slice(1)).toEqual(lines.map(([sp, t]) => `話者${sp}:** ${t}\n\n`))
  expect(md).not.toContain("文字起こしに失敗")
}
