import { cleanup, render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, test } from "vitest"
import { App } from "./App"
import { app, defaultSettings, emit, emitMany, idleStatus, segment } from "./test/wails"

async function renderApp() {
  const user = userEvent.setup()
  render(<App />)
  await waitFor(() => expect(app.GetSettings).toHaveBeenCalled())
  return user
}

test("会議名を付けて録音を始め、停止までの表示が切り替わる", async () => {
  const user = await renderApp()
  expect(screen.queryByRole("dialog")).toBeNull()
  expect(screen.getByText("停止中")).toBeTruthy()

  await user.type(screen.getByRole("textbox", { name: "会議名" }), "週次定例")
  await user.click(screen.getByRole("button", { name: "録音開始" }))
  expect(app.Start).toHaveBeenCalledWith("週次定例", 0)

  expect(await screen.findByRole("button", { name: "停止" })).toBeTruthy()
  expect(screen.getByText("録音中")).toBeTruthy()
  expect(screen.getByRole("textbox", { name: "会議名" })).toHaveProperty("disabled", true)
  expect(screen.getByText("自動保存: 2026-12-08_1000_週次定例.md")).toBeTruthy()

  emit("live:segment", segment(0))
  expect(within(screen.getByRole("region", { name: "文字起こし" })).getByText("発話 0")).toBeTruthy()

  await user.click(screen.getByRole("button", { name: "停止" }))
  expect(app.Stop).toHaveBeenCalled()
  emit("live:state", { ...idleStatus, state: "finishing", backlog: 1, file: "/tmp/a.md" })
  expect(screen.getByText("仕上げ中…(残り 1)")).toBeTruthy()
  expect(screen.getByRole("button", { name: "録音開始" })).toHaveProperty("disabled", true)
  emit("live:state", { ...idleStatus, file: "/tmp/a.md" })
  expect(screen.getByRole("button", { name: "録音開始" })).toHaveProperty("disabled", false)
})

test("Start が失敗したらエラーをトーストで出す", async () => {
  app.Start.mockRejectedValue("マイクを開けませんでした: permission denied")
  const user = await renderApp()
  await user.click(screen.getByRole("button", { name: "録音開始" }))
  expect(await screen.findByText("録音を開始できませんでした")).toBeTruthy()
  expect(screen.getByText("マイクを開けませんでした: permission denied")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "停止" })).toBeNull()
})

test("コピーと書き出しは区間があるときだけ押せて、Go のメソッドを呼ぶ", async () => {
  const user = await renderApp()
  for (const name of ["コピー", "Markdown", "テキスト", "字幕(SRT)"]) {
    expect(screen.getByRole("button", { name })).toHaveProperty("disabled", true)
  }
  emit("live:segment", segment(0))

  await user.click(screen.getByRole("button", { name: "コピー" }))
  expect(app.CopyTranscript).toHaveBeenCalled()
  expect(await screen.findByText("全文をコピーしました")).toBeTruthy()

  app.Export.mockResolvedValueOnce("/Users/me/定例.srt")
  await user.click(screen.getByRole("button", { name: "字幕(SRT)" }))
  expect(app.Export).toHaveBeenCalledWith("srt")
  expect(await screen.findByText("/Users/me/定例.srt")).toBeTruthy()

  // ダイアログでキャンセルされた(空文字)ときは何も出さない
  await user.click(screen.getByRole("button", { name: "テキスト" }))
  expect(app.Export).toHaveBeenLastCalledWith("txt")
  await user.click(screen.getByRole("button", { name: "Markdown" }))
  expect(app.Export).toHaveBeenLastCalledWith("md")
  expect(screen.queryAllByText("書き出しました")).toHaveLength(1)
})

test("フッターに今のモデルと言語を出す(一覧にないモデルはそのまま)", async () => {
  app.GetSettings.mockResolvedValue({ ...defaultSettings, model: "mlx-community/cohere-transcribe-2.0-nano-8bit", language: "en" })
  await renderApp()
  expect(await screen.findByText("Transcribe 2 Nano 8bit ・ 英語")).toBeTruthy()
  cleanup()

  app.GetSettings.mockResolvedValue({ ...defaultSettings, model: "/Users/me/models/nano-4bit" })
  await renderApp()
  expect(await screen.findByText("/Users/me/models/nano-4bit ・ 日本語")).toBeTruthy()
})

test("Go 側のエラーはトーストで知らせる", async () => {
  await renderApp()
  emit("live:state", { ...idleStatus, rev: 1, error: "入力デバイスが外れました", errorId: 1 })
  expect(await screen.findByText("録音でエラーが起きました")).toBeTruthy()
  // 同じ文言でも、新しく起きたエラーならもう一度知らせる
  emit("live:state", { ...idleStatus, rev: 2, error: "入力デバイスが外れました", errorId: 2 })
  await waitFor(() => expect(screen.getAllByText("録音でエラーが起きました")).toHaveLength(2))
  // 状態が変わっただけ(同じエラー)なら出さない
  emit("live:state", { ...idleStatus, rev: 3, state: "idle", error: "入力デバイスが外れました", errorId: 2 })
  await new Promise((r) => setTimeout(r, 50))
  expect(screen.getAllByText("録音でエラーが起きました")).toHaveLength(2)
})

