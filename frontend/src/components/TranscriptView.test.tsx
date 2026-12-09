import { render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, test, vi } from "vitest"
import type { Segment } from "../hooks/useLive"
import { app, segment } from "../test/wails"
import { TranscriptView } from "./TranscriptView"

const seg = (seq: number, patch: Record<string, unknown> = {}) => segment(seq, patch) as unknown as Segment

test("確定・処理中・失敗の区間をそれぞれの形で並べる", () => {
  render(
    <TranscriptView
      recording
      speaking={false}
      segments={[
        seg(0),
        seg(1, { status: "pending", text: "", attempts: 2 }),
        seg(2, { status: "failed", error: "文字起こしサーバーのエラー (500): model is loading" }),
        seg(3, { text: "   " }), // 空の確定区間は出さない
      ]}
    />
  )
  const region = screen.getByRole("region", { name: "文字起こし" })
  const items = within(region).getAllByRole("listitem")
  // 3 区間 + 「待機中」の行
  expect(items).toHaveLength(4)
  expect(items[0].textContent).toContain("10:00:00")
  expect(items[0].textContent).toContain("発話 0")
  expect(within(items[1]).getByLabelText("文字起こし中").textContent).toContain("再試行中(2 回目)")
  expect(items[2].textContent).toContain("文字起こしサーバーのエラー (500): model is loading")
  expect(items[3].textContent).toContain("待機中")
  expect(screen.queryByText("発話 3")).toBeNull()
})

test("失敗した区間の再送ボタンはその seq で Retry を呼ぶ", async () => {
  render(<TranscriptView recording={false} speaking={false} segments={[seg(0), seg(7, { status: "failed", error: "x" })]} />)
  const buttons = screen.getAllByRole("button", { name: "再実行" })
  expect(buttons).toHaveLength(1)
  await userEvent.click(buttons[0])
  expect(app.Retry).toHaveBeenCalledWith(7)
})

test("区間がないときは案内を出し、録音中は聞き取り中を示す", () => {
  const { rerender } = render(<TranscriptView recording={false} speaking={false} segments={[]} />)
  expect(screen.getByText(/会議名を入れて「録音開始」を押すか/)).toBeTruthy()
  expect(screen.queryByText("待機中")).toBeNull()

  rerender(<TranscriptView recording speaking segments={[]} />)
  expect(screen.getByText(/話し始めると/)).toBeTruthy()
  expect(screen.getByText("聞き取り中…")).toBeTruthy()
})

test("話者が分かっている区間は、発言ごとに話者を付けて並べる", () => {
  render(
    <TranscriptView
      recording={false}
      speaking={false}
      segments={[
        seg(0, {
          text: "おはようございます。よろしくお願いします。",
          utterances: [
            { speaker: 1, start: 0, end: 4, text: "おはようございます。" },
            { speaker: 2, start: 4, end: 9, text: "よろしくお願いします。" },
          ],
        }),
      ]}
    />
  )
  const region = screen.getByRole("region", { name: "文字起こし" })
  expect(within(region).getByText("話者1").parentElement?.textContent).toBe("話者1おはようございます。")
  expect(within(region).getByText("話者2").parentElement?.textContent).toBe("話者2よろしくお願いします。")
})

// 長い文字起こしで端へ飛ぶボタン。押すとその端へスクロールする(見せる・隠すは CSS と UI SDK の data 属性で決まる)
test("一番上へ・一番下へのボタンで端までスクロールする", async () => {
  const user = userEvent.setup()
  render(<TranscriptView segments={[seg(0), seg(1)]} recording={false} speaking={false} />)
  const region = screen.getByRole("region", { name: "文字起こし" })
  const scrollTo = vi.fn()
  region.scrollTo = scrollTo as typeof region.scrollTo
  await user.click(screen.getByRole("button", { name: "一番上へ" }))
  expect(scrollTo).toHaveBeenLastCalledWith(expect.objectContaining({ top: 0 }))
  expect(screen.getByRole("button", { name: "一番下へ", hidden: true })).toBeTruthy()
})

