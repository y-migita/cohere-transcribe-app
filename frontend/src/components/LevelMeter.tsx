import { Meter, MeterIndicator, MeterTrack } from "@ui-sdk/react/meter"
import type { Level } from "../hooks/useLive"

// -60dBFS〜0dBFS を 0〜100 に割り当てる
function toPercent(db: number) {
  return Math.round(Math.min(100, Math.max(0, ((db + 60) / 60) * 100)))
}

export function LevelMeter({ level, active }: { level: Level; active: boolean }) {
  const value = active ? toPercent(level.DBFS) : 0
  return (
    <Meter value={value} aria-label="入力レベル" className="min-w-0 w-28">
      <MeterTrack className="h-1.5 overflow-hidden rounded-full bg-muted">
        <MeterIndicator
          className={`h-full rounded-full transition-[width] duration-75 ${level.Speaking ? "bg-rec" : "bg-muted-fg/50"}`}
        />
      </MeterTrack>
    </Meter>
  )
}
