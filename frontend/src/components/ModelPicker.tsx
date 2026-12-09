import { Button } from "@ui-sdk/react/button"
import { Progress, ProgressIndicator, ProgressTrack } from "@ui-sdk/react/progress"
import { Radio, RadioGroup, RadioIndicator } from "@ui-sdk/react/radio"
import { CheckIcon, DownloadIcon, TrashIcon, XIcon } from "lucide-react"
import { BrowserOpenURL } from "../../wailsjs/runtime/runtime"
import type { ModelStatus } from "../hooks/useModels"
import { formatBytes } from "../lib/format"

type Actions = {
  download: (id: string) => void
  cancel: (id: string) => void
  remove: (id: string) => void
}

type Props = Actions & {
  label: string
  name: string
  models: ModelStatus[]
  value: string
  onChange: (id: string) => void
  disabled?: boolean
  // locked のときはモデルを消せない(録音や文字起こしの途中)
  locked?: boolean
}

// ModelPicker はモデルを 1 つ選ぶラジオと、それぞれのダウンロード・削除のボタンです
export function ModelPicker({ label, name, models, value, onChange, disabled, locked, ...actions }: Props) {
  return (
    <div className="flex flex-col gap-2">
      <span id={`${name}-label`} className="text-sm font-medium">
        {label}
      </span>
      <RadioGroup
        aria-labelledby={`${name}-label`}
        name={name}
        value={value}
        onValueChange={(v) => v && onChange(v)}
        disabled={disabled}
      >
        {models.map((m) => (
          <ModelRow key={m.id} model={m} name={name} checked={m.id === value} disabled={disabled} locked={locked} {...actions} />
        ))}
      </RadioGroup>
    </div>
  )
}

function ModelRow({
  model: m,
  name,
  checked,
  disabled,
  locked,
  download,
  cancel,
  remove,
}: Actions & {
  model: ModelStatus
  name: string
  checked: boolean
  disabled?: boolean
  locked?: boolean
}) {
  const id = `${name}-${m.id}`
  return (
    <div
      className={`flex flex-col gap-2 rounded-lg border px-3 py-2.5 ${checked ? "border-fg/40 bg-muted/50" : "border-line"} ${disabled ? "opacity-50" : ""}`}
    >
      <div className="flex items-start gap-3">
        <Radio id={id} value={m.id} className="mt-0.5">
          <RadioIndicator />
        </Radio>
        <label htmlFor={id} className="flex min-w-0 flex-1 cursor-pointer flex-col gap-0.5">
          <span className="text-sm font-medium">{m.name}</span>
          <span className="text-xs text-muted-fg">
            {/* 中黒の前後に空白を入れず、ライセンス名は途中で折り返さない(1 行に収まりやすくする) */}
            {m.description}・{formatBytes(m.size)}・
            <a
              href={m.licenseUrl}
              onClick={(e) => {
                // Wails の画面の中では開かず、いつものブラウザで開く
                e.preventDefault()
                BrowserOpenURL(m.licenseUrl)
              }}
              className="whitespace-nowrap underline underline-offset-2 hover:text-fg"
            >
              {m.license}
            </a>
          </span>
        </label>
        <ModelAction model={m} locked={locked} download={download} cancel={cancel} remove={remove} />
      </div>
      {m.downloading && (
        <Progress value={m.size > 0 ? (m.done / m.size) * 100 : null} aria-label={`${m.name} のダウンロード`}>
          <ProgressTrack className="h-1.5 overflow-hidden rounded-full bg-muted">
            <ProgressIndicator className="block h-full rounded-full bg-fg/70 transition-[width]" />
          </ProgressTrack>
        </Progress>
      )}
      {m.error && !m.downloading && <span className="text-xs text-[var(--ui-destructive)]">{m.error}</span>}
      {m.downloading && (
        <span className="text-xs tabular-nums text-muted-fg">
          {formatBytes(m.done)} / {formatBytes(m.size)}
        </span>
      )}
    </div>
  )
}

function ModelAction({ model: m, locked, download, cancel, remove }: Actions & { model: ModelStatus; locked?: boolean }) {
  if (m.downloading) {
    return (
      <Button aria-label={`${m.name} のダウンロードを止める`} onClick={() => cancel(m.id)}>
        <XIcon className="size-3.5" aria-hidden="true" />
        {/* 文字を span に入れる(アイコンだけの子だと、UI SDK がアイコンボタンの大きさにする) */}
        <span>止める</span>
      </Button>
    )
  }
  if (m.installed) {
    return (
      <div className="flex items-center gap-1">
        <span className="flex items-center gap-1 text-xs text-muted-fg">
          <CheckIcon className="size-3.5" aria-hidden="true" />
          ダウンロード済み
        </span>
        <Button aria-label={`${m.name} を削除`} disabled={locked} onClick={() => remove(m.id)}>
          <TrashIcon className="size-3.5" aria-hidden="true" />
        </Button>
      </div>
    )
  }
  // 途中まであれば続きから
  return (
    <Button aria-label={`${m.name} をダウンロード`} onClick={() => download(m.id)}>
      <DownloadIcon className="size-3.5" aria-hidden="true" />
      <span>{m.done > 0 ? "続きから" : "ダウンロード"}</span>
    </Button>
  )
}
