import { render, screen, waitFor, within } from "@testing-library/react"
import { ToastRegion } from "@ui-sdk/react/toast"
import userEvent from "@testing-library/user-event"
import { expect, test, vi } from "vitest"
import type { main } from "../../wailsjs/go/models"
import type { ModelStatus } from "../hooks/useModels"
import { app, defaultModels, defaultSettings, runtime } from "../test/wails"
import { SettingsDialog } from "./SettingsDialog"

function setup(
  patch: Partial<typeof defaultSettings> = {},
  { locked = false, models = defaultModels as ModelStatus[] } = {}
) {
  const onOpenChange = vi.fn()
  const onSettingsChange = vi.fn()
  const actions = { download: vi.fn(), cancel: vi.fn(), remove: vi.fn() }
  const settings = { ...defaultSettings, ...patch } as unknown as main.SettingsView
  render(
    <>
      <SettingsDialog
        open
        onOpenChange={onOpenChange}
        settings={settings}
        onSettingsChange={onSettingsChange}
        locked={locked}
        models={models}
        {...actions}
      />
      <ToastRegion />
    </>
  )
  return { onOpenChange, onSettingsChange, actions, user: userEvent.setup() }
}

function withModel(id: string, patch: Partial<ModelStatus>) {
  return defaultModels.map((m) => (m.id === id ? { ...m, ...patch } : m)) as ModelStatus[]
}

test("保存すると変更した値を UpdateSettings に渡して閉じる", async () => {
  const { onOpenChange, onSettingsChange, user } = setup()
  expect(await screen.findByRole("dialog", { name: "設定" })).toBeTruthy()

  await user.click(screen.getByRole("radio", { name: /Cohere Transcribe 2 nano/ }))
  await user.click(screen.getByRole("radio", { name: /Streaming Sortformer/ }))
  await user.click(screen.getAllByRole("button", { name: "増やす" })[0])
  await user.click(screen.getByRole("button", { name: "保存" }))

  await waitFor(() => expect(app.UpdateSettings).toHaveBeenCalledTimes(1))
  expect(app.UpdateSettings).toHaveBeenCalledWith({
    model: "cohere-transcribe-2.0-nano-q8",
    diarize: true,
    diarizer: "sortformer-4spk-v2.1-q8",
    language: "ja",
    deviceId: "",
    saveDir: "/tmp/LiveTranscribe",
    minSeconds: 9,
    maxSeconds: 25,
  })
  expect(onSettingsChange).toHaveBeenCalledWith(expect.objectContaining({ model: "cohere-transcribe-2.0-nano-q8" }))
  expect(onOpenChange).toHaveBeenCalledWith(false)
})

test("話者分離をオフにすると、そのモデルは選べなくなり、オフのまま保存する", async () => {
  const { user } = setup()
  await screen.findByRole("dialog", { name: "設定" })
  await user.click(screen.getByRole("switch", { name: "話者を分ける" }))
  expect((screen.getByRole("radio", { name: /Nemotron/ }) as HTMLInputElement).disabled).toBe(true)
  expect((screen.getByRole("radio", { name: /Cohere Transcribe 2 nano/ }) as HTMLInputElement).disabled).toBe(false)
  await user.click(screen.getByRole("button", { name: "保存" }))
  await waitFor(() =>
    expect(app.UpdateSettings).toHaveBeenCalledWith(
      expect.objectContaining({ diarize: false, diarizer: "nemotron-3-diarization-q8" })
    )
  )
})

test("キャンセルでは保存しない", async () => {
  const { onOpenChange, user } = setup()
  await user.click(await screen.findByRole("radio", { name: /Cohere Transcribe 2 nano/ }))
  await user.click(screen.getByRole("button", { name: "キャンセル" }))
  expect(onOpenChange).toHaveBeenCalledWith(false)
  expect(app.UpdateSettings).not.toHaveBeenCalled()
})

