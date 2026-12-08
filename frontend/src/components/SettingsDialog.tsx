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
import { Field, FieldDescription, FieldLabel } from "@ui-sdk/react/field"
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
import { toast } from "@ui-sdk/react/toast"
import { XIcon } from "lucide-react"
import { ChooseSaveDir, ListDevices, UpdateSettings } from "../../wailsjs/go/main/App"
import type { main, mic } from "../../wailsjs/go/models"
import { DEFAULT_DEVICE, LANGUAGES, MODELS, SERVER_COMMAND } from "../lib/constants"
import { errorMessage } from "../lib/format"

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  settings: main.SettingsView
  onSettingsChange: (s: main.SettingsView) => void
  locked: boolean
}

export function SettingsDialog({ open, onOpenChange, settings, onSettingsChange, locked }: Props) {
  const [devices, setDevices] = useState<mic.Device[]>([])
  const [draft, setDraft] = useState(settings)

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
          serverUrl: draft.serverUrl,
          model: draft.model,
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

  // 設定ファイルに書いた自前のモデル(変換したフォルダなど)も選べるようにしておく。
  // 保存済みの値から作るので、一覧のモデルを選んだあとでも元のモデルに戻せる
  const custom = [...new Set([settings.model, draft.model])].filter((v) => v && !MODELS.some((m) => m.value === v))
  const models = [...MODELS, ...custom.map((v) => ({ value: v, label: v }))]

  return (
    <Dialog open={open} onOpenChange={(o) => onOpenChange(o)}>
      <DialogBackdrop />
      <DialogContent>
        <div className="flex flex-col gap-1">
          <DialogTitle>設定</DialogTitle>
          <DialogDescription>
            {locked
              ? "録音中の変更は、次の録音から反映されます。"
              : "この Mac で動かす文字起こしサーバーと、文字起こしの設定です。音声は外に出ません。"}
          </DialogDescription>
        </div>

        <div className="flex max-h-[65vh] flex-col gap-5 overflow-y-auto py-1 pr-1">
          <Field>
            <FieldLabel>文字起こしサーバーの URL</FieldLabel>
            <Input
              value={draft.serverUrl}
              onValueChange={(v: string) => setDraft((d) => ({ ...d, serverUrl: v }))}
              placeholder="http://127.0.0.1:8000"
            />
            <FieldDescription>
              先にターミナルでサーバー(mlx-audio)を起動しておきます:
              <code className="mt-1 block select-all break-all rounded bg-muted px-2 py-1 font-mono text-[11px]">
                {SERVER_COMMAND}
              </code>
            </FieldDescription>
          </Field>

          <div className="grid grid-cols-2 gap-4">
            <div className="flex flex-col gap-1.5">
              <Select value={draft.model} onValueChange={(v: string | null) => v && setDraft((d) => ({ ...d, model: v }))}>
                <SelectLabel>モデル</SelectLabel>
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {models.map((m) => (
                    <SelectItem key={m.value} value={m.value}>
                      {m.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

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
            </div>
          </div>
          <p className="-mt-3 text-xs text-muted-fg">
            モデルは最初の文字起こしでダウンロードされるので、最初の 1 区間だけ時間がかかります。いつも話したとおりに書き起こします。
          </p>

          <hr className="border-line" />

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
