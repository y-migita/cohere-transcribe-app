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
import { Field, FieldLabel } from "@ui-sdk/react/field"
import { Input } from "@ui-sdk/react/input"
import {
  NumberInput,
  NumberInputControl,
  NumberInputDecrement,
  NumberInputGroup,
  NumberInputIncrement,
} from "@ui-sdk/react/number-input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "@ui-sdk/react/select"
import { Separator } from "@ui-sdk/react/separator"
import { Switch, SwitchThumb } from "@ui-sdk/react/switch"
import { toast } from "@ui-sdk/react/toast"
import { XIcon } from "lucide-react"
import { ChooseSaveDir, ListDevices, UpdateSettings } from "../../wailsjs/go/main/App"
import type { main, mic } from "../../wailsjs/go/models"
import type { ModelStatus } from "../hooks/useModels"
import { useScrollFade } from "../hooks/useScrollFade"
import { DEFAULT_DEVICE, LANGUAGES } from "../lib/constants"
import { errorMessage } from "../lib/format"
import { ModelPicker } from "./ModelPicker"

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  settings: main.SettingsView
  onSettingsChange: (s: main.SettingsView) => void
  locked: boolean
  models: ModelStatus[]
  download: (id: string) => void
  cancel: (id: string) => void
  remove: (id: string) => void
}

