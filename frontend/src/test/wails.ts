import { act } from "@testing-library/react"
import { vi } from "vitest"

type Listener = (data: any) => void

const listeners = new Map<string, Set<Listener>>()

export const defaultSettings = {
  serverUrl: "http://127.0.0.1:8000",
  model: "CohereLabs/cohere-transcribe-2.0",
  language: "ja",
  deviceId: "",
  saveDir: "/tmp/LiveTranscribe",
  minSeconds: 8,
  maxSeconds: 25,
}

export const idleStatus = {
  state: "idle",
  backlog: 0,
  file: "",
  title: "",
  startedAt: "",
  error: "",
  rev: 0,
  segments: [],
}

// wailsjs/go/main/App の代わり
export const app = {
  GetSettings: vi.fn(),
  GetStatus: vi.fn(),
  ListDevices: vi.fn(),
  UpdateSettings: vi.fn(),
  ChooseSaveDir: vi.fn(),
  Start: vi.fn(),
  Stop: vi.fn(),
  Retry: vi.fn(),
  CopyTranscript: vi.fn(),
  Export: vi.fn(),
  RevealFile: vi.fn(),
}

// wailsjs/runtime/runtime の代わり
export const runtime = {
  EventsOn: vi.fn((name: string, cb: Listener) => {
    if (!listeners.has(name)) listeners.set(name, new Set())
    listeners.get(name)!.add(cb)
    return () => listeners.get(name)?.delete(cb)
  }),
}

export function resetWails() {
  listeners.clear()
  for (const fn of Object.values(app)) fn.mockReset()
  app.GetSettings.mockResolvedValue({ ...defaultSettings })
  app.GetStatus.mockResolvedValue({ ...idleStatus })
  app.ListDevices.mockResolvedValue([
    { id: "01", name: "内蔵マイク", isDefault: true },
    { id: "02", name: "BlackHole 2ch", isDefault: false },
  ])
  app.UpdateSettings.mockImplementation(async (s) => ({ ...defaultSettings, ...s }))
  app.ChooseSaveDir.mockResolvedValue("")
  let rec = 0
  app.Start.mockImplementation(async (title: string) => ({
    ...idleStatus,
    rec: ++rec,
    state: "recording",
    title,
    file: `/tmp/LiveTranscribe/2026-12-08_1000_${title}.md`,
    startedAt: new Date().toISOString(),
  }))
  app.Stop.mockResolvedValue(undefined)
  app.Retry.mockResolvedValue(undefined)
  app.CopyTranscript.mockResolvedValue(undefined)
  app.Export.mockResolvedValue("")
  app.RevealFile.mockResolvedValue(undefined)
}

export function emit(name: string, data: unknown) {
  act(() => {
    listeners.get(name)?.forEach((cb) => cb(data))
  })
}

// emitMany は 1 回の描画の前に、続けて知らせを届ける
export function emitMany(name: string, list: unknown[]) {
  act(() => {
    for (const data of list) listeners.get(name)?.forEach((cb) => cb(data))
  })
}

export function listenerCount(name: string) {
  return listeners.get(name)?.size ?? 0
}

export function segment(seq: number, patch: Record<string, unknown> = {}) {
  return {
    seq,
    start: seq * 10,
    end: seq * 10 + 10,
    wallTime: new Date(2026, 11, 8, 10, 0, seq * 10).toISOString(),
    status: "done",
    text: `発話 ${seq}`,
    attempts: 1,
    ...patch,
  }
}
