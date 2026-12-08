import { expect, test } from "@playwright/test"
import { existsSync, readFileSync, readdirSync, rmSync } from "node:fs"
import { AUDIO_DONE, FAKE_URL, OUT_DIR } from "./env.ts"

// 手元の mlx_audio.server に本物の音声を流して、アプリ全体を通すテスト。
// LOCAL_ASR_URL と E2E_AUDIO_FILE(日本語の会議音声)があるときだけ動く。
//
//	LOCAL_ASR_URL=http://127.0.0.1:8000 E2E_AUDIO_FILE="$PWD/meeting.wav" mise run e2e-local
//
// E2E_EXPECT に「|」区切りで、文字起こしに含まれてほしい語を渡せる。
const url = process.env.LOCAL_ASR_URL
const audio = process.env.E2E_AUDIO_FILE
const expected = (process.env.E2E_EXPECT ?? "").split("|").filter(Boolean)

test.skip(!url || !audio, "LOCAL_ASR_URL と E2E_AUDIO_FILE を設定すると実行します")

test("本物のローカルサーバーで会議を文字起こしして保存できる", async ({ page }) => {
  test.setTimeout(10 * 60_000) // 初回はモデルのダウンロードを待つ
  await page.goto("/")
  await page.waitForFunction(() => Boolean((window as any).go?.main?.App && (window as any).runtime))

  await page.getByRole("button", { name: "設定" }).click()
  const dialog = page.getByRole("dialog", { name: "設定" })
  await dialog.getByPlaceholder("http://127.0.0.1:8000").fill(url!)
  await dialog.getByRole("button", { name: "保存", exact: true }).click()
  await expect(dialog).toBeHidden()

  const fakeBefore = (await (await fetch(`${FAKE_URL}/__calls`)).json()).length
  rmSync(AUDIO_DONE, { force: true })
  await page.getByRole("textbox", { name: "会議名" }).fill("本物ローカル")
  await page.getByRole("button", { name: "録音開始" }).click()
  // 音声を流し終えたら止め、残りの区間が返るのを待つ
  await expect(page.getByText("録音中")).toBeVisible({ timeout: 30_000 })
  // アプリが WAV を流し終えるのを待ち、最後の発話のあとの無音で区切らせる
  await expect.poll(() => existsSync(AUDIO_DONE), { timeout: 5 * 60_000 }).toBe(true)
  await page.waitForTimeout(3_000)
  await page.getByRole("button", { name: "停止" }).click()
  await expect(page.getByText("停止中")).toBeVisible({ timeout: 5 * 60_000 })

  const transcript = page.getByRole("region", { name: "文字起こし" })
  const shown = await transcript.innerText()
  console.log(`--- 画面の文字起こし ---\n${shown}`)
  await expect(transcript.getByRole("button", { name: "再送" })).toHaveCount(0) // 失敗した区間がない

  // 実際にサーバーへ送り、文字起こしが返ってきたことを Go 側の状態で確かめる
  const status = await page.evaluate(() => (window as any).go.main.App.GetStatus())
  const segments: { status: string; text: string }[] = status.segments ?? []
  expect(segments.length, "区間が 1 つもできていない").toBeGreaterThan(0)
  expect(segments.filter((s) => s.status !== "done"), "終わっていない区間がある").toEqual([])
  const texts = segments.map((s) => s.text.trim()).filter(Boolean)
  expect(texts.length, "文字起こしが空のまま").toBeGreaterThan(0)
  // 偽サーバー(同時に起動している)ではなく、本物のサーバーに送っている
  const fake = await (await fetch(`${FAKE_URL}/__calls`)).json()
  expect(fake.length, "偽サーバーに送っている").toBe(fakeBefore)
  for (const text of texts) expect(text).not.toMatch(/^E2E 発話/)
  // 画面にも同じ文字起こしが出ている
  // 画面には各区間の本文が 1 行ずつ、件数・順番どおりに出ている(同じ本文の区間が 2 つあっても数える)
  const norm = (t: string) => t.replace(/\s+/g, " ").trim()
  const rows = await transcript.locator("li > p").allInnerTexts()
  expect(rows.map(norm)).toEqual(texts.map(norm))

  // 今回の録音の保存ファイルを読む(前の実行のファイルで通らないように、名前で探さない)
  expect(status.file, "保存ファイル").toBeTruthy()
  // 同じ会議名のファイル(同じ分なら _2 などの連番が付く)も含めて、この録音の 1 つだけ
  expect(readdirSync(OUT_DIR).filter((f: string) => /_本物ローカル(_\d+)?\.md$/.test(f))).toHaveLength(1)
  const md = readFileSync(status.file, "utf8")
  console.log(`--- 保存された Markdown ---\n${md}`)
  // Markdown にも同じ件数・順番で入っている
  // 見出しと開始時刻のあとは区間の段落だけが並ぶ(余分な行や段落はない)
  const head = md.match(/^# 本物ローカル\n\n開始: \d{4}-\d\d-\d\d \d\d:\d\d:\d\d\n\n/)
  expect(head, "Markdown の見出しと開始時刻").not.toBeNull()
  // 各区間は時刻つきの 1 段落(本文の改行は空白 1 つにまとめる。Go の transcript.oneLine と同じ)
  const oneLine = (t: string) =>
    t
      .split(/[\r\n\u2028\u2029]/)
      .map((l) => l.trim())
      .filter(Boolean)
      .join(" ")
  const parts = md.slice(head![0].length).split(/^\*\*\[\d\d:\d\d:\d\d\]\*\* /m)
  expect(parts[0]).toBe("")
  expect(parts.slice(1)).toEqual(texts.map((t) => `${oneLine(t)}\n\n`))
  // 期待する語は、区間の本文から探す(見出しの「開始:」などに当たって通らないように)
  const body = texts.join("\n")
  for (const word of expected) expect(body, `「${word}」が文字起こしにない`).toContain(word)
})
