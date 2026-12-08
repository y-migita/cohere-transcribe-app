import { Button } from "@ui-sdk/react/button"
import { Progress, ProgressIndicator, ProgressTrack } from "@ui-sdk/react/progress"
import { DownloadIcon, XIcon } from "lucide-react"
import { findModel, type ModelStatus } from "../hooks/useModels"
import { formatBytes } from "../lib/format"

type Props = {
  models: ModelStatus[]
  model: string
  // 話者分離を使うときだけ、そのモデル(使わなければ空)
  diarizer: string
  download: (id: string) => void
  cancel: (id: string) => void
}

// ModelBanner は、使うモデルがまだダウンロードされていないときに画面の上に出す案内です
export function ModelBanner({ models, model, diarizer, download, cancel }: Props) {
  const missing = [findModel(models, model), findModel(models, diarizer)].filter(
    (m): m is ModelStatus => m !== undefined && !m.installed
  )
  if (missing.length === 0) return null
  const transcriberMissing = missing.some((m) => m.kind === "transcribe")

  return (
    <section
      aria-label="モデルのダウンロード"
      className="flex flex-col gap-2 border-b border-line bg-muted/60 px-4 py-3 text-sm"
    >
      <p>
        {transcriberMissing
          ? "最初に文字起こしのモデルをダウンロードしてください。ダウンロードのあとは、ネットにつながなくても使えます。"
          : "話者分離のモデルがまだありません。なくても文字起こしはできますが、話者は分けません(設定で話者分離をオフにすると、この案内は消えます)。"}
      </p>
      {missing.map((m) => (
        <div key={m.id} className="flex items-center gap-3">
          <span className="min-w-0 flex-1 truncate">
            {m.name}
            <span className="ml-2 text-xs tabular-nums text-muted-fg">
              {m.downloading ? `${formatBytes(m.done)} / ${formatBytes(m.size)}` : formatBytes(m.size)}
            </span>
          </span>
          {m.downloading && (
            <Progress
              className="w-40"
              value={m.size > 0 ? (m.done / m.size) * 100 : null}
              aria-label={`${m.name} のダウンロード`}
            >
              <ProgressTrack className="h-1.5 overflow-hidden rounded-full bg-bg">
                <ProgressIndicator className="block h-full rounded-full bg-fg/70 transition-[width]" />
              </ProgressTrack>
            </Progress>
          )}
          {m.downloading ? (
            <Button aria-label={`${m.name} のダウンロードを止める`} onClick={() => cancel(m.id)}>
              <XIcon className="size-3.5" aria-hidden="true" />
              <span>止める</span>
            </Button>
          ) : (
            <Button
              data-variant={m.kind === "transcribe" ? "solid" : undefined}
              aria-label={`${m.name} をダウンロード`}
              onClick={() => download(m.id)}
            >
              <DownloadIcon className="size-3.5" aria-hidden="true" />
              <span>{m.done > 0 ? "続きから" : "ダウンロード"}</span>
            </Button>
          )}
        </div>
      ))}
    </section>
  )
}
