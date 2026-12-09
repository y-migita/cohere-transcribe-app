import { Button } from "@ui-sdk/react/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@ui-sdk/react/select"
import { Slider, SliderControl, SliderIndicator, SliderThumb, SliderTrack } from "@ui-sdk/react/slider"
import { AlertTriangleIcon, PauseIcon, PlayIcon, RotateCcwIcon, RotateCwIcon } from "lucide-react"
import { PLAYBACK_RATES, type AudioPlayer } from "../hooks/useAudioPlayer"
import { formatDuration } from "../lib/format"

// SKIP は戻る・進むボタンで動く秒数
const SKIP = 5

// PlayerBar は録音の音声の再生・一時停止、位置の移動、速度の切り替えです。
export function PlayerBar({ player: p }: { player: AudioPlayer }) {
  const disabled = !p.ready
  const max = Math.max(p.duration, 0.01)
  return (
    <section aria-label="音声の再生" className="flex items-center gap-2 border-t border-line px-4 py-2">
      <audio {...p.audioProps} className="hidden" />
      <Button aria-label={`${SKIP} 秒戻る`} title={`${SKIP} 秒戻る`} disabled={disabled} onClick={() => p.skip(-SKIP)}>
        <RotateCcwIcon aria-hidden="true" />
      </Button>
      <Button
        data-variant="solid"
        aria-label={p.playing ? "一時停止" : "再生"}
        title={p.playing ? "一時停止" : "再生"}
        disabled={disabled}
        onClick={p.toggle}
      >
        {p.playing ? <PauseIcon aria-hidden="true" /> : <PlayIcon aria-hidden="true" />}
      </Button>
      <Button aria-label={`${SKIP} 秒進む`} title={`${SKIP} 秒進む`} disabled={disabled} onClick={() => p.skip(SKIP)}>
        <RotateCwIcon aria-hidden="true" />
      </Button>
      <span className="w-12 shrink-0 text-right font-mono text-xs tabular-nums text-muted-fg">{formatDuration(p.time)}</span>
      <Slider
        className="min-w-0 flex-1"
        value={Math.min(p.time, max)}
        min={0}
        max={max}
        step={0.1}
        largeStep={SKIP}
        format={(v: number) => `${formatDuration(v)} / ${formatDuration(p.duration)}`}
        disabled={disabled}
        onValueChange={(v: number | number[]) => p.seek(Array.isArray(v) ? v[0] : v)}
      >
        <SliderControl>
          <SliderTrack>
            <SliderIndicator />
            <SliderThumb aria-label="再生位置" />
          </SliderTrack>
        </SliderControl>
      </Slider>
      <span className="w-12 shrink-0 font-mono text-xs tabular-nums text-muted-fg">{formatDuration(p.duration)}</span>
      <Select value={String(p.rate)} onValueChange={(v: string | null) => v && p.setRate(Number(v))} disabled={disabled}>
        <SelectTrigger aria-label="再生速度" className="w-20 min-w-0 shrink-0">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {PLAYBACK_RATES.map((r) => (
            <SelectItem key={r} value={String(r)}>
              {r}×
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {p.loading && <span className="shrink-0 text-xs text-muted-fg">読み込み中…</span>}
      {p.error && (
        <span className="flex shrink-0 items-center gap-1 text-xs text-[var(--ui-destructive)]" title={p.error}>
          <AlertTriangleIcon className="size-3.5" aria-hidden="true" />
          再生できません
        </span>
      )}
    </section>
  )
}
