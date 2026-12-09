import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { GetStatus, ImportAudio, Start, Stop } from "../../wailsjs/go/main/App"
import type { live, main } from "../../wailsjs/go/models"
import { EventsOn } from "../../wailsjs/runtime/runtime"
import { toast } from "@ui-sdk/react/toast"

// 状態を読めなかったことは、Go のエラー番号とは別に知らせる
function reportFetchError(e: unknown) {
  toast.error("録音の状態を読めませんでした", { description: e instanceof Error ? e.message : String(e) })
}

// speakers は文字起こしを終えて、録音全体の話者を分けているところ
export type LiveState = "idle" | "starting" | "recording" | "finishing" | "speakers"

export type Level = { RMS: number; DBFS: number; Speaking: boolean }

export type Segment = live.Segment & { rec?: number }

type StatusEvent = Omit<
  main.Status,
  "segments" | "convertValues" | "rec" | "rev" | "errorId" | "imported" | "speakers" | "audio" | "editable"
> & {
  audio?: string
  editable?: boolean
  imported?: number
  speakers?: number
  rec?: number
  rev?: number
  errorId?: number
}

// audioURL は録音の音声を Go のアセットサーバーから読む URL(app_audio.go の audioPath)
export function audioURL(rec: number) {
  return `/recording-audio?rec=${rec}`
}

// newer は、同じ区間の知らせが入れ替わって届いても、古いほうで上書きしないための比較
function newer(next: { rev?: number }, prev?: { rev?: number }) {
  return !prev || (next.rev ?? 0) >= (prev.rev ?? 0)
}

