import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, test, vi } from "vitest"
import { useAudioPlayer } from "../hooks/useAudioPlayer"
import type { Segment } from "../hooks/useLive"
import { segment } from "../test/wails"
import { PlayerBar } from "./PlayerBar"
import { TranscriptView } from "./TranscriptView"

// jsdom の <audio> は再生できないので、再生・一時停止と位置だけを真似る
beforeEach(() => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(new Blob(["音声"]), { status: 200 }))
  )
  URL.createObjectURL = vi.fn(() => "blob:audio")
  URL.revokeObjectURL = vi.fn()
  Object.defineProperty(HTMLMediaElement.prototype, "duration", { configurable: true, get: () => 40 })
  let paused = true
  Object.defineProperty(HTMLMediaElement.prototype, "paused", { configurable: true, get: () => paused })
  HTMLMediaElement.prototype.play = vi.fn(function (this: HTMLMediaElement) {
    paused = false
    this.dispatchEvent(new Event("play"))
    return Promise.resolve()
  })
  HTMLMediaElement.prototype.pause = vi.fn(function (this: HTMLMediaElement) {
    paused = true
    this.dispatchEvent(new Event("pause"))
  })
})
afterEach(() => vi.unstubAllGlobals())

const seg = (seq: number, patch: Record<string, unknown> = {}) => segment(seq, patch) as unknown as Segment

function Harness({ src }: { src: string }) {
  const p = useAudioPlayer(src)
  return (
    <>
      <TranscriptView
        segments={[seg(0, { start: 0, end: 10 }), seg(1, { start: 10, end: 20, text: "二つ目の区間" })]}
        recording={false}
        speaking={false}
        playback={p.ready ? { time: p.time, active: p.playing, seek: (t) => p.seek(t, true) } : undefined}
      />
      <PlayerBar player={p} />
    </>
  )
}

test("録音の音声を読み込んで、再生・一時停止と 5 秒の移動ができる", async () => {
  const user = userEvent.setup()
  render(<Harness src="/recording-audio?rec=1" />)
  const play = await screen.findByRole("button", { name: "再生" })
  await waitFor(() => expect(play.hasAttribute("disabled") || play.getAttribute("aria-disabled") === "true").toBe(false))
  expect(fetch).toHaveBeenCalledWith("/recording-audio?rec=1", expect.anything())
  const audio = document.querySelector("audio")!
  expect(audio.getAttribute("src")).toBe("blob:audio")

  await user.click(play)
  expect(HTMLMediaElement.prototype.play).toHaveBeenCalled()
  await user.click(await screen.findByRole("button", { name: "一時停止" }))
  expect(HTMLMediaElement.prototype.pause).toHaveBeenCalled()

  await user.click(screen.getByRole("button", { name: "5 秒進む" }))
  expect(audio.currentTime).toBe(5)
  await user.click(screen.getByRole("button", { name: "5 秒戻る" }))
  expect(audio.currentTime).toBe(0)
})

test("区間の時刻や本文を押すと、そこから再生する", async () => {
  const user = userEvent.setup()
  render(<Harness src="/recording-audio?rec=1" />)
  const at = await screen.findAllByRole("button", { name: /から再生$/ })
  await user.click(at[1])
  const audio = document.querySelector("audio")!
  expect(audio.currentTime).toBe(10)
  expect(HTMLMediaElement.prototype.play).toHaveBeenCalled()

  await user.click(screen.getByText("発話 0"))
  expect(audio.currentTime).toBe(0)
})

test("音声を読めなければ、再生できないことを出す", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response("", { status: 404 })))
  render(<Harness src="/recording-audio?rec=2" />)
  expect(await screen.findByText("再生できません")).toBeTruthy()
  expect(screen.queryAllByRole("button", { name: /から再生$/ })).toHaveLength(0)
})
