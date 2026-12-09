import { act } from "@testing-library/react"
import { vi } from "vitest"

type Listener = (data: any) => void

const listeners = new Map<string, Set<Listener>>()

export const defaultSettings = {
  model: "cohere-transcribe-2.0-q8",
  diarize: true,
  diarizer: "nemotron-3-diarization-q8",
  language: "ja",
  deviceId: "",
  saveDir: "/tmp/LiveTranscribe",
  minSeconds: 8,
  maxSeconds: 25,
}

const model = (id: string, kind: string, name: string, size: number, license: string) => ({
  id,
  kind,
  name,
  description: `${name} の説明`,
  repo: "example/repo",
  file: `${id}.gguf`,
  size,
  license,
  licenseUrl: `https://example.com/${id}/license`,
  installed: true,
  downloading: false,
  done: size,
})

// Go の models.Catalog と同じ並び(ダウンロード済みにしておく)
export const defaultModels = [
  model("cohere-transcribe-2.0-q8", "transcribe", "Cohere Transcribe 2", 2352361856, "Apache-2.0"),
  model("cohere-transcribe-2.0-nano-q8", "transcribe", "Cohere Transcribe 2 nano", 527797280, "Apache-2.0"),
  model("nemotron-3-diarization-q8", "diarize", "Nemotron 3 Diarization", 108664384, "OpenMDW-1.1"),
  model("sortformer-4spk-v2.1-q8", "diarize", "Streaming Sortformer v2.1", 139310336, "NVIDIA Open Model License"),
]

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
  EditSegment: vi.fn(),
  CopyTranscript: vi.fn(),
  Export: vi.fn(),
  RevealFile: vi.fn(),
  ImportAudio: vi.fn(),
  ListModels: vi.fn(),
  DownloadModel: vi.fn(),
  CancelDownload: vi.fn(),
  DeleteModel: vi.fn(),
}

// wailsjs/runtime/runtime の代わり
export const runtime = {
  EventsOn: vi.fn((name: string, cb: Listener) => {
    if (!listeners.has(name)) listeners.set(name, new Set())
    listeners.get(name)!.add(cb)
    return () => listeners.get(name)?.delete(cb)
  }),
  BrowserOpenURL: vi.fn(),
}

export function resetWails() {
  listeners.clear()
  for (const fn of Object.values(app)) fn.mockReset()
  runtime.BrowserOpenURL.mockReset()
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
  app.EditSegment.mockResolvedValue(undefined)
  app.CopyTranscript.mockResolvedValue(undefined)
  app.Export.mockResolvedValue("")
  app.RevealFile.mockResolvedValue(undefined)
  app.ImportAudio.mockImplementation(async () => ({
    ...idleStatus,
    rec: ++rec,
    state: "recording",
    title: "定例の録音",
    imported: 100,
    file: "/tmp/LiveTranscribe/2026-12-08_1000_定例の録音.md",
    startedAt: new Date().toISOString(),
  }))
  app.ListModels.mockResolvedValue(defaultModels.map((m) => ({ ...m })))
  app.DownloadModel.mockResolvedValue(undefined)
  app.CancelDownload.mockResolvedValue(undefined)
  app.DeleteModel.mockResolvedValue(undefined)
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
