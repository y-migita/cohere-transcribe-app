export function formatDuration(sec: number) {
  const s = Math.floor(sec)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const pad = (n: number) => String(n).padStart(2, "0")
  return h > 0 ? `${h}:${pad(m)}:${pad(s % 60)}` : `${pad(m)}:${pad(s % 60)}`
}

export function formatClock(value: string | Date) {
  const d = typeof value === "string" ? new Date(value) : value
  return d.toLocaleTimeString("ja-JP", { hour: "2-digit", minute: "2-digit", second: "2-digit" })
}

export function errorMessage(e: unknown) {
  if (e instanceof Error) return e.message
  return String(e)
}

// formatBytes はファイルの大きさを「2.4 GB」「530 MB」のように書きます(1000 区切り。Finder と同じ)
export function formatBytes(n: number) {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)} GB`
  if (n >= 1e6) return `${Math.round(n / 1e6)} MB`
  return `${Math.max(0, Math.round(n / 1e3))} KB`
}

// formatTimecode は録音の先頭からの秒を「1:02.5」「1:02:05.4」のように 0.1 秒まで書きます(字幕の時刻の編集用)
export function formatTimecode(sec: number) {
  const tenths = Math.round(Math.max(0, sec) * 10)
  const h = Math.floor(tenths / 36000)
  const m = Math.floor((tenths % 36000) / 600)
  const s = ((tenths % 600) / 10).toFixed(1).padStart(4, "0")
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${s}` : `${m}:${s}`
}

// parseTimecode は「62.5」「1:02.5」「1:02:05,4」を秒にします。読めなければ null
export function parseTimecode(text: string): number | null {
  const parts = text.trim().replace(",", ".").split(":")
  if (parts.length > 3 || parts.some((p) => !/^\d+(\.\d+)?$/.test(p))) return null
  const nums = parts.map(Number)
  // 時・分は整数、分と秒は 60 未満(先頭の単位だけは 60 以上でもよい)
  if (nums.slice(0, -1).some((n) => !Number.isInteger(n))) return null
  if (nums.slice(1).some((n) => n >= 60)) return null
  return nums.reduce((acc, n) => acc * 60 + n, 0)
}
