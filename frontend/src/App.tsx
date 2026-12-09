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
import { Toolbar, ToolbarButton } from "@ui-sdk/react/toolbar"
import { Tooltip, TooltipContent, TooltipTrigger } from "@ui-sdk/react/tooltip"
import { CopyIcon, DownloadIcon, FileAudioIcon, FolderOpenIcon, MicIcon, SettingsIcon, SquareIcon } from "lucide-react"
import { CopyTranscript, EditSegment, Export, GetSettings, RevealFile } from "../wailsjs/go/main/App"
import type { main } from "../wailsjs/go/models"
import { LevelMeter } from "./components/LevelMeter"
import { ModelBanner } from "./components/ModelBanner"
import { SettingsDialog } from "./components/SettingsDialog"
import { PlayerBar } from "./components/PlayerBar"
import { TranscriptView } from "./components/TranscriptView"
import { useAudioPlayer } from "./hooks/useAudioPlayer"
import { useLive } from "./hooks/useLive"
import { findModel, useModels } from "./hooks/useModels"
import { LANGUAGES } from "./lib/constants"
import { errorMessage, formatDuration } from "./lib/format"

export function App() {
  const live = useLive()
  const player = useAudioPlayer(live.audioUrl)
  const models = useModels()
  const [settings, setSettings] = useState<main.SettingsView | null>(null)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [title, setTitle] = useState("")
  // 確認ダイアログで見せている失敗区間の件数と、確かめたあとにすること。開いたあとに増えても、見せた件数だけを渡す。
  // 閉じるアニメーションの間も文言が変わらないよう、中身と開いているかを分けて持つ
  const [confirmDiscard, setConfirmDiscard] = useState<{ count: number; action: Action }>({ count: 0, action: "start" })
  const [confirmOpen, setConfirmOpen] = useState(false)
  const discardWords = DISCARD_WORDS[confirmDiscard.action]
  // 開始を Go に頼んで、まだ答えが来ていないもの(取り込みは変換に数秒〜数十秒かかる)
  const [beginning, setBeginning] = useState<Action | null>(null)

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
  const busy = live.state !== "idle" || beginning !== null
  const hasSegments = live.segments.length > 0
  const failedCount = live.segments.filter((s) => s.status === "failed").length
  // 録音中は区間の知らせしか届かないので、送信待ちの数は区間からも数える
  const pendingCount = live.segments.filter((s) => s.status === "pending").length

  // 選んでいるモデルがまだダウンロードされていなければ、録音も取り込みもできない
  // (一覧を読めるまでは分からないので止めない。そのときは Go が断る)
  const model = findModel(models.models, settings?.model)
  const modelMissing = model !== undefined && !model.installed

  // discardFailed は、確認ダイアログで破棄してよいと確かめた失敗区間の件数
  const onBegin = async (action: Action, discardFailed = 0) => {
    // 次の録音を始めると、失敗した区間の音声は再送できなくなる
    if (failedCount > discardFailed) {
      setConfirmDiscard({ count: failedCount, action })
      setConfirmOpen(true)
      return
    }
    setConfirmOpen(false)
    setBeginning(action)
    try {
      if (action === "import") await live.importAudio(discardFailed)
      else await live.start(title, discardFailed)
    } catch (e) {
      const what = action === "import" ? "音声ファイルを取り込めませんでした" : "録音を開始できませんでした"
      toast.error(what, { description: errorMessage(e) })
    } finally {
      setBeginning(null)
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

  const modelLabel = model?.name ?? settings?.model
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
          <StatusBadge
            state={beginning === "import" && live.state === "idle" ? "converting" : live.state}
            backlog={Math.max(live.backlog, pendingCount)}
            importProgress={importProgress(live.imported, live.segments)}
          />
          {live.state !== "idle" && live.state !== "starting" && live.imported === 0 && (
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
            <>
              <Button
                aria-label="音声ファイルを取り込む"
                title="録音済みの音声ファイル(m4a・mp3・wav など)を文字起こし"
                onClick={() => onBegin("import")}
                disabled={busy || modelMissing}
              >
                <FileAudioIcon className="size-4" aria-hidden="true" />
                {/* 文字を span に入れる(アイコンだけの子だと、UI SDK がアイコンボタンの大きさにする) */}
                <span>取り込む</span>
              </Button>
              <Button data-variant="solid" onClick={() => onBegin("start")} disabled={busy || modelMissing}>
                <MicIcon className="size-4" aria-hidden="true" />
                録音開始
              </Button>
            </>
          )}
          <Tooltip>
            <TooltipTrigger render={<Button aria-label="設定" onClick={openSettings} />}>
              <SettingsIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent>設定</TooltipContent>
          </Tooltip>
        </div>
      </header>

      {settings && (
        <ModelBanner
          models={models.models}
          model={settings.model}
          diarizer={settings.diarize ? settings.diarizer : ""}
          download={models.download}
          cancel={models.cancel}
        />
      )}

      <TranscriptView
        segments={live.segments}
        recording={recording}
        speaking={live.level.Speaking}
        playback={player.ready ? { time: player.time, active: player.playing || player.time > 0, seek: (t) => player.seek(t, true) } : undefined}
        onEdit={
          live.editable
            ? async (seq, edit) => {
                await EditSegment(seq, edit)
              }
            : undefined
        }
      />

      {live.audioUrl && <PlayerBar player={player} />}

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
          {/* 書き出しは形式違いの同じ操作なので、見出しを付けて 1 つの箱にまとめる */}
          <span id="export-label" className="ml-2 flex items-center gap-1 text-muted-fg">
            <DownloadIcon className="size-3.5" aria-hidden="true" />
            書き出し
          </span>
          <Toolbar aria-labelledby="export-label">
            <ToolbarButton disabled={!hasSegments} onClick={() => onExport("md")}>
              Markdown
            </ToolbarButton>
            <ToolbarButton disabled={!hasSegments} onClick={() => onExport("txt")}>
              テキスト
            </ToolbarButton>
            <ToolbarButton disabled={!hasSegments} onClick={() => onExport("srt")}>
              字幕(SRT)
            </ToolbarButton>
          </Toolbar>
        </div>
      </footer>

      <Dialog open={confirmOpen} onOpenChange={(o) => !o && setConfirmOpen(false)}>
        <DialogBackdrop />
        <DialogContent>
          <div className="flex flex-col gap-1">
            <DialogTitle>{discardWords.title}</DialogTitle>
            <DialogDescription>
              {`文字起こしに失敗した音声が ${confirmDiscard.count} 件残っています。${discardWords.next}と、これらは復元・再実行できなくなります。`}
            </DialogDescription>
          </div>
          <div className="flex justify-end gap-2">
            <DialogClose>戻る</DialogClose>
            <Button
              data-variant="solid"
              onClick={() => onBegin(confirmDiscard.action, confirmDiscard.count)}
            >
              {discardWords.button}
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
          models={models.models}
          download={models.download}
          cancel={models.cancel}
          remove={models.remove}
        />
      )}

      <ToastRegion side="bottom" align="end">
        {() => (
          // UI SDK のトーストは折り返す flex なので、文が長いと閉じるボタンが次の行の左に落ちる。折り返さず右上に置く
          <Toast className="flex-nowrap items-start">
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <ToastTitle />
              <ToastDescription className="break-all text-xs" />
            </div>
            <ToastClose aria-label="閉じる" className="-my-1 -mr-1" />
          </Toast>
        )}
      </ToastRegion>
    </div>
  )
}