test("マイクの準備中は録音開始を押せず、準備中と表示する", async () => {
  await renderApp()
  emit("live:state", { ...idleStatus, state: "starting" })
  expect(await screen.findByText("マイクを準備中…")).toBeTruthy()
  expect(screen.getByRole("button", { name: "録音開始" })).toHaveProperty("disabled", true)
  expect(screen.getByRole("textbox", { name: "会議名" })).toHaveProperty("disabled", true)
})

test("起動しても設定は開かず、そのまま録音を始められる(API キーなどは要らない)", async () => {
  const user = await renderApp()
  expect(await screen.findByText("Transcribe 2 ・ 日本語")).toBeTruthy()
  expect(screen.queryByRole("dialog")).toBeNull()
  await user.click(screen.getByRole("button", { name: "録音開始" }))
  expect(app.Start).toHaveBeenCalled()
})

test("失敗した区間が残っているときは、録音開始の前に確かめる", async () => {
  const user = await renderApp()
  emit("live:segment", segment(0, { status: "failed", text: "", error: "サーバーに接続できません" }))
  await user.click(screen.getByRole("button", { name: "録音開始" }))
  const dialog = await screen.findByRole("dialog")
  expect(within(dialog).getByText(/失敗した区間が 1 件/)).toBeTruthy()
  expect(app.Start).not.toHaveBeenCalled()

  await user.click(within(dialog).getByRole("button", { name: "再送に戻る" }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(app.Start).not.toHaveBeenCalled()

  await user.click(screen.getByRole("button", { name: "録音開始" }))
  await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "破棄して開始" }))
  expect(app.Start).toHaveBeenCalledTimes(1)
  expect(app.Start).toHaveBeenCalledWith("", 1)
})

test("録音の状態を読めなかったときも知らせる", async () => {
  app.GetStatus.mockRejectedValueOnce(new Error("bridge down"))
  await renderApp()
  expect(await screen.findByText("録音の状態を読めませんでした")).toBeTruthy()
})

test("確認ダイアログを開いたあとに失敗が増えたら、増えた件数で確かめ直す", async () => {
  const user = await renderApp()
  emit("live:segment", segment(0, { status: "failed", text: "", error: "400" }))
  await user.click(screen.getByRole("button", { name: "録音開始" }))
  const dialog = await screen.findByRole("dialog")
  emit("live:segment", segment(1, { status: "failed", text: "", error: "400" }))
  expect(within(dialog).getByText(/失敗した区間が 1 件/)).toBeTruthy()
  await user.click(within(dialog).getByRole("button", { name: "破棄して開始" }))
  // 見せていない 2 件目は破棄に含めない。2 件で確かめ直す
  expect(app.Start).not.toHaveBeenCalled()
  expect(within(await screen.findByRole("dialog")).getByText(/失敗した区間が 2 件/)).toBeTruthy()
  await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "破棄して開始" }))
  expect(app.Start).toHaveBeenCalledWith("", 2)
})

test("続けて届いた別々のエラーは、両方とも知らせる", async () => {
  await renderApp()
  emitMany("live:state", [
    { ...idleStatus, rev: 1, error: "自動保存に失敗しました", errorId: 1 },
    { ...idleStatus, rev: 2, error: "まだ再送できます", errorId: 2 },
  ])
  // 見出しは前のテストの知らせと同じなので、本文をそれぞれ確かめる
  expect(await screen.findByText("自動保存に失敗しました")).toBeTruthy()
  expect(await screen.findByText("まだ再送できます")).toBeTruthy()
})

test("録音中に送信待ちがたまったら、件数を出す", async () => {
  await renderApp()
  emit("live:state", { ...idleStatus, rec: 1, rev: 1, state: "recording" })
  emit("live:segment", segment(0, { rec: 1, rev: 1, status: "pending", text: "" }))
  emit("live:segment", segment(1, { rec: 1, rev: 1, status: "pending", text: "" }))
  expect(await screen.findByText("(送信待ち 2)")).toBeTruthy()
})

test("起動時に設定を読めなかったときも、設定ボタンで読み直して開ける", async () => {
  app.GetSettings.mockRejectedValueOnce(new Error("bridge down"))
  const user = await renderApp()
  await user.click(screen.getByRole("button", { name: "設定" }))
  expect(await screen.findByRole("dialog", { name: "設定" })).toBeTruthy()
  expect(app.GetSettings).toHaveBeenCalledTimes(2)
})
