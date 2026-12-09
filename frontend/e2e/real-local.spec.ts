import { expect, test } from "@playwright/test"
import { readFileSync } from "node:fs"
import { FAKE_URL } from "./env.ts"

// 本物のモデル(transcribe.cpp)で、音声ファイルの取り込みから話者分離・保存までアプリ全体を通すテスト。
// E2E_REAL=1 と E2E_AUDIO_FILE(日本語の会議音声)があるときだけ動く。モデルは先にアプリでダウンロードしておく。
//
//	E2E_AUDIO_FILE="$PWD/meeting.wav" mise run e2e-real
//
// E2E_EXPECT に「|」区切りで、文字起こしに含まれてほしい語を渡せる。
const real = process.env.E2E_REAL === "1"
const audio = process.env.E2E_AUDIO_FILE
const expected = (process.env.E2E_EXPECT ?? "").split("|").filter(Boolean)

test.skip(!real || !audio, "E2E_REAL=1 と E2E_AUDIO_FILE を設定すると実行します")

test("本物のモデルで音声ファイルを文字起こしし、話者を分けて保存できる", async ({ page }) => {
  test.setTimeout(30 * 60_000)
  await page.goto("/")
  await page.waitForFunction(() => Boolean((window as any).go?.main?.App && (window as any).runtime))
  await expect(page.getByRole("button", { name: "設定" })).toBeVisible()
  // 使うモデルがダウンロード済みであること(なければ案内が出る)
  await expect(page.getByRole("button", { name: "録音開始" })).toBeEnabled()
  await expect(page.getByRole("region", { name: "モデルのダウンロード" }), "モデルを先にダウンロードしてください").toHaveCount(0)

  const fakeBefore = (await (await fetch(`${FAKE_URL}/__calls`)).json()).length
  const started = Date.now()
  await page.getByRole("button", { name: "音声ファイルを取り込む" }).click()
  // 短い音声だと一瞬で終わるので、画面の「取り込み中」は待たず、Go の状態で終わりを待つ
  const finished = () =>
    page.evaluate(async () => {
      const s = await (window as any).go.main.App.GetStatus()
      return s.state === "idle" && (s.segments ?? []).length > 0
    })
  await expect.poll(finished, { timeout: 30 * 60_000, intervals: [500] }).toBe(true)
  await expect(page.getByText("停止中")).toBeVisible()
  console.log(`取り込みから話者分離まで ${((Date.now() - started) / 1000).toFixed(1)} 秒`)

  const transcript = page.getByRole("region", { name: "文字起こし" })
  console.log(`--- 画面の文字起こし ---\n${await transcript.innerText()}`)
  await expect(transcript.getByRole("button", { name: "再実行" })).toHaveCount(0) // 失敗した区間がない

  const status = await page.evaluate(() => (window as any).go.main.App.GetStatus())
  const segments: { status: string; text: string; utterances?: { speaker: number }[] }[] = status.segments ?? []
  expect(segments.length, "区間が 1 つもできていない").toBeGreaterThan(0)
  expect(segments.filter((s) => s.status !== "done"), "終わっていない区間がある").toEqual([])
  const texts = segments.map((s) => s.text.trim()).filter(Boolean)
  expect(texts.length, "文字起こしが空のまま").toBeGreaterThan(0)
  // 偽サーバー(同時に起動している)には送っていない
  const fake = await (await fetch(`${FAKE_URL}/__calls`)).json()
  expect(fake.length, "偽サーバーに送っている").toBe(fakeBefore)
  // 話者を分けて、文字のある区間にはすべて話者が付いている
  expect(status.speakers, "話者を分けていない").toBeGreaterThan(0)
  expect(segments.filter((s) => s.text.trim() && !s.utterances?.length), "話者のない区間がある").toEqual([])

  const md = readFileSync(status.file, "utf8")
  console.log(`--- 保存された Markdown ---\n${md}`)
  expect(md).toMatch(/^\*\*\[\d\d:\d\d:\d\d\] 話者\d+:\*\* /m)
  const body = texts.join("\n")
  for (const word of expected) expect(body, `「${word}」が文字起こしにない`).toContain(word)
})
