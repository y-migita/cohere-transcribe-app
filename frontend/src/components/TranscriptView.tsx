import { useState } from "react"
import type { live } from "../../wailsjs/go/models"
import { Button } from "@ui-sdk/react/button"
import {
  createScrollAreaController,
  ScrollArea,
  ScrollAreaContent,
  ScrollAreaScrollbar,
  ScrollAreaScrollToEnd,
  ScrollAreaThumb,
  ScrollAreaViewport,
} from "@ui-sdk/react/scroll-area"
import { toast } from "@ui-sdk/react/toast"
import { AlertTriangleIcon, ArrowDownToLineIcon, ArrowUpToLineIcon, MicIcon, PencilIcon, RotateCwIcon } from "lucide-react"
import { Retry } from "../../wailsjs/go/main/App"
import type { Segment } from "../hooks/useLive"
import { errorMessage, formatClock } from "../lib/format"
import { SegmentEditor } from "./SegmentEditor"

// Playback は音声を再生できるときに渡す。time は再生位置(秒)、active は再生を始めたか、seek はそこから再生する
export type Playback = { time: number; active: boolean; seek: (t: number) => void }

type Props = {
  segments: Segment[]
  recording: boolean
  speaking: boolean
  playback?: Playback
  // onEdit は区間を直す。渡したときだけ(録音や文字起こしを終えたあと)、各区間に編集ボタンを出す
  onEdit?: (seq: number, edit: live.SegmentEdit) => Promise<void>
}

export function TranscriptView({ segments, recording, speaking, playback, onEdit }: Props) {
  // 一度に直せるのは 1 区間
  const [editing, setEditing] = useState<number | null>(null)
  const visible = segments.filter((s) => s.status !== "done" || s.text.trim() !== "")
  const [scroller] = useState(createScrollAreaController)

  return (
    <ScrollArea className="transcript-scroll min-h-0 flex-1 rounded-none border-0" stickToEnd controller={scroller}>
      <ScrollAreaViewport role="region" aria-label="文字起こし" className="h-full">
        <ScrollAreaContent>
          <ol className="selectable mx-auto flex max-w-3xl flex-col gap-1 px-6 py-6">
            {visible.length === 0 && <EmptyState recording={recording} />}
            {visible.map((s) => (
              <SegmentRow
                key={s.seq}
                segment={s}
                playback={playback}
                editing={!!onEdit && editing === s.seq}
                onStartEdit={onEdit ? () => setEditing(s.seq) : undefined}
                onEndEdit={() => setEditing(null)}
                onEdit={onEdit}
              />
            ))}
            {recording && (
              <li className="flex items-center gap-3 py-2 pl-[5.5rem] text-sm text-muted-fg">
                <span
                  className={`size-2 rounded-full ${speaking ? "bg-rec rec-dot" : "bg-muted-fg/40"}`}
                  aria-hidden="true"
                />
                {speaking ? "聞き取り中…" : "待機中"}
              </li>
            )}
          </ol>
        </ScrollAreaContent>
      </ScrollAreaViewport>
      <ScrollAreaScrollbar>
        <ScrollAreaThumb />
      </ScrollAreaScrollbar>
      {/* 長い文字起こしで、一番上と一番下へ飛ぶボタン。端にいるときは隠す(style.css) */}
      <div className="jump-buttons">
        <Button aria-label="一番上へ" title="一番上へ" className="jump-to-start" onClick={() => scroller.scrollToStart()}>
          <ArrowUpToLineIcon aria-hidden="true" />
        </Button>
        <ScrollAreaScrollToEnd aria-label="一番下へ" title="一番下へ" render={<Button />}>
          <ArrowDownToLineIcon aria-hidden="true" />
        </ScrollAreaScrollToEnd>
      </div>
    </ScrollArea>
  )
}

// playingAt は再生位置が [start, end) に入っているか
function playingAt(p: Playback | undefined, start: number, end: number) {
  return !!p?.active && p.time >= start && p.time < end
}

// seekUnlessSelecting は本文を押したらそこから再生する。文字を選んでいるとき(コピーしたいとき)は動かない
function seekUnlessSelecting(p: Playback | undefined, t: number) {
  if (!p || window.getSelection()?.toString()) return
  p.seek(t)
}

const PLAYING = "bg-[color-mix(in_srgb,var(--ui-primary)_8%,transparent)] rounded"

type RowProps = {
  segment: Segment
  playback?: Playback
  editing: boolean
  onStartEdit?: () => void
  onEndEdit: () => void
  onEdit?: (seq: number, edit: live.SegmentEdit) => Promise<void>
}

