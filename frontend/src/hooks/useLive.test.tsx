import { act, renderHook, waitFor } from "@testing-library/react"
import { expect, test, vi } from "vitest"
import { app, emit, idleStatus, listenerCount, segment } from "../test/wails"
import { useLive } from "./useLive"

test("起動時の状態を読み、区間イベントを seq 順に反映する", async () => {
  app.GetStatus.mockResolvedValue({
    ...idleStatus,
    state: "recording",
    backlog: 1,
    file: "/tmp/a.md",
    startedAt: new Date().toISOString(),
    segments: [segment(1)],
  })
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(result.current.state).toBe("recording"))
  expect(result.current.file).toBe("/tmp/a.md")
  expect(result.current.backlog).toBe(1)

  emit("live:segment", segment(3, { status: "pending", text: "" }))
  emit("live:segment", segment(0))
  expect(result.current.segments.map((s) => s.seq)).toEqual([0, 1, 3])

  // 同じ seq は上書き(pending → done)
  emit("live:segment", segment(3, { text: "確定" }))
  expect(result.current.segments).toHaveLength(3)
  expect(result.current.segments[2]).toMatchObject({ status: "done", text: "確定" })
})

test("状態イベントで録音中→停止中に変わり、レベルがリセットされる", async () => {
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(app.GetStatus).toHaveBeenCalled())
  emit("live:state", { ...idleStatus, state: "recording", startedAt: new Date().toISOString() })
  emit("live:level", { RMS: 3000, DBFS: -20, Speaking: true })
  expect(result.current.level.Speaking).toBe(true)

  emit("live:state", { ...idleStatus, state: "finishing", backlog: 2 })
  expect(result.current.state).toBe("finishing")
  expect(result.current.backlog).toBe(2)
  expect(result.current.level).toEqual({ RMS: 0, DBFS: -120, Speaking: false })

  emit("live:state", { ...idleStatus, error: "マイクが切断されました" })
  expect(result.current.state).toBe("idle")
  expect(result.current.lastError).toBe("マイクが切断されました")
  expect(result.current.elapsed).toBe(0)
})

test("start は Start を呼び、前の区間を消す", async () => {
  app.GetStatus.mockResolvedValue({ ...idleStatus, segments: [segment(0)] })
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(result.current.segments).toHaveLength(1))
  await act(() => result.current.start("定例"))
  expect(app.Start).toHaveBeenCalledWith("定例", 0)
  expect(result.current.segments).toHaveLength(0)
  expect(result.current.state).toBe("recording")
})

test("アンマウントでイベントの購読を外す", async () => {
  const { unmount } = renderHook(() => useLive())
  await waitFor(() => expect(listenerCount("live:segment")).toBe(1))
  unmount()
  expect(listenerCount("live:segment")).toBe(0)
  expect(listenerCount("live:state")).toBe(0)
  expect(listenerCount("live:level")).toBe(0)
})

test("入れ替わって届いた古い状態の知らせは捨てる", async () => {
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(app.GetStatus).toHaveBeenCalled())
  emit("live:state", { ...idleStatus, rec: 1, rev: 5, state: "finishing", backlog: 1 })
  emit("live:state", { ...idleStatus, rec: 1, rev: 4, state: "idle" }) // 先に作られた「停止」が後から届いた
  expect(result.current.state).toBe("finishing")
  emit("live:state", { ...idleStatus, rec: 1, rev: 6, state: "idle" })
  expect(result.current.state).toBe("idle")
})

test("遅れて届いた起動時の状態で、新しい区間の失敗を消さない", async () => {
  let resolve: (v: unknown) => void = () => {}
  app.GetStatus.mockReturnValue(new Promise((r) => (resolve = r)))
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(listenerCount("live:segment")).toBe(1))
  emit("live:segment", segment(0, { rec: 1, rev: 2, status: "failed", text: "", error: "400" }))
  await act(async () => {
    resolve({ ...idleStatus, rec: 1, rev: 1, state: "finishing", segments: [segment(0, { rev: 1, status: "pending", text: "" })] })
  })
  expect(result.current.segments).toHaveLength(1)
  expect(result.current.segments[0]).toMatchObject({ status: "failed", rev: 2 })
})

test("録音が変わったら区間を入れ替え、前の録音の知らせは捨てる", async () => {
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(app.GetStatus).toHaveBeenCalled())
  emit("live:segment", segment(0, { rec: 1, rev: 1 }))
  emit("live:segment", segment(1, { rec: 1, rev: 1, text: "前の録音だけの発話" })) // 新しい録音には無い番号
  // 新しい録音の区間が Start の戻りより先に届いても消えない
  let resolve: (v: unknown) => void = () => {}
  app.Start.mockReturnValueOnce(new Promise((r) => (resolve = r)))
  let started: Promise<void> = Promise.resolve()
  act(() => {
    started = result.current.start("次")
  })
  emit("live:segment", segment(0, { rec: 2, rev: 1, text: "次の発話" }))
  await act(async () => {
    resolve({ ...idleStatus, rec: 2, state: "recording", segments: [] })
    await started
  })
  expect(result.current.segments.map((s) => s.text)).toEqual(["次の発話"])
  emit("live:segment", segment(1, { rec: 1, rev: 3, text: "前の録音の遅れた知らせ" }))
  expect(result.current.segments.map((s) => s.text)).toEqual(["次の発話"])
})

