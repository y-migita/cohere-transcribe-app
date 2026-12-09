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
