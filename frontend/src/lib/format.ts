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
