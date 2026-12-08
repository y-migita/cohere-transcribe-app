import { useEffect, useState } from "react"
import { Button } from "@ui-sdk/react/button"
import {
  Dialog,
  DialogBackdrop,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@ui-sdk/react/dialog"
import { Input } from "@ui-sdk/react/input"
import {
  Toast,
  ToastClose,
  ToastDescription,
  ToastRegion,
  ToastTitle,
  toast,
} from "@ui-sdk/react/toast"
import { Tooltip, TooltipContent, TooltipTrigger } from "@ui-sdk/react/tooltip"
import { CopyIcon, DownloadIcon, FolderOpenIcon, MicIcon, SettingsIcon, SquareIcon } from "lucide-react"
import { CopyTranscript, Export, GetSettings, RevealFile } from "../wailsjs/go/main/App"
import type { main } from "../wailsjs/go/models"
import { LevelMeter } from "./components/LevelMeter"
import { SettingsDialog } from "./components/SettingsDialog"
import { TranscriptView } from "./components/TranscriptView"
import { useLive } from "./hooks/useLive"
import { LANGUAGES, MODELS } from "./lib/constants"
import { errorMessage, formatDuration } from "./lib/format"

export function App() {
  const live = useLive()
  const [settings, setSettings] = useState<main.SettingsView | null>(null)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [title, setTitle] = useState("")
  // 確認ダイアログで見せている失敗区間の件数(開いていなければ null)。開いたあとに増えても、見せた件数だけを渡す
  const [confirmDiscard, setConfirmDiscard] = useState<number | null>(null)

  useEffect(() => {
    GetSettings()
      .then(setSettings)
      .catch((e) => toast.error("設定を読めませんでした", { description: errorMessage(e) }))
  }, [])

  // 起動時に設定を読めなかったときは、開くときに読み直す
  const openSettings = () => {
    if (settings) return setSettingsOpen(true)
    GetSettings()
      .then((s) => {
        setSettings(s)
        setSettingsOpen(true)
      })
      .catch((e) => toast.error("設定を読めませんでした", { description: errorMessage(e) }))
  }

  const recording = live.state === "recording"
  const busy = live.state !== "idle"
  const hasSegments = live.segments.length > 0
  const failedCount = live.segments.filter((s) => s.status === "failed").length
  // 録音中は区間の知らせしか届かないので、送信待ちの数は区間からも数える
  const pendingCount = live.segments.filter((s) => s.status === "pending").length

  // discardFailed は、確認ダイアログで破棄してよいと確かめた失敗区間の件数
  const onStart = async (discardFailed = 0) => {
    // 次の録音を始めると、失敗した区間の音声は再送できなくなる
    if (failedCount > discardFailed) {
      setConfirmDiscard(failedCount)
      return
    }
    setConfirmDiscard(null)
    try {
      await live.start(title, discardFailed)
    } catch (e) {
      toast.error("録音を開始できませんでした", { description: errorMessage(e) })
    }
  }

  const onExport = async (format: "md" | "txt" | "srt") => {
    try {
      const path = await Export(format)
      if (path) toast.success("書き出しました", { description: path })
    } catch (e) {
      toast.error("書き出せませんでした", { description: errorMessage(e) })
    }
  }

  const modelLabel = MODELS.find((m) => m.value === settings?.model)?.label.split("(")[0] ?? settings?.model
  const langLabel = LANGUAGES.find((l) => l.value === settings?.language)?.label

  return (
    <div className="flex h-full flex-col">
      <header
        className="flex items-center gap-3 border-b border-line px-4 py-3"
        style={{ ["--wails-draggable" as string]: "drag" }}
      >
        <Input
          aria-label="会議名"
          placeholder="会議名(例: 週次定例)"
          className="w-64"
          value={title}
          onValueChange={(v: string) => setTitle(v)}
          disabled={busy}
          style={{ ["--wails-draggable" as string]: "no-drag" }}
        />

        <div className="flex items-center gap-3 text-sm">
          <StatusBadge state={live.state} backlog={Math.max(live.backlog, pendingCount)} />
          {busy && live.state !== "starting" && (
            <span className="font-mono tabular-nums">{formatDuration(live.elapsed)}</span>
          )}
          <LevelMeter level={live.level} active={recording} />
        </div>

        <div className="ml-auto flex items-center gap-2" style={{ ["--wails-draggable" as string]: "no-drag" }}>
          {recording ? (
            <Button data-variant="record" onClick={() => live.stop().catch((e) => toast.error("停止できませんでした", { description: errorMessage(e) }))}>
              <SquareIcon className="size-3.5 fill-current" aria-hidden="true" />
              停止
            </Button>
          ) : (
            <Button data-variant="solid" onClick={() => onStart()} disabled={busy}>
              <MicIcon className="size-4" aria-hidden="true" />
              録音開始
            </Button>
          )}
          <Tooltip>
            <TooltipTrigger render={<Button aria-label="設定" onClick={openSettings} />}>
              <SettingsIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent>設定</TooltipContent>
          </Tooltip>
        </div>
      </header>

      <TranscriptView segments={live.segments} recording={recording} speaking={live.level.Speaking} />

      <footer className="flex items-center gap-2 border-t border-line px-4 py-2 text-xs text-muted-fg">
        <span className="truncate">
          {settings ? `${modelLabel} ・ ${langLabel}` : ""}
        </span>
        {live.file && (
          <button
            type="button"
            className="flex min-w-0 items-center gap-1 truncate hover:text-fg"
            onClick={() => RevealFile().catch((e) => toast.error(errorMessage(e)))}
            title={live.file}
          >
            <FolderOpenIcon className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="truncate">自動保存: {live.file.split("/").pop()}</span>
          </button>
        )}
        <div className="ml-auto flex items-center gap-1.5">
          <Button
            disabled={!hasSegments}
            onClick={() =>
              CopyTranscript()
                .then(() => toast.success("全文をコピーしました"))
                .catch((e) => toast.error(errorMessage(e)))
            }
          >
            <CopyIcon className="size-3.5" aria-hidden="true" />
            コピー
          </Button>
          <Button disabled={!hasSegments} onClick={() => onExport("md")}>
            <DownloadIcon className="size-3.5" aria-hidden="true" />
            Markdown
          </Button>
          <Button disabled={!hasSegments} onClick={() => onExport("txt")}>
            テキスト
          </Button>
          <Button disabled={!hasSegments} onClick={() => onExport("srt")}>
            字幕(SRT)
          </Button>
        </div>
      </footer>

      <Dialog open={confirmDiscard !== null} onOpenChange={(o) => !o && setConfirmDiscard(null)}>
        <DialogBackdrop />
        <DialogContent>
          <div className="flex flex-col gap-1">
            <DialogTitle>再送していない区間があります</DialogTitle>
            <DialogDescription>
              文字起こしに失敗した区間が {confirmDiscard} 件あります。次の録音を始めると、これらの音声は再送できなくなります。
            </DialogDescription>
          </div>
          <div className="flex justify-end gap-2">
            <DialogClose>再送に戻る</DialogClose>
            <Button data-variant="solid" onClick={() => onStart(confirmDiscard ?? 0)}>
              破棄して開始
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      {settings && (
        <SettingsDialog
          open={settingsOpen}
          onOpenChange={setSettingsOpen}
          settings={settings}
          onSettingsChange={setSettings}
          locked={busy}
        />
      )}

      <ToastRegion side="bottom" align="end">
        {() => (
          <Toast>
            <div className="flex min-w-0 flex-col gap-0.5">
              <ToastTitle />
              <ToastDescription className="break-all text-xs" />
            </div>
            <ToastClose aria-label="閉じる" />
          </Toast>
        )}
      </ToastRegion>
    </div>
  )
}

function StatusBadge({ state, backlog }: { state: string; backlog: number }) {
  if (state === "recording") {
    return (
      <span className="flex items-center gap-1.5 font-medium text-rec">
        <span className="rec-dot size-2 rounded-full bg-rec" aria-hidden="true" />
        録音中{backlog > 0 && <span className="font-normal text-muted-fg">(送信待ち {backlog})</span>}
      </span>
    )
  }
  if (state === "starting") {
    return <span className="text-muted-fg">マイクを準備中…</span>
  }
  if (state === "finishing") {
    return <span className="text-muted-fg">仕上げ中…(残り {backlog})</span>
  }
  return <span className="text-muted-fg">停止中</span>
}