test("終わった区間の文と時刻を直して保存する", async () => {
  const user = userEvent.setup()
  const onEdit = vi.fn(async () => {})
  render(<TranscriptView segments={[seg(0), seg(1)]} recording={false} speaking={false} onEdit={onEdit} />)
  await user.click(screen.getAllByRole("button", { name: /の区間を編集$/ })[1])
  const text = screen.getByRole("textbox", { name: "文" })
  await user.clear(text)
  await user.type(text, "直した文")
  const start = screen.getByRole("textbox", { name: "開始" })
  await user.clear(start)
  await user.type(start, "0:11.5")
  await user.click(screen.getByRole("button", { name: "保存" }))
  expect(onEdit).toHaveBeenCalledWith(1, { start: 11.5, end: 20, text: "直した文", utterances: [] })
  expect(screen.queryByRole("textbox", { name: "文" })).toBeNull()
})

test("話者を分けた区間は、発言ごとに話者と時刻を直せる", async () => {
  const user = userEvent.setup()
  const onEdit = vi.fn(async () => {})
  render(
    <TranscriptView
      segments={[
        seg(0, {
          text: "おはようございます。よろしくお願いします。",
          utterances: [
            { speaker: 1, start: 0, end: 4, text: "おはようございます。" },
            { speaker: 2, start: 4, end: 9, text: "よろしくお願いします。" },
          ],
        }),
      ]}
      recording={false}
      speaking={false}
      onEdit={onEdit}
    />
  )
  await user.click(screen.getByRole("button", { name: /の区間を編集$/ }))
  await user.click(screen.getByRole("combobox", { name: "2 件目の話者" }))
  await user.click(await screen.findByRole("option", { name: "話者3" }))
  const end = screen.getByRole("textbox", { name: "2 件目の終了" })
  await user.clear(end)
  await user.type(end, "9.8")
  await user.click(screen.getByRole("button", { name: "保存" }))
  expect(onEdit).toHaveBeenCalledWith(0, {
    start: 0,
    end: 9.8,
    text: "",
    utterances: [
      { speaker: 1, start: 0, end: 4, text: "おはようございます。" },
      { speaker: 3, start: 4, end: 9.8, text: "よろしくお願いします。" },
    ],
  })
})

test("時刻がおかしければ保存せず、理由を出す。esc でやめられる", async () => {
  const user = userEvent.setup()
  const onEdit = vi.fn(async () => {})
  render(<TranscriptView segments={[seg(0)]} recording={false} speaking={false} onEdit={onEdit} />)
  await user.click(screen.getByRole("button", { name: /の区間を編集$/ }))
  const end = screen.getByRole("textbox", { name: "終了" })
  await user.clear(end)
  await user.type(end, "0:00.0")
  await user.click(screen.getByRole("button", { name: "保存" }))
  expect(screen.getByRole("alert").textContent).toContain("終了は開始より後")
  await user.clear(end)
  await user.type(end, "あ")
  await user.click(screen.getByRole("button", { name: "保存" }))
  expect(screen.getByRole("alert").textContent).toContain("1:02.5")
  expect(onEdit).not.toHaveBeenCalled()
  await user.keyboard("{Escape}")
  expect(screen.queryByRole("textbox", { name: "文" })).toBeNull()
})

test("保存に失敗したら、編集欄を残して理由を出す", async () => {
  const user = userEvent.setup()
  const onEdit = vi.fn(async () => {
    throw new Error("録音・文字起こし・話者分離の途中は直せません")
  })
  render(<TranscriptView segments={[seg(0)]} recording={false} speaking={false} onEdit={onEdit} />)
  await user.click(screen.getByRole("button", { name: /の区間を編集$/ }))
  await user.click(screen.getByRole("button", { name: "保存" }))
  expect((await screen.findByRole("alert")).textContent).toContain("途中は直せません")
  expect(screen.getByRole("textbox", { name: "文" })).toBeTruthy()
})

test("直せないとき(録音中など)は編集ボタンを出さない", () => {
  render(<TranscriptView segments={[seg(0)]} recording={true} speaking={false} />)
  expect(screen.queryByRole("button", { name: /の区間を編集$/ })).toBeNull()
})