test("古い状態の知らせでも、同じ録音の区間は取り込む", async () => {
  let resolve: (v: unknown) => void = () => {}
  app.GetStatus.mockReturnValueOnce(new Promise((r) => (resolve = r)))
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(listenerCount("live:state")).toBe(1))
  emit("live:state", { ...idleStatus, rec: 1, rev: 5, state: "finishing" })
  await act(async () => {
    resolve({ ...idleStatus, rec: 1, rev: 3, state: "recording", segments: [segment(1, { rev: 2, text: "取りこぼさない" })] })
  })
  expect(result.current.state).toBe("finishing")
  expect(result.current.segments.map((s) => s.text)).toEqual(["取りこぼさない"])
})

test("開始に失敗して前の録音に戻ったら、前の録音の区間を読み直す", async () => {
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(listenerCount("live:state")).toBe(1))
  emit("live:state", { ...idleStatus, rec: 1, rev: 1 })
  emit("live:segment", segment(0, { rec: 1, rev: 1, status: "failed", text: "", error: "400" }))
  emit("live:state", { ...idleStatus, rec: 2, rev: 2, state: "starting" })
  expect(result.current.segments).toHaveLength(0)
  app.GetStatus.mockResolvedValueOnce({
    ...idleStatus,
    rec: 1,
    rev: 3,
    error: "マイクを開けません",
    errorId: 1,
    segments: [segment(0, { rec: 1, rev: 1, status: "failed", text: "", error: "400" })],
  })
  emit("live:state", { ...idleStatus, rec: 1, rev: 3, state: "idle", error: "マイクを開けません", errorId: 1 })
  await waitFor(() => expect(result.current.segments).toHaveLength(1))
  expect(result.current.segments[0]).toMatchObject({ status: "failed" })
  expect(result.current.errorId).toBe(1)
})

test("起動時の読み込みに失敗しても、次の知らせで区間を読み直す", async () => {
  app.GetStatus.mockRejectedValueOnce(new Error("bridge down"))
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(app.GetStatus).toHaveBeenCalledTimes(1))
  app.GetStatus.mockResolvedValueOnce({
    ...idleStatus,
    rec: 1,
    rev: 2,
    segments: [segment(0, { rec: 1, rev: 1, status: "failed", text: "", error: "400" })],
  })
  emit("live:state", { ...idleStatus, rec: 1, rev: 1 })
  await waitFor(() => expect(result.current.segments).toHaveLength(1))
})

test("録音中に初回の読み込みに失敗しても、次の区間の知らせで状態と前の区間を読み直す", async () => {
  app.GetStatus.mockRejectedValueOnce(new Error("bridge down"))
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(app.GetStatus).toHaveBeenCalledTimes(1))
  app.GetStatus.mockResolvedValueOnce({
    ...idleStatus,
    rec: 1,
    rev: 5,
    state: "recording",
    segments: [segment(0, { rec: 1, rev: 2 })],
  })
  // 録音中は区間の知らせしか来ない
  emit("live:segment", segment(1, { rec: 1, rev: 1 }))
  await waitFor(() => expect(result.current.segments).toHaveLength(2))
  expect(result.current.state).toBe("recording")
})

test("読み込み済みの録音から切り替えて戻ったら、区間を読み直す", async () => {
  app.GetStatus.mockResolvedValueOnce({
    ...idleStatus,
    rec: 1,
    rev: 1,
    segments: [segment(0, { rec: 1, rev: 1, status: "failed", text: "", error: "400" })],
  })
  const { result } = renderHook(() => useLive())
  await waitFor(() => expect(result.current.segments).toHaveLength(1))
  let resolveNew: (v: unknown) => void = () => {}
  app.GetStatus.mockReturnValueOnce(new Promise((r) => (resolveNew = r))) // 新しい録音の読み込みは遅れる
  emit("live:state", { ...idleStatus, rec: 2, rev: 2, state: "starting" })
  expect(result.current.segments).toHaveLength(0)
  app.GetStatus.mockResolvedValueOnce({
    ...idleStatus,
    rec: 1,
    rev: 3,
    segments: [segment(0, { rec: 1, rev: 1, status: "failed", text: "", error: "400" })],
  })
  emit("live:state", { ...idleStatus, rec: 1, rev: 3, state: "idle" })
  await waitFor(() => expect(result.current.segments).toHaveLength(1))
  await act(async () => resolveNew({ ...idleStatus, rec: 2, rev: 2, state: "starting", segments: [] }))
  expect(result.current.segments).toHaveLength(1)
})

test("逆順に届いた別々のエラーも、それぞれ知らせる", async () => {
  const { toast } = await import("@ui-sdk/react/toast")
  const spy = vi.spyOn(toast, "error")
  renderHook(() => useLive())
  await waitFor(() => expect(listenerCount("live:state")).toBe(1))
  emit("live:state", { ...idleStatus, rec: 1, rev: 4, error: "二つ目", errorId: 2 })
  emit("live:state", { ...idleStatus, rec: 1, rev: 3, error: "一つ目", errorId: 1 })
  const bodies = spy.mock.calls.map((c) => (c[1] as { description?: string } | undefined)?.description)
  expect(bodies).toContain("一つ目")
  expect(bodies).toContain("二つ目")
  spy.mockRestore()
})

test("本文が空の新しい知らせが先に届いても、同じ番号のエラーを知らせる", async () => {
  const { toast } = await import("@ui-sdk/react/toast")
  const spy = vi.spyOn(toast, "error")
  renderHook(() => useLive())
  await waitFor(() => expect(listenerCount("live:state")).toBe(1))
  emit("live:state", { ...idleStatus, rec: 1, rev: 11, state: "starting", error: "", errorId: 5 })
  emit("live:state", { ...idleStatus, rec: 1, rev: 10, error: "マイクが外れました", errorId: 5 })
  const bodies = spy.mock.calls.map((c) => (c[1] as { description?: string } | undefined)?.description)
  expect(bodies).toEqual(["マイクが外れました"])
  spy.mockRestore()
})
