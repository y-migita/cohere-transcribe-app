import { useState } from "react"
import { Button } from "@ui-sdk/react/button"
import { Input } from "@ui-sdk/react/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@ui-sdk/react/select"
import { Textarea } from "@ui-sdk/react/textarea"
import { CrosshairIcon } from "lucide-react"
import type { live } from "../../wailsjs/go/models"
import type { Segment } from "../hooks/useLive"
import { formatTimecode, parseTimecode } from "../lib/format"

// MAX_SPEAKER は選べる話者の番号の上限(Go の live.maxSpeaker と同じ)
const MAX_SPEAKER = 8

type Line = { speaker: number; start: string; end: string; text: string }

type Props = {
  segment: Segment
  // now は再生位置(秒)。渡すと、時刻の欄に再生位置を入れるボタンが出る
  now?: number
  onSave: (edit: live.SegmentEdit) => Promise<void>
  onCancel: () => void
}

// SegmentEditor は 1 区間の文・話者・開始と終了の時刻(字幕の時刻)を直します。
// 話者を分けた区間は発言ごとに、分けていない区間は区間全体を 1 行として直します。
export function SegmentEditor({ segment: s, now, onSave, onCancel }: Props) {
  const split = !!s.utterances?.length
  const [lines, setLines] = useState<Line[]>(() =>
    split
      ? s.utterances!.map((u) => ({ speaker: u.speaker, start: formatTimecode(u.start), end: formatTimecode(u.end), text: u.text }))
      : [{ speaker: 0, start: formatTimecode(s.start), end: formatTimecode(s.end), text: s.text }]
  )
  const [error, setError] = useState("")
  const [saving, setSaving] = useState(false)

  const update = (i: number, patch: Partial<Line>) => setLines((ls) => ls.map((l, j) => (j === i ? { ...l, ...patch } : l)))

  const save = async () => {
    const parsed: { speaker: number; start: number; end: number; text: string }[] = []
    for (const [i, l] of lines.entries()) {
      const start = parseTimecode(l.start)
      const end = parseTimecode(l.end)
      const where = split ? `${i + 1} 件目の発言の` : ""
      if (start === null || end === null) {
        setError(`${where}時刻を「1:02.5」のように入れてください`)
        return
      }
      if (end <= start) {
        setError(`${where}終了は開始より後にしてください`)
        return
      }
      parsed.push({ speaker: l.speaker, start, end, text: l.text })
    }
    const edit = split
      ? {
          start: Math.min(...parsed.map((p) => p.start)),
          end: Math.max(...parsed.map((p) => p.end)),
          text: "",
          utterances: parsed,
        }
      : { start: parsed[0].start, end: parsed[0].end, text: parsed[0].text, utterances: [] }
    setError("")
    setSaving(true)
    try {
      await onSave(edit as live.SegmentEdit)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setSaving(false)
    }
  }

  return (
    <div
      className="flex flex-col gap-3"
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.stopPropagation()
          onCancel()
        }
      }}
    >
      {lines.map((l, i) => (
        <div key={i} className="flex flex-col gap-1.5">
          <div className="flex flex-wrap items-center gap-2">
            {split && (
              <Select value={String(l.speaker)} onValueChange={(v: string | null) => v && update(i, { speaker: Number(v) })}>
                <SelectTrigger aria-label={`${i + 1} 件目の話者`} className="w-24 min-w-0">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {Array.from({ length: MAX_SPEAKER }, (_, n) => (
                    <SelectItem key={n + 1} value={String(n + 1)}>
                      話者{n + 1}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
            <TimeField
              label={split ? `${i + 1} 件目の開始` : "開始"}
              value={l.start}
              onChange={(v) => update(i, { start: v })}
              now={now}
            />
            <span className="text-muted-fg" aria-hidden="true">
              –
            </span>
            <TimeField
              label={split ? `${i + 1} 件目の終了` : "終了"}
              value={l.end}
              onChange={(v) => update(i, { end: v })}
              now={now}
            />
          </div>
          <Textarea
            aria-label={split ? `${i + 1} 件目の文` : "文"}
            value={l.text}
            onValueChange={(v: string) => update(i, { text: v })}
            autoResize
            rows={1}
            submitShortcut="mod+enter"
            onSubmit={() => void save()}
            className="text-[15px] leading-relaxed"
          />
        </div>
      ))}
      {error && (
        <p role="alert" className="text-xs text-[var(--ui-destructive)]">
          {error}
        </p>
      )}
      <div className="flex items-center justify-end gap-2">
        <span className="mr-auto text-xs text-muted-fg">⌘↩ で保存、esc でやめる。時刻は録音の先頭からの「分:秒」</span>
        <Button onClick={onCancel} disabled={saving}>
          キャンセル
        </Button>
        <Button data-variant="solid" onClick={save} disabled={saving}>
          保存
        </Button>
      </div>
    </div>
  )
}

function TimeField({ label, value, onChange, now }: { label: string; value: string; onChange: (v: string) => void; now?: number }) {
  return (
    <span className="flex items-center gap-1">
      <Input
        aria-label={label}
        value={value}
        onValueChange={(v: string) => onChange(v)}
        inputMode="decimal"
        className="w-24 min-w-0 font-mono text-xs tabular-nums"
      />
      {now !== undefined && (
        <Button
          aria-label={`${label}に再生位置を入れる`}
          title="再生位置を入れる"
          onClick={() => onChange(formatTimecode(now))}
        >
          <CrosshairIcon aria-hidden="true" />
        </Button>
      )}
    </span>
  )
}
