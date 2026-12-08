import { render, screen, waitFor, within } from "@testing-library/react"
import { ToastRegion } from "@ui-sdk/react/toast"
import userEvent from "@testing-library/user-event"
import { expect, test, vi } from "vitest"
import type { main } from "../../wailsjs/go/models"
import { app, defaultSettings } from "../test/wails"
import { MODELS } from "../lib/constants"
import { SettingsDialog } from "./SettingsDialog"

function setup(patch: Partial<typeof defaultSettings> = {}, locked = false) {
  const onOpenChange = vi.fn()
  const onSettingsChange = vi.fn()
  const settings = { ...defaultSettings, ...patch } as unknown as main.SettingsView
  render(
    <>
      <SettingsDialog
        open
        onOpenChange={onOpenChange}
        settings={settings}
        onSettingsChange={onSettingsChange}
        locked={locked}
      />
      <ToastRegion />
    </>
  )
  return { onOpenChange, onSettingsChange, user: userEvent.setup() }
}

test("保存すると変更した値を UpdateSettings に渡して閉じる", async () => {
  const { onOpenChange, onSettingsChange, user } = setup()
  expect(await screen.findByRole("dialog", { name: "設定" })).toBeTruthy()

  const url = screen.getByPlaceholderText("http://127.0.0.1:8000")
  await user.clear(url)
  await user.type(url, "http://127.0.0.1:9000")
  await user.click(screen.getAllByRole("button", { name: "増やす" })[0])
  await user.click(screen.getByRole("button", { name: "保存" }))

  await waitFor(() => expect(app.UpdateSettings).toHaveBeenCalledTimes(1))
  expect(app.UpdateSettings).toHaveBeenCalledWith({
    serverUrl: "http://127.0.0.1:9000",
    model: "CohereLabs/cohere-transcribe-2.0",
    language: "ja",
    deviceId: "",
    saveDir: "/tmp/LiveTranscribe",
    minSeconds: 9,
    maxSeconds: 25,
  })
  expect(onSettingsChange).toHaveBeenCalledWith(expect.objectContaining({ serverUrl: "http://127.0.0.1:9000" }))
  expect(onOpenChange).toHaveBeenCalledWith(false)
})

test("キャンセルでは保存しない", async () => {
  const { onOpenChange, user } = setup()
  await user.type(await screen.findByPlaceholderText("http://127.0.0.1:8000"), "0")
  await user.click(screen.getByRole("button", { name: "キャンセル" }))
  expect(onOpenChange).toHaveBeenCalledWith(false)
  expect(app.UpdateSettings).not.toHaveBeenCalled()
})

test("サーバーの起動コマンドを出し、API キーや送り先の切り替えは出さない", async () => {
  setup()
  const dialog = await screen.findByRole("dialog", { name: "設定" })
  expect(within(dialog).getByText(/mlx-audio\[server\].*mlx_audio\.server --host 127\.0\.0\.1 --port 8000/)).toBeTruthy()
  expect(within(dialog).queryByText(/API キー/)).toBeNull()
  expect(within(dialog).queryByText(/Cohere API/)).toBeNull()
  expect(within(dialog).queryAllByRole("radio")).toHaveLength(0)
})

test("入力デバイスの一覧を読み込み、録音中はその旨を出す", async () => {
  const { user } = setup({}, true)
  await waitFor(() => expect(app.ListDevices).toHaveBeenCalled())
  expect(screen.getByText("録音中の変更は、次の録音から反映されます。")).toBeTruthy()
  // 読み込んだデバイスが選択肢に出ている
  const dialog = await screen.findByRole("dialog", { name: "設定" })
  const device = within(dialog).getAllByRole("combobox")[2]
  await user.click(device)
  expect(await screen.findByRole("option", { name: "BlackHole 2ch" })).toBeTruthy()
  expect(screen.getByRole("option", { name: /内蔵マイク/ })).toBeTruthy()
})

test("UpdateSettings が失敗したら閉じない", async () => {
  app.UpdateSettings.mockRejectedValue("文字起こしサーバーの URL は http://127.0.0.1:8000 のように書いてください")
  const { onOpenChange, user } = setup()
  await user.click(await screen.findByRole("button", { name: "保存" }))
  expect(await screen.findByText("設定を保存できませんでした")).toBeTruthy()
  expect(screen.getByText("文字起こしサーバーの URL は http://127.0.0.1:8000 のように書いてください")).toBeTruthy()
  expect(onOpenChange).not.toHaveBeenCalledWith(false)
})

test("一覧にないモデル(変換したフォルダのパスなど)も選択肢に残し、そのまま保存する", async () => {
  const { user } = setup({ model: "./nano-4bit" })
  const dialog = await screen.findByRole("dialog", { name: "設定" })
  expect(within(dialog).getAllByText("./nano-4bit").length).toBeGreaterThan(0)
  // 開いたときの選択肢にも入っている(欄に出ている今の値だけでなく)
  await user.click(within(dialog).getAllByRole("combobox")[0])
  expect(await screen.findByRole("option", { name: "./nano-4bit" })).toBeTruthy()
  await user.keyboard("{Escape}")
  await user.click(screen.getByRole("button", { name: "保存" }))
  await waitFor(() => expect(app.UpdateSettings).toHaveBeenCalledWith(expect.objectContaining({ model: "./nano-4bit" })))
})

test("一覧のモデルを選んだあとでも、保存前なら自前のモデルを選び直せる", async () => {
  const { user } = setup({ model: "./nano-4bit" })
  const dialog = await screen.findByRole("dialog", { name: "設定" })
  const trigger = within(dialog).getAllByRole("combobox")[0]
  await user.click(trigger)
  await user.click(await screen.findByRole("option", { name: MODELS[0].label }))
  await waitFor(() => expect(trigger.textContent).toContain(MODELS[0].label))
  await user.click(trigger)
  await user.click(await screen.findByRole("option", { name: "./nano-4bit" }))
  await waitFor(() => expect(trigger.textContent).toContain("./nano-4bit"))
  await user.click(screen.getByRole("button", { name: "保存" }))
  await waitFor(() => expect(app.UpdateSettings).toHaveBeenCalledWith(expect.objectContaining({ model: "./nano-4bit" })))
})
