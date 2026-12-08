// `npm run dev` をブラウザで直接開いたとき(Wails の外)だけ使う、Go 側の簡易モック。
type Listener = (...args: unknown[]) => void

export function installWailsMock() {
  const listeners = new Map<string, Set<Listener>>()
  const emit = (name: string, data: unknown) => listeners.get(name)?.forEach((cb) => cb(data))

  let settings = {
    serverUrl: "http://127.0.0.1:8000",
    model: "CohereLabs/cohere-transcribe-2.0",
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

  let rec = 0
  const App = {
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
          ? { ...seg, status: "failed", error: "文字起こしサーバーのエラー (500): model is loading", attempts: 4 }
          : { ...seg, status: "done", text }), 1800 + i * 1500))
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
    LogInfo: () => {},
    LogError: () => {},
  }
}
