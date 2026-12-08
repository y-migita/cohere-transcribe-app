import { useCallback, useEffect, useState } from "react"
import { toast } from "@ui-sdk/react/toast"
import { CancelDownload, DeleteModel, DownloadModel, ListModels } from "../../wailsjs/go/main/App"
import type { main } from "../../wailsjs/go/models"
import { EventsOn } from "../../wailsjs/runtime/runtime"
import { errorMessage } from "../lib/format"

export type ModelStatus = main.ModelStatus

// useModels は選べるモデルと、ダウンロードの進み具合を持ちます。
// 進み具合は Go から "models:progress" で 1 件ずつ届く
export function useModels() {
  const [models, setModels] = useState<ModelStatus[]>([])

  const reload = useCallback(() => {
    ListModels()
      .then((list) => setModels(list ?? []))
      .catch((e) => toast.error("モデルの一覧を読めませんでした", { description: errorMessage(e) }))
  }, [])

  useEffect(() => {
    reload()
    return EventsOn("models:progress", (st: ModelStatus) => {
      setModels((prev) => prev.map((m) => (m.id === st.id ? st : m)))
      if (st.error) toast.error(`${st.name} をダウンロードできませんでした`, { description: st.error })
      else if (st.installed && !st.downloading) toast.success(`${st.name} をダウンロードしました`)
    })
  }, [reload])

  const download = useCallback((id: string) => {
    DownloadModel(id).catch((e) => toast.error("ダウンロードを始められませんでした", { description: errorMessage(e) }))
  }, [])
  const cancel = useCallback((id: string) => {
    CancelDownload(id).catch((e) => toast.error(errorMessage(e)))
  }, [])
  const remove = useCallback(
    (id: string) => {
      DeleteModel(id)
        .then(reload)
        .catch((e) => toast.error("削除できませんでした", { description: errorMessage(e) }))
    },
    [reload]
  )

  return { models, reload, download, cancel, remove }
}

export function findModel(models: ModelStatus[], id: string | undefined) {
  return models.find((m) => m.id === id)
}
