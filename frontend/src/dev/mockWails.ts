// `npm run dev` をブラウザで直接開いたとき(Wails の外)だけ使う、Go 側の簡易モック。
type Listener = (...args: unknown[]) => void

export function installWailsMock() {
  const listeners = new Map<string, Set<Listener>>()
  const emit = (name: string, data: unknown) => listeners.get(name)?.forEach((cb) => cb(data))

  let settings = {
    model: "cohere-transcribe-2.0-q8",
    diarize: true,
    diarizer: "nemotron-3-diarization-q8",
    language: "ja",
    deviceId: "",
    saveDir: "~/Documents/LiveTranscribe",
    minSeconds: 8,
    maxSeconds: 25,
  }
  let timers: number[] = []
  let startedAt = new Date()
  const lines = [
    "それでは定例を始めます。まず先週の振り返りからお願いします。",
    "先週は検索画面の改修を進めて、レビューまで終わっています。",
    "テストは全部パスしていて、今日中にマージできる見込みです。",
    "ありがとうございます。リリースは来週の水曜を予定しています。",
  ]

  const entry = (id: string, kind: string, name: string, description: string, size: number, license: string) => ({
    id, kind, name, description, size, license, repo: "", file: `${id}.gguf`,
    licenseUrl: "https://huggingface.co", installed: kind === "transcribe" && !id.includes("nano"), downloading: false, done: 0,
  })
  const models = [
    entry("cohere-transcribe-2.0-q8", "transcribe", "Cohere Transcribe 2", "精度を優先。日本語を含む 14 言語", 2352361856, "Apache-2.0"),
    entry("cohere-transcribe-2.0-nano-q8", "transcribe", "Cohere Transcribe 2 nano", "軽くて速い。メモリの少ない Mac 向け", 527797280, "Apache-2.0"),
    entry("nemotron-3-diarization-q8", "diarize", "Nemotron 3 Diarization", "最大 8 人まで分けられる", 108664384, "OpenMDW-1.1"),
    entry("sortformer-4spk-v2.1-q8", "diarize", "Streaming Sortformer v2.1", "最大 4 人まで。少人数の会議向け", 139310336, "NVIDIA Open Model License"),
  ]
  for (const m of models) if (m.installed) m.done = m.size
  const downloads = new Map<string, number>()
  const download = (id: string) => {
    const m = models.find((x) => x.id === id)
    if (!m || m.installed || downloads.has(id)) return
    m.downloading = true
    emit("models:progress", { ...m })
    downloads.set(id, window.setInterval(() => {
      m.done = Math.min(m.size, m.done + m.size / 20)
      if (m.done >= m.size) {
        clearInterval(downloads.get(id))
        downloads.delete(id)
        Object.assign(m, { installed: true, downloading: false })
      }
      emit("models:progress", { ...m })
    }, 200))
  }

  let rec = 0
  const App = {
    ListModels: async () => models.map((m) => ({ ...m })),
    DownloadModel: async (id: string) => download(id),
    CancelDownload: async (id: string) => {
      const m = models.find((x) => x.id === id)
      if (!m || !downloads.has(id)) return
      clearInterval(downloads.get(id))
      downloads.delete(id)
      m.downloading = false
      emit("models:progress", { ...m })
    },
    DeleteModel: async (id: string) => {
      const m = models.find((x) => x.id === id)
      if (!m) return
      Object.assign(m, { installed: false, done: 0 })
      emit("models:progress", { ...m })
    },
    ImportAudio: async (discardFailed: number) => App.Start("取り込んだ音声", discardFailed),
    GetSettings: async () => settings,
    GetStatus: async () => ({ state: "idle", backlog: 0, file: "", title: "", startedAt: "", error: "", segments: [] }),
    ListDevices: async () => [
      { id: "01", name: "MacBook Pro のマイク", isDefault: true },
      { id: "02", name: "BlackHole 2ch", isDefault: false },
    ],
    UpdateSettings: async (s: typeof settings) => (settings = { ...settings, ...s }),
    ChooseSaveDir: async () => "",
    Start: async (title: string, _discardFailed: number) => {
      startedAt = new Date()
      rec++
      const status = {
        state: "recording", backlog: 0, title, error: "", segments: [], rec,
        file: `~/Documents/LiveTranscribe/2026-12-08_1000_${title || "会議メモ"}.md`,
        startedAt: startedAt.toISOString(),
      }
      setTimeout(() => emit("live:state", status))
      let t = 0
      timers.push(window.setInterval(() => {
        t++
        const speaking = Math.sin(t / 3) > -0.3
        emit("live:level", { RMS: 0, DBFS: speaking ? -20 - Math.random() * 15 : -55, Speaking: speaking })
      }, 100))
      lines.forEach((text, i) => {
        const seg = {
          seq: i, start: i * 10, end: i * 10 + 10, attempts: 1,
          wallTime: new Date(startedAt.getTime() + i * 10000).toISOString(), status: "pending", text: "",
        }
        timers.push(window.setTimeout(() => emit("live:segment", seg), 800 + i * 1500))
        timers.push(window.setTimeout(() => emit("live:segment", i === 2
          ? { ...seg, status: "failed", error: "文字起こしに失敗しました: メモリが足りません", attempts: 4 }
          : { ...seg, status: "done", text, utterances: [{ speaker: (i % 2) + 1, start: seg.start, end: seg.end, text }] }), 1800 + i * 1500))
      })
      return status
    },
    Stop: async () => {
      timers.forEach((id) => { clearInterval(id); clearTimeout(id) })
      timers = []
      emit("live:state", { state: "idle", backlog: 0, file: "", title: "", startedAt: "", error: "", rec })
    },
    Retry: async () => {},
    CopyTranscript: async () => {},
    Export: async () => "",
    RevealFile: async () => {},
  }

  const w = window as unknown as Record<string, unknown>
  w.go = { main: { App } }
  w.runtime = {
    EventsOnMultiple: (name: string, cb: Listener) => {
      if (!listeners.has(name)) listeners.set(name, new Set())
      listeners.get(name)!.add(cb)
      return () => listeners.get(name)?.delete(cb)
    },
    BrowserOpenURL: (url: string) => window.open(url, "_blank"),
    LogInfo: () => {},
    LogError: () => {},
  }
}
