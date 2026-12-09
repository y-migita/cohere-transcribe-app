import { cleanup, render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, test } from "vitest"
import { App } from "./App"
import { app, defaultModels, defaultSettings, emit, emitMany, idleStatus, segment } from "./test/wails"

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
  expect(screen.getByRole("button", { name: "コピー" })).toHaveProperty("disabled", true)
  // 書き出しはツールバーの中なので、矢印キーで回れるよう disabled ではなく aria-disabled で止める
  const exportBar = screen.getByRole("toolbar", { name: "書き出し" })
  for (const name of ["Markdown", "テキスト", "字幕(SRT)"]) {
    const button = within(exportBar).getByRole("button", { name })
    expect(button.getAttribute("aria-disabled")).toBe("true")
    await user.click(button)
  }
  expect(app.Export).not.toHaveBeenCalled()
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
  app.GetSettings.mockResolvedValue({ ...defaultSettings, model: "cohere-transcribe-2.0-nano-q8", language: "en" })
  await renderApp()
  expect(await screen.findByText("Cohere Transcribe 2 nano ・ 英語")).toBeTruthy()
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
  expect(await screen.findByText("Cohere Transcribe 2 ・ 日本語")).toBeTruthy()
  expect(screen.queryByRole("dialog")).toBeNull()
  await user.click(screen.getByRole("button", { name: "録音開始" }))
  expect(app.Start).toHaveBeenCalled()
})

test("失敗した区間が残っているときは、録音開始の前に確かめる", async () => {
  const user = await renderApp()
  emit("live:segment", segment(0, { status: "failed", text: "", error: "サーバーに接続できません" }))
  await user.click(screen.getByRole("button", { name: "録音開始" }))
  const dialog = await screen.findByRole("dialog")
  expect(within(dialog).getByText("失敗した音声を破棄して録音しますか?")).toBeTruthy()
  expect(within(dialog).getByText(/失敗した音声が 1 件残っています。新しい録音を始めると/)).toBeTruthy()
  expect(app.Start).not.toHaveBeenCalled()

  await user.click(within(dialog).getByRole("button", { name: "戻る" }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(app.Start).not.toHaveBeenCalled()

  await user.click(screen.getByRole("button", { name: "録音開始" }))
  await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "破棄して録音" }))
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
  expect(within(dialog).getByText(/失敗した音声が 1 件残っています。新しい録音を始めると/)).toBeTruthy()
  await user.click(within(dialog).getByRole("button", { name: "破棄して録音" }))
  // 見せていない 2 件目は破棄に含めない。2 件で確かめ直す
  expect(app.Start).not.toHaveBeenCalled()
  expect(within(await screen.findByRole("dialog")).getByText(/失敗した音声が 2 件残っています。新しい録音を始めると/)).toBeTruthy()
  await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "破棄して録音" }))
  expect(app.Start).toHaveBeenCalledWith("", 2)
})

test("続けて届いた別々のエラーは、両方とも知らせる", async () => {
  await renderApp()
  emitMany("live:state", [
    { ...idleStatus, rev: 1, error: "自動保存に失敗しました", errorId: 1 },
    { ...idleStatus, rev: 2, error: "まだ再実行できます", errorId: 2 },
  ])
  // 見出しは前のテストの知らせと同じなので、本文をそれぞれ確かめる
  expect(await screen.findByText("自動保存に失敗しました")).toBeTruthy()
  expect(await screen.findByText("まだ再実行できます")).toBeTruthy()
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

test("文字起こしのモデルがまだなければ案内を出し、ダウンロードが終わるまで録音できない", async () => {
  const missing = { ...defaultModels[0], installed: false, done: 0 }
  app.ListModels.mockResolvedValue([missing, ...defaultModels.slice(1)])
  const user = await renderApp()
  const banner = await screen.findByRole("region", { name: "モデルのダウンロード" })
  expect(within(banner).getByText(/最初に文字起こしのモデルをダウンロード/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "録音開始" })).toHaveProperty("disabled", true)
  expect(screen.getByRole("button", { name: "音声ファイルを取り込む" })).toHaveProperty("disabled", true)

  await user.click(within(banner).getByRole("button", { name: "Cohere Transcribe 2 をダウンロード" }))
  expect(app.DownloadModel).toHaveBeenCalledWith("cohere-transcribe-2.0-q8")

  emit("models:progress", { ...missing, downloading: true, done: 1_176_180_928 })
  expect(within(banner).getByRole("progressbar").getAttribute("aria-valuenow")).toBe("50")
  expect(within(banner).getByText("1.2 GB / 2.4 GB")).toBeTruthy()

  emit("models:progress", { ...missing, installed: true, done: missing.size })
  expect(await screen.findByText("Cohere Transcribe 2 をダウンロードしました")).toBeTruthy()
  expect(screen.queryByRole("region", { name: "モデルのダウンロード" })).toBeNull()
  expect(screen.getByRole("button", { name: "録音開始" })).toHaveProperty("disabled", false)
})

test("ダウンロードに失敗したら知らせる", async () => {
  const missing = { ...defaultModels[0], installed: false, done: 0 }
  app.ListModels.mockResolvedValue([missing, ...defaultModels.slice(1)])
  await renderApp()
  await screen.findByRole("region", { name: "モデルのダウンロード" })
  emit("models:progress", { ...missing, done: 1000, error: "ハッシュが一致しません" })
  expect(await screen.findByText("Cohere Transcribe 2 をダウンロードできませんでした")).toBeTruthy()
})

test("話者分離のモデルだけがないときは、録音はできて、案内だけを出す", async () => {
  app.ListModels.mockResolvedValue(
    defaultModels.map((m) => (m.id === "nemotron-3-diarization-q8" ? { ...m, installed: false, done: 0 } : m))
  )
  await renderApp()
  const banner = await screen.findByRole("region", { name: "モデルのダウンロード" })
  expect(within(banner).getByText(/話者分離のモデルがまだありません/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "録音開始" })).toHaveProperty("disabled", false)
})