type Action = "start" | "import"

// 失敗した音声を破棄してよいか確かめるダイアログの、録音と取り込みで変わる言葉
const DISCARD_WORDS: Record<Action, { title: string; next: string; button: string }> = {
  start: { title: "失敗した音声を破棄して録音しますか?", next: "新しい録音を始める", button: "破棄して録音" },
  import: { title: "失敗した音声を破棄して取り込みますか?", next: "新しい音声ファイルを取り込む", button: "破棄して取り込む" },
}

// importProgress は音声ファイルの取り込みがどこまで進んだか(0〜100)。マイクの録音なら null
function importProgress(imported: number, segments: { end: number }[]) {
  if (imported <= 0) return null
  const done = segments.reduce((max, s) => Math.max(max, s.end), 0)
  return Math.min(100, Math.round((done / imported) * 100))
}

function StatusBadge({ state, backlog, importProgress }: { state: string; backlog: number; importProgress: number | null }) {
  if (state === "recording" && importProgress !== null) {
    return <span className="font-medium tabular-nums">取り込み中 {importProgress}%</span>
  }
  if (state === "recording") {
    return (
      <span className="flex items-center gap-1.5 font-medium text-rec">
        <span className="rec-dot size-2 rounded-full bg-rec" aria-hidden="true" />
        録音中{backlog > 0 && <span className="font-normal text-muted-fg">(送信待ち {backlog})</span>}
      </span>
    )
  }
  if (state === "converting") {
    return <span className="text-muted-fg">音声ファイルを読み込み中…</span>
  }
  if (state === "starting") {
    return <span className="text-muted-fg">{importProgress !== null ? "音声ファイルを読み込み中…" : "マイクを準備中…"}</span>
  }
  if (state === "finishing") {
    return <span className="text-muted-fg">仕上げ中…(残り {backlog})</span>
  }
  if (state === "speakers") {
    return <span className="text-muted-fg">話者を分けています…</span>
  }
  return <span className="text-muted-fg">停止中</span>
}