export function SettingsDialog(props: Props) {
  const { open, onOpenChange, settings, onSettingsChange, locked, models } = props
  const actions = { download: props.download, cancel: props.cancel, remove: props.remove }
  const [devices, setDevices] = useState<mic.Device[]>([])
  const [draft, setDraft] = useState(settings)
  const scrollRef = useScrollFade<HTMLDivElement>()

  // 開いたときだけ下書きを作り直す(開いている間に settings が変わっても、編集中の値は消さない)
  useEffect(() => {
    if (!open) return
    setDraft(settings)
    ListDevices()
      .then(setDevices)
      .catch((e) => toast.error("入力デバイスを取得できませんでした", { description: errorMessage(e) }))
  }, [open]) // eslint-disable-line react-hooks/exhaustive-deps

  const save = async () => {
    try {
      onSettingsChange(
        await UpdateSettings({
          model: draft.model,
          diarize: draft.diarize,
          diarizer: draft.diarizer,
          language: draft.language,
          deviceId: draft.deviceId,
          saveDir: draft.saveDir,
          minSeconds: draft.minSeconds,
          maxSeconds: draft.maxSeconds,
        })
      )
      toast.success("設定を保存しました")
      onOpenChange(false)
    } catch (e) {
      toast.error("設定を保存できませんでした", { description: errorMessage(e) })
    }
  }

  const chooseDir = async () => {
    try {
      const dir = await ChooseSaveDir()
      if (dir) setDraft((d) => ({ ...d, saveDir: dir }))
    } catch (e) {
      toast.error("保存先を選べませんでした", { description: errorMessage(e) })
    }
  }

  const transcribers = models.filter((m) => m.kind === "transcribe")
  const diarizers = models.filter((m) => m.kind === "diarize")

  return (
    <Dialog open={open} onOpenChange={(o) => onOpenChange(o)}>
      <DialogBackdrop />
      <DialogContent>
        <div className="flex flex-col gap-1">
          <DialogTitle>設定</DialogTitle>
          <DialogDescription>
            {locked
              ? "録音中の変更は、次の録音から反映されます。"
              : "文字起こしと話者分離はこの Mac 内で完結し、音声は外部に送信されません。通信はモデルのダウンロード時のみ行います。"}
          </DialogDescription>
        </div>

        {/* ダイアログの左右の余白まで広げ、スクロールバーがカードの枠に重ならないようにする */}
        <div ref={scrollRef} className="scroll-fade -mx-6 flex max-h-[65vh] flex-col gap-5 overflow-y-auto px-6 py-1">
          <ModelPicker
            label="文字起こしのモデル"
            name="model"
            models={transcribers}
            value={draft.model}
            onChange={(id) => setDraft((d) => ({ ...d, model: id }))}
            locked={locked}
            {...actions}
          />

          <div className="flex flex-col gap-1.5">
            <Select
              value={draft.language}
              onValueChange={(v: string | null) => v && setDraft((d) => ({ ...d, language: v }))}
            >
              <SelectLabel>言語</SelectLabel>
              <SelectTrigger className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {LANGUAGES.map((l) => (
                  <SelectItem key={l.value} value={l.value}>
                    {l.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <p className="text-xs text-muted-fg">話したとおりにそのまま文字起こしします。</p>
          </div>

          <Separator className="shrink-0" />

          <div className="flex flex-col gap-3">
            <div className="flex items-center justify-between gap-4">
              <span className="flex flex-col gap-0.5">
                <span className="text-sm font-medium">話者を分ける</span>
                <span className="text-xs text-muted-fg">
                  録音終了後、全体をもとに「話者1」「話者2」…と自動で振り分けます。
                </span>
              </span>
              <Switch
                aria-label="話者を分ける"
                checked={draft.diarize}
                onCheckedChange={(v: boolean | "indeterminate") => setDraft((d) => ({ ...d, diarize: v === true }))}
              >
                <SwitchThumb />
              </Switch>
            </div>
            <ModelPicker
              label="話者分離のモデル"
              name="diarizer"
              models={diarizers}
              value={draft.diarizer}
              onChange={(id) => setDraft((d) => ({ ...d, diarizer: id }))}
              disabled={!draft.diarize}
              locked={locked}
              {...actions}
            />
          </div>

          <Separator className="shrink-0" />

          <div className="flex flex-col gap-1.5">
          <Select
            value={draft.deviceId || DEFAULT_DEVICE}
            onValueChange={(v: string | null) =>
              setDraft((d) => ({ ...d, deviceId: !v || v === DEFAULT_DEVICE ? "" : v }))
            }
          >
            <SelectLabel>入力デバイス</SelectLabel>
            <SelectTrigger className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={DEFAULT_DEVICE}>システムのデフォルト</SelectItem>
              {devices.map((d) => (
                <SelectItem key={d.id} value={d.id}>
                  {d.name}
                  {d.isDefault ? "(デフォルト)" : ""}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <p className="text-xs text-muted-fg">
            オンライン会議の相手の声も拾うには、BlackHole などの仮想デバイスとマイクをまとめた「機器セット」(Audio MIDI 設定で作成)を選びます。
          </p>
          </div>

          <div className="grid grid-cols-2 gap-4">
            <SecondsField
              label="区切りの最短(秒)"
              value={draft.minSeconds}
              min={3}
              max={60}
              onChange={(v) => setDraft((d) => ({ ...d, minSeconds: v }))}
            />
            <SecondsField
              label="区切りの最長(秒)"
              value={draft.maxSeconds}
              min={8}
              max={120}
              onChange={(v) => setDraft((d) => ({ ...d, maxSeconds: v }))}
            />
          </div>
          <p className="-mt-3 text-xs text-muted-fg">
            最短を過ぎたあとの「間」で区切って送ります。長くすると前後の文脈が増えて精度は上がりやすく、表示は遅れます。
          </p>

          <Field>
            <FieldLabel>自動保存の場所</FieldLabel>
            <div className="flex gap-2">
              <Input className="flex-1" value={draft.saveDir} readOnly />
              <Button onClick={chooseDir}>変更…</Button>
            </div>
          </Field>
        </div>

        <div className="flex justify-end gap-2 pt-2">
          <DialogClose>キャンセル</DialogClose>
          <Button data-variant="solid" onClick={save}>
            保存
          </Button>
        </div>
        <DialogClose aria-label="閉じる" className="absolute right-3 top-3">
          <XIcon aria-hidden="true" />
        </DialogClose>
      </DialogContent>
    </Dialog>
  )
}

function SecondsField(props: {
  label: string
  value: number
  min: number
  max: number
  onChange: (v: number) => void
}) {
  return (
    <Field>
      <FieldLabel>{props.label}</FieldLabel>
      <NumberInput
        value={props.value}
        min={props.min}
        max={props.max}
        step={1}
        onValueChange={(v: number | null) => v != null && props.onChange(v)}
      >
        <NumberInputGroup>
          <NumberInputDecrement aria-label="減らす" />
          <NumberInputControl />
          <NumberInputIncrement aria-label="増やす" />
        </NumberInputGroup>
      </NumberInput>
    </Field>
  )
}