test("話者分離をオフにしていれば、そのモデルがなくても案内は出さない", async () => {
  app.GetSettings.mockResolvedValue({ ...defaultSettings, diarize: false })
  app.ListModels.mockResolvedValue(
    defaultModels.map((m) => (m.id === "nemotron-3-diarization-q8" ? { ...m, installed: false, done: 0 } : m))
  )
  await renderApp()
  await waitFor(() => expect(app.ListModels).toHaveBeenCalled())
  await screen.findByText("Cohere Transcribe 2 ・ 日本語")
  expect(screen.queryByRole("region", { name: "モデルのダウンロード" })).toBeNull()
})

test("音声ファイルを取り込むと、どこまで進んだかを出す", async () => {
  const user = await renderApp()
  await user.click(screen.getByRole("button", { name: "音声ファイルを取り込む" }))
  expect(app.ImportAudio).toHaveBeenCalledWith(0)
  expect(await screen.findByText("取り込み中 0%")).toBeTruthy()
  // 取り込みのときは経過時間ではなく、進み具合を出す
  expect(screen.queryByText("00:00")).toBeNull()
  emit("live:segment", { ...segment(0, { start: 0, end: 50 }), rec: 1 })
  expect(await screen.findByText("取り込み中 50%")).toBeTruthy()
  expect(screen.getByRole("button", { name: "停止" })).toBeTruthy()
})

test("取り込みでも、失敗した区間が残っていれば先に確かめる", async () => {
  const user = await renderApp()
  emit("live:segment", segment(0, { status: "failed", text: "", error: "500" }))
  await user.click(screen.getByRole("button", { name: "音声ファイルを取り込む" }))
  const dialog = await screen.findByRole("dialog")
  // 取り込みのときは、取り込みの言葉で確かめる
  expect(within(dialog).getByText("失敗した音声を破棄して取り込みますか?")).toBeTruthy()
  expect(within(dialog).getByText(/1 件残っています。新しい音声ファイルを取り込むと、これらは復元・再実行できなくなります/)).toBeTruthy()
  await user.click(within(dialog).getByRole("button", { name: "破棄して取り込む" }))
  expect(app.ImportAudio).toHaveBeenCalledWith(1)
  expect(app.Start).not.toHaveBeenCalled()
})

test("取り込めなかったときは理由を知らせる。変換の間は読み込み中と出す", async () => {
  let reject: (e: unknown) => void = () => {}
  app.ImportAudio.mockReturnValue(new Promise((_, r) => (reject = r)))
  const user = await renderApp()
  await user.click(screen.getByRole("button", { name: "音声ファイルを取り込む" }))
  expect(await screen.findByText("音声ファイルを読み込み中…")).toBeTruthy()
  expect(screen.getByRole("button", { name: "録音開始" })).toHaveProperty("disabled", true)
  reject("会議.m4a に音声が入っていません")
  expect(await screen.findByText("音声ファイルを取り込めませんでした")).toBeTruthy()
  expect(screen.getByText("会議.m4a に音声が入っていません")).toBeTruthy()
  expect(screen.getByText("停止中")).toBeTruthy()
})

test("録音のあと話者を分けている間は、その旨を出す", async () => {
  await renderApp()
  emit("live:state", { ...idleStatus, rec: 1, rev: 5, state: "speakers" })
  expect(await screen.findByText("話者を分けています…")).toBeTruthy()
  expect(screen.getByRole("button", { name: "録音開始" })).toHaveProperty("disabled", true)
})
