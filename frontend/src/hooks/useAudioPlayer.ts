import { useCallback, useEffect, useRef, useState } from "react"
import { errorMessage } from "../lib/format"

export const PLAYBACK_RATES = [0.75, 1, 1.25, 1.5, 2] as const

// useAudioPlayer は録音の音声を読み込んで再生します。src は Go のアセットサーバーの URL。
// 音声は丸ごと読んで Blob の URL で再生する(Wails の独自スキームでは途中からの読み込みに頼れないため。
// 1 時間で約 12 MB)。返す audioProps を <audio> に渡します。
export function useAudioPlayer(src: string) {
  const audioRef = useRef<HTMLAudioElement | null>(null)
  const [url, setUrl] = useState("")
  const [error, setError] = useState("")
  const [playing, setPlaying] = useState(false)
  const [time, setTime] = useState(0)
  const [duration, setDuration] = useState(0)
  const [rate, setRateState] = useState(1)

  useEffect(() => {
    setUrl("")
    setError("")
    setPlaying(false)
    setTime(0)
    setDuration(0)
    if (!src) return
    const ctrl = new AbortController()
    let objectUrl = ""
    fetch(src, { signal: ctrl.signal })
      .then((r) => {
        if (!r.ok) throw new Error(`音声を読み込めませんでした(${r.status})`)
        return r.blob()
      })
      .then((b) => {
        if (ctrl.signal.aborted) return
        objectUrl = URL.createObjectURL(b)
        setUrl(objectUrl)
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) setError(errorMessage(e))
      })
    return () => {
      ctrl.abort()
      if (objectUrl) URL.revokeObjectURL(objectUrl)
    }
  }, [src])

  // 読み込み直した音声にも、選んでいた速度を使う
  useEffect(() => {
    if (audioRef.current) audioRef.current.playbackRate = rate
  }, [url, rate])

  const play = useCallback(() => {
    const a = audioRef.current
    if (!a) return
    a.play()?.catch((e: unknown) => setError(errorMessage(e)))
  }, [])

  const pause = useCallback(() => audioRef.current?.pause(), [])

  const toggle = useCallback(() => {
    const a = audioRef.current
    if (!a) return
    if (a.paused) play()
    else a.pause()
  }, [play])

  // seek は t 秒へ移ります。andPlay なら、そこから再生します
  const seek = useCallback(
    (t: number, andPlay = false) => {
      const a = audioRef.current
      if (!a) return
      const end = Number.isFinite(a.duration) ? a.duration : Infinity
      a.currentTime = Math.min(Math.max(0, t), end)
      setTime(a.currentTime)
      if (andPlay) play()
    },
    [play]
  )

  const skip = useCallback((d: number) => seek((audioRef.current?.currentTime ?? 0) + d), [seek])

  const setRate = useCallback((r: number) => setRateState(r), [])

  const syncDuration = (e: React.SyntheticEvent<HTMLAudioElement>) => {
    const d = e.currentTarget.duration
    setDuration(Number.isFinite(d) ? d : 0)
  }

  const audioProps = {
    ref: audioRef,
    src: url || undefined,
    preload: "auto",
    onPlay: () => setPlaying(true),
    onPause: () => setPlaying(false),
    onEnded: () => setPlaying(false),
    onTimeUpdate: (e: React.SyntheticEvent<HTMLAudioElement>) => setTime(e.currentTarget.currentTime),
    onLoadedMetadata: syncDuration,
    onDurationChange: syncDuration,
    onError: () => setError("音声を再生できませんでした"),
  } as const

  return {
    ready: url !== "",
    loading: src !== "" && url === "" && error === "",
    error,
    playing,
    time,
    duration,
    rate,
    play,
    pause,
    toggle,
    seek,
    skip,
    setRate,
    audioProps,
  }
}

export type AudioPlayer = ReturnType<typeof useAudioPlayer>