export function useLive() {
  const [state, setState] = useState<LiveState>("idle")
  const [backlog, setBacklog] = useState(0)
  const [file, setFile] = useState("")
  const [startedAt, setStartedAt] = useState<Date | null>(null)
  const [lastError, setLastError] = useState("")
  const [errorId, setErrorId] = useState(0)
  const [imported, setImported] = useState(0) // 取り込んだ音声ファイルの長さ(秒)。マイクなら 0
  const [speakers, setSpeakers] = useState(0) // 分けた話者の人数
  const [audioUrl, setAudioUrl] = useState("") // 保存した録音の音声の URL(まだなら空)
  const [editable, setEditable] = useState(false) // 区間を直せる(録音・文字起こし・話者分離を終えた)
  const [segments, setSegments] = useState<Map<number, Segment>>(new Map())
  const [level, setLevel] = useState<Level>({ RMS: 0, DBFS: -120, Speaking: false })
  const [now, setNow] = useState(() => Date.now())
  // 画面に出している録音の番号と、最後に反映した状態の通し番号
  const recRef = useRef<number | undefined>(undefined)
  const revRef = useRef(0)
  // 区間をまとめて読み込めた録音(GetStatus / Start の答え)。まだなら読み直す
  const loadedRef = useRef<number | undefined>(undefined)
  // 知らせた Go のエラー番号。知らせは描画を待たずにすぐ出す(続けて・逆順に届いても取りこぼさない)
  const toastedRef = useRef(new Set<number>())
  const fetchingRec = useRef<number | undefined>(undefined) // 区間を読み直している録音

  // resetRec は表示する録音を切り替え、区間を空にする(まとめて読み直すまで「未読み込み」)
  const resetRec = useCallback((rec: number) => {
    recRef.current = rec
    loadedRef.current = undefined
    setSegments(new Map())
  }, [])

  const applyRef = useRef<(s: StatusEvent, segs?: Segment[]) => void>(() => {})
  // fetchSnapshot はこの録音の区間と状態をまとめて読み直す(同じ録音は 1 本だけ)
  const fetchSnapshot = useCallback((rec: number) => {
    if (loadedRef.current === rec || fetchingRec.current === rec) return
    fetchingRec.current = rec
    GetStatus()
      .then((n) => applyRef.current(n, n.segments ?? []))
      .catch(reportFetchError)
      .finally(() => {
        if (fetchingRec.current === rec) fetchingRec.current = undefined
      })
  }, [])

  const mergeSegments = useCallback((list: Segment[]) => {
    setSegments((prev) => {
      const next = new Map(prev)
      for (const seg of list) if (newer(seg, prev.get(seg.seq))) next.set(seg.seq, seg)
      return next
    })
  }, [])

  // 区間の知らせ: 新しい録音のものなら切り替え、前の録音のものは捨てる
  const applySegment = useCallback(
    (seg: Segment) => {
      if (seg.rec !== undefined && seg.rec !== recRef.current) {
        if (recRef.current !== undefined && seg.rec < recRef.current) return
        resetRec(seg.rec)
      }
      mergeSegments([seg])
      // 区間しか届かない間(録音中)も、まとめて読めていなければ読み直す(状態や前の区間を戻す)
      if (seg.rec !== undefined) fetchSnapshot(seg.rec)
    },
    [resetRec, mergeSegments, fetchSnapshot]
  )

  const applyStatus = useCallback(
    (s: StatusEvent, segs?: Segment[]) => {
      // 別々に送られた知らせは入れ替わって届くことがある。今より古い状態は捨てる
      // (区間はそれぞれの rev で比べるので、同じ録音のものなら取り込む)
      // エラーは状態の新旧と別に、まだ知らせていない番号なら知らせる(逆順に届いても取りこぼさない)
      const id = s.errorId ?? 0
      // 本文が空の知らせ(次の録音の準備で本文だけ消えたもの)では、番号を知らせ済みにしない
      if (id > 0 && s.error && !toastedRef.current.has(id)) {
        toastedRef.current.add(id)
        toast.error("録音でエラーが起きました", { description: s.error })
      }
      if (s.rev !== undefined && s.rev < revRef.current) {
        if (segs && s.rec === recRef.current) {
          mergeSegments(segs)
          loadedRef.current = s.rec
        }
        return
      }
      if (s.rev !== undefined) revRef.current = s.rev
      if (s.rec !== undefined && s.rec !== recRef.current) {
        // 録音が変わった(開始に失敗して前の録音に戻ったときは番号が小さくなる)
        resetRec(s.rec)
      }
      if (segs) {
        mergeSegments(segs)
        loadedRef.current = s.rec
      } else if (s.rec !== undefined) {
        // この録音の区間をまだまとめて読んでいなければ読む(起動時の読み込みに失敗した・録音が戻ったなど)
        fetchSnapshot(s.rec)
      }
      setState((s.state as LiveState) || "idle")
      setBacklog(s.backlog)
      setFile(s.file)
      setLastError(s.error)
      setErrorId(s.errorId ?? 0)
      setImported(s.imported ?? 0)
      setSpeakers(s.speakers ?? 0)
      setAudioUrl(s.audio && s.rec !== undefined ? audioURL(s.rec) : "")
      setEditable(s.editable ?? false)
      setStartedAt(s.startedAt ? new Date(s.startedAt) : null)
      if (s.state !== "recording") setLevel({ RMS: 0, DBFS: -120, Speaking: false })
    },
    [resetRec, mergeSegments, fetchSnapshot]
  )
  applyRef.current = applyStatus

  useEffect(() => {
    GetStatus()
      .then((s) => applyStatus(s, s.segments ?? []))
      .catch(reportFetchError)
    const offs = [
      EventsOn("live:segment", applySegment),
      EventsOn("live:state", (s: StatusEvent) => applyStatus(s)),
      EventsOn("live:level", (l: Level) => setLevel(l)),
    ]
    return () => offs.forEach((off) => off())
  }, [applyStatus, applySegment])

  const recording = state === "recording"
  const tick = useRef<number | undefined>(undefined)
  useEffect(() => {
    if (!recording) return
    tick.current = window.setInterval(() => setNow(Date.now()), 500)
    return () => window.clearInterval(tick.current)
  }, [recording])

  // begin は録音の開始と音声ファイルの取り込みの共通部分
  const begin = useCallback(
    async (call: () => Promise<main.Status>) => {
      let s: main.Status
      try {
        s = await call()
      } catch (e) {
        // 断られたときは、区間を読めていなければ読み直す(再送できる区間を画面に戻す)
        GetStatus()
          .then((n) => applyRef.current(n, n.segments ?? []))
          .catch(reportFetchError)
        throw e
      }
      applyStatus(s, s.segments ?? [])
      setNow(Date.now())
    },
    [applyStatus]
  )

  // discardFailed は、前の録音の失敗した区間のうち、破棄してよいと確かめた件数
  const start = useCallback(
    (title: string, discardFailed = 0) => begin(() => Start(title, discardFailed)),
    [begin]
  )
  // importAudio はファイルを選ぶダイアログを出して、選んだ音声を文字起こしする(選ばなければ何もしない)
  const importAudio = useCallback(
    (discardFailed = 0) => begin(() => ImportAudio(discardFailed)),
    [begin]
  )

  const sorted = useMemo(
    () => [...segments.values()].sort((a, b) => a.seq - b.seq),
    [segments]
  )

  const elapsed = startedAt && state !== "idle" ? Math.max(0, now - startedAt.getTime()) / 1000 : 0

  return {
    state,
    backlog,
    file,
    startedAt,
    lastError,
    errorId,
    segments: sorted,
    level,
    elapsed,
    imported,
    speakers,
    audioUrl,
    editable,
    start,
    importAudio,
    stop: Stop,
  }
}