test("モデルごとに大きさとライセンスを出し、サーバーの URL や API キーの欄はない", async () => {
  const { user } = setup()
  const dialog = await screen.findByRole("dialog", { name: "設定" })
  expect(within(dialog).getAllByRole("radio")).toHaveLength(4)
  expect(within(dialog).getByText(/2\.4 GB/)).toBeTruthy()
  expect(within(dialog).getByText(/528 MB/)).toBeTruthy()
  expect(within(dialog).queryByText(/サーバー/)).toBeNull()
  expect(within(dialog).queryByText(/API キー/)).toBeNull()
  // ライセンスはアプリの中ではなく、いつものブラウザで開く
  await user.click(within(dialog).getByRole("link", { name: "OpenMDW-1.1" }))
  expect(runtime.BrowserOpenURL).toHaveBeenCalledWith("https://example.com/nemotron-3-diarization-q8/license")
})

test("まだないモデルはダウンロード、途中まであるものは続きから", async () => {
  const models = withModel("cohere-transcribe-2.0-q8", { installed: false, done: 0 }).map((m) =>
    m.id === "cohere-transcribe-2.0-nano-q8" ? { ...m, installed: false, done: 100_000_000 } : m
  )
  const { actions, user } = setup({}, { models })
  await user.click(await screen.findByRole("button", { name: "Cohere Transcribe 2 をダウンロード" }))
  expect(actions.download).toHaveBeenCalledWith("cohere-transcribe-2.0-q8")
  expect(screen.getByRole("button", { name: "Cohere Transcribe 2 nano をダウンロード" }).textContent).toContain(
    "続きから"
  )
})

test("ダウンロード中は進み具合を出し、止めるボタンで止める", async () => {
  const models = withModel("sortformer-4spk-v2.1-q8", { installed: false, downloading: true, done: 69_655_168 })
  const { actions, user } = setup({}, { models })
  const bar = await screen.findByRole("progressbar", { name: "Streaming Sortformer v2.1 のダウンロード" })
  expect(bar.getAttribute("aria-valuenow")).toBe("50")
  expect(screen.getByText("70 MB / 139 MB")).toBeTruthy()
  await user.click(screen.getByRole("button", { name: "Streaming Sortformer v2.1 のダウンロードを止める" }))
  expect(actions.cancel).toHaveBeenCalledWith("sortformer-4spk-v2.1-q8")
})

test("ダウンロード済みのモデルは消せる", async () => {
  const { actions, user } = setup()
  await user.click(await screen.findByRole("button", { name: "Cohere Transcribe 2 nano を削除" }))
  expect(actions.remove).toHaveBeenCalledWith("cohere-transcribe-2.0-nano-q8")
})

test("録音中はモデルを消せず、その旨を出す。入力デバイスの一覧も読み込む", async () => {
  const { user } = setup({}, { locked: true })
  await waitFor(() => expect(app.ListDevices).toHaveBeenCalled())
  expect(screen.getByText("録音中の変更は、次の録音から反映されます。")).toBeTruthy()
  const remove = screen.getByRole("button", { name: "Cohere Transcribe 2 nano を削除" }) as HTMLButtonElement
  expect(remove.disabled || remove.getAttribute("aria-disabled") === "true").toBe(true)
  // 読み込んだデバイスが選択肢に出ている(言語の次の選択欄)
  const dialog = await screen.findByRole("dialog", { name: "設定" })
  const device = within(dialog).getAllByRole("combobox")[1]
  await user.click(device)
  expect(await screen.findByRole("option", { name: "BlackHole 2ch" })).toBeTruthy()
  expect(screen.getByRole("option", { name: /内蔵マイク/ })).toBeTruthy()
})

test("ダウンロードでエラーになったモデルは、その理由を出す", async () => {
  setup({}, { models: withModel("nemotron-3-diarization-q8", { installed: false, done: 0, error: "ハッシュが一致しません" }) })
  expect(await screen.findByText("ハッシュが一致しません")).toBeTruthy()
})

test("UpdateSettings が失敗したら閉じない", async () => {
  app.UpdateSettings.mockRejectedValue('モデル "x" は一覧にありません')
  const { onOpenChange, user } = setup()
  await user.click(await screen.findByRole("button", { name: "保存" }))
  expect(await screen.findByText("設定を保存できませんでした")).toBeTruthy()
  expect(screen.getByText('モデル "x" は一覧にありません')).toBeTruthy()
  expect(onOpenChange).not.toHaveBeenCalledWith(false)
})