function SegmentRow({ segment: s, playback, editing, onStartEdit, onEndEdit, onEdit }: RowProps) {
  const clock = formatClock(String(s.wallTime))
  const done = s.status === "done"
  const canSeek = !!playback && done && !editing
  const lineClass = `text-[15px] leading-relaxed ${canSeek ? "cursor-pointer" : ""}`
  if (editing && onEdit) {
    return (
      <li className="grid grid-cols-[4.5rem_1fr] gap-4 rounded-lg bg-muted/60 px-2 py-3">
        <time className="pt-2 font-mono text-xs tabular-nums text-muted-fg" dateTime={String(s.wallTime)}>
          {clock}
        </time>
        <SegmentEditor
          segment={s}
          now={playback?.time}
          onCancel={onEndEdit}
          onSave={async (edit) => {
            await onEdit(s.seq, edit)
            onEndEdit()
          }}
        />
      </li>
    )
  }
  return (
    <li className="group grid grid-cols-[4.5rem_1fr_auto] gap-4 rounded-lg px-2 py-2 hover:bg-muted/60">
      {canSeek ? (
        <button
          type="button"
          className="self-start text-left font-mono text-xs tabular-nums text-muted-fg hover:text-fg hover:underline"
          aria-label={`${clock} から再生`}
          title="ここから再生"
          onClick={() => playback.seek(s.start)}
        >
          <time className="pt-0.5" dateTime={String(s.wallTime)}>
            {clock}
          </time>
        </button>
      ) : (
        <time className="pt-0.5 font-mono text-xs tabular-nums text-muted-fg" dateTime={String(s.wallTime)}>
          {clock}
        </time>
      )}
      {done && !s.utterances?.length && (
        <p
          className={`${lineClass} ${playingAt(playback, s.start, s.end) ? PLAYING : ""}`}
          onClick={canSeek ? () => seekUnlessSelecting(playback, s.start) : undefined}
        >
          {s.text}
        </p>
      )}
      {done && !!s.utterances?.length && (
        <div className="flex flex-col gap-1.5">
          {s.utterances.map((u, i) => (
            <p
              key={i}
              className={`${lineClass} ${playingAt(playback, u.start, u.end) ? PLAYING : ""}`}
              onClick={canSeek ? () => seekUnlessSelecting(playback, u.start) : undefined}
            >
              <SpeakerChip speaker={u.speaker} />
              {u.text}
            </p>
          ))}
        </div>
      )}
      {s.status === "pending" && (
        <div className="flex flex-col gap-2 py-1.5" aria-label="文字起こし中">
          <div className="h-3 w-4/5 animate-pulse rounded bg-muted" />
          <div className="h-3 w-2/5 animate-pulse rounded bg-muted" />
          {s.attempts > 1 && <span className="text-xs text-muted-fg">再試行中({s.attempts} 回目)</span>}
        </div>
      )}
      {s.status === "failed" && (
        <div className="flex items-start justify-between gap-3">
          <p className="flex items-start gap-2 text-sm text-[var(--ui-destructive)]">
            <AlertTriangleIcon className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <span>{s.error || "文字起こしに失敗しました"}</span>
          </p>
          <Button
            onClick={() =>
              Retry(s.seq).catch((e) => toast.error("再実行できませんでした", { description: errorMessage(e) }))
            }
          >
            <RotateCwIcon className="size-4" aria-hidden="true" />
            再実行
          </Button>
        </div>
      )}
      {done && onStartEdit ? (
        <Button
          aria-label={`${clock} の区間を編集`}
          title="編集"
          className="self-start opacity-0 group-hover:opacity-100 focus-visible:opacity-100"
          onClick={onStartEdit}
        >
          <PencilIcon aria-hidden="true" />
        </Button>
      ) : (
        <span />
      )}
    </li>
  )
}

// 話者ごとの色(8 人まで。それより多ければ繰り返す)。暗い背景では明るい色にする
const SPEAKER_COLORS = [
  ["#2563eb", "#60a5fa"],
  ["#db2777", "#f472b6"],
  ["#059669", "#34d399"],
  ["#d97706", "#fbbf24"],
  ["#7c3aed", "#a78bfa"],
  ["#0891b2", "#22d3ee"],
  ["#dc2626", "#f87171"],
  ["#65a30d", "#a3e635"],
]

function SpeakerChip({ speaker }: { speaker: number }) {
  const [light, dark] = SPEAKER_COLORS[(speaker - 1 + SPEAKER_COLORS.length) % SPEAKER_COLORS.length]
  const color = `light-dark(${light}, ${dark})`
  return (
    <span
      className="mr-2 inline-block rounded px-1.5 py-px align-[1px] text-xs font-medium"
      style={{ color, backgroundColor: `color-mix(in srgb, ${color} 16%, transparent)` }}
    >
      話者{speaker}
    </span>
  )
}

function EmptyState({ recording }: { recording: boolean }) {
  return (
    <li className="flex flex-col items-center gap-3 py-24 text-center text-muted-fg">
      <MicIcon className="size-8" aria-hidden="true" />
      {recording ? (
        <p>話し始めると、区切りごとにここへ文字起こしが追加されます。</p>
      ) : (
        <>
          <p className="text-fg">会議名を入れて「録音開始」を押すか、録音済みの音声ファイルを取り込んでください。</p>
          <p className="text-sm">
            発話の切れ目で区切ってこの Mac の中で文字起こしし、数秒遅れで追記していきます。止めたあとで話者を分けます。
          </p>
        </>
      )}
    </li>
  )
}
