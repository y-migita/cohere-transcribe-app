// E2E 用の偽の文字起こしサーバー。アプリは e2e タグのビルドで、文字起こしをこのサーバーに送る
// (LIVE_TRANSCRIBE_ASR_URL。形は OpenAI 互換の /v1/audio/transcriptions)。
// 起動時に一時フォルダ(設定・モデル・音声・保存先)も用意する。
import { createHash } from "node:crypto"
import { mkdirSync, rmSync, writeFileSync } from "node:fs"
import { createServer } from "node:http"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

export const PORT = Number(process.env.FAKE_SERVER_PORT ?? 34156)
const root = join(dirname(fileURLToPath(import.meta.url)), ".tmp")

function wav(samples, rate = 16000) {
  const buf = Buffer.alloc(44 + samples.length * 2)
  buf.write("RIFF", 0)
  buf.writeUInt32LE(36 + samples.length * 2, 4)
  buf.write("WAVEfmt ", 8)
  buf.writeUInt32LE(16, 16)
  buf.writeUInt16LE(1, 20)
  buf.writeUInt16LE(1, 22)
  buf.writeUInt32LE(rate, 24)
  buf.writeUInt32LE(rate * 2, 28)
  buf.writeUInt16LE(2, 32)
  buf.writeUInt16LE(16, 34)
  buf.write("data", 36)
  buf.writeUInt32LE(samples.length * 2, 40)
  samples.forEach((v, i) => buf.writeInt16LE(v, 44 + i * 2))
  return buf
}

// 発話の代わりのトーンと無音: 0.5s 無音 / 9s / 1s 無音 / 9s / 1s 無音 / 4s → 3 区間になる。
// トーンには決まった乱数を混ぜ、どの位置の音声かを区間ごとに特定できるようにする
function fixtureAudio() {
  const out = []
  let seed = 12345
  const noise = () => ((seed = (seed * 1103515245 + 12345) % 2147483648) % 601) - 300
  const silence = (sec) => { for (let i = 0; i < sec * 16000; i++) out.push(0) }
  const tone = (sec) => {
    for (let i = 0; i < sec * 16000; i++) out.push(Math.round(4000 * Math.sin((2 * Math.PI * 220 * i) / 16000)) + noise())
  }
  silence(0.5); tone(9); silence(1); tone(9); silence(1); tone(4)
  return wav(out)
}

// アプリに流す音声の PCM(送られてきた区間が、その中のどこかを照合する)
const fixturePCM = fixtureAudio().subarray(44)

// fixtureOffset は区間の音声が、流した音声のどの位置(サンプル)から切り出したものかを返す。
// 流し終えたあとの無音は 0 で続く。見つからなければ -1
function fixtureOffset(data) {
  let first = 0
  while (first < data.length && data.readInt16LE(first) === 0) first += 2
  if (first >= data.length) return -1
  const probe = data.subarray(first, first + 3200)
  for (let at = fixturePCM.indexOf(probe); at >= 0; at = fixturePCM.indexOf(probe, at + 1)) {
    if ((at - first) % 2 || at < first) continue
    const off = at - first
    const inFixture = Math.min(data.length, fixturePCM.length - off)
    if (!data.subarray(0, inFixture).equals(fixturePCM.subarray(off, off + inFixture))) continue
    if (data.subarray(inFixture).some((b) => b !== 0)) continue
    return off / 2
  }
  return -1
}

function prepare() {
  // 自分で作るものだけを消す(.tmp に置かれたほかのファイル、たとえば入力に使う会議の音声は消さない)
  for (const name of ["config", "models", "out", "speech.wav", "audio-done"]) {
    rmSync(join(root, name), { recursive: true, force: true })
  }
  mkdirSync(join(root, "config"), { recursive: true })
  mkdirSync(join(root, "out"), { recursive: true })
  mkdirSync(join(root, "models"), { recursive: true })
  writeFileSync(join(root, "speech.wav"), fixtureAudio())
  writeFileSync(
    join(root, "config", "settings.json"),
    JSON.stringify({
      model: "cohere-transcribe-2.0-q8",
      diarize: true,
      diarizer: "nemotron-3-diarization-q8",
      language: "ja",
      deviceId: "",
      saveDir: join(root, "out"),
      minSeconds: 8,
      maxSeconds: 25,
    }),
    { mode: 0o600 }
  )
}

// readWAV は送られてきた音声を読めるか確かめる。16kHz・モノラル・16bit の PCM で、
// 中身がほぼ無音でないこと(読めない音声を送っても E2E が通ってしまわないように)
function readWAV(bytes) {
  // 識別子はバイト列で比べる(ascii に直すと上位ビットが落ち、壊れた識別子も通ってしまう)
  const is = (off, id) => bytes.subarray(off, off + 4).equals(Buffer.from(id, "latin1"))
  if (!is(0, "RIFF") || !is(8, "WAVE")) throw new Error("not a WAV")
  // RIFF の長さはファイル全体から先頭 8 バイトを引いたもの
  if (bytes.readUInt32LE(4) !== bytes.length - 8) throw new Error(`RIFF size ${bytes.readUInt32LE(4)} does not match file (${bytes.length - 8})`)
  let fmt, data
  for (let off = 12; off + 8 <= bytes.length; ) {
    const id = is(off, "fmt ") ? "fmt " : is(off, "data") ? "data" : bytes.toString("latin1", off, off + 4)
    const size = bytes.readUInt32LE(off + 4)
    if (off + 8 + size > bytes.length) throw new Error(`chunk ${JSON.stringify(id)} runs past the end of the file`)
    if (id === "fmt ") {
      if (size < 16) throw new Error(`fmt chunk too short (${size})`)
      fmt = {
        format: bytes.readUInt16LE(off + 8),
        channels: bytes.readUInt16LE(off + 10),
        rate: bytes.readUInt32LE(off + 12),
        byteRate: bytes.readUInt32LE(off + 16),
        blockAlign: bytes.readUInt16LE(off + 20),
        bits: bytes.readUInt16LE(off + 22),
      }
    }
    if (id === "data") {
      // 宣言した長さとファイルの残りが一致すること(途中で切れた WAV を読めたことにしない)
      if (off + 8 + size !== bytes.length) throw new Error(`data size ${size} does not match file (${bytes.length - off - 8} bytes left)`)
      data = bytes.subarray(off + 8, off + 8 + size)
    }
    off += 8 + size + (size % 2)
  }
  if (!fmt || fmt.format !== 1 || fmt.channels !== 1 || fmt.rate !== 16000 || fmt.bits !== 16 || fmt.byteRate !== 32000 || fmt.blockAlign !== 2) throw new Error(`unsupported format ${JSON.stringify(fmt)}`)
  if (!data || data.length < 2 || data.length % 2) throw new Error("empty or broken data chunk")
  let loud = 0
  for (let i = 0; i < data.length; i += 2) if (Math.abs(data.readInt16LE(i)) > 100) loud++
  if (loud < data.length / 2 / 10) throw new Error("audio is almost silent")
  return {
    seconds: data.length / 2 / 16000,
    samples: data.length / 2,
    offset: fixtureOffset(data),
    sha256: createHash("sha256").update(data).digest("hex"),
  }
}

const calls = []
const failedOnce = new Set()

// OpenAI 互換の形で返す。単語の時刻は segments[].words に入り、エラーは FastAPI の {"detail": ...}
async function handleTranscription(req, res, body) {
  const form = await new Response(body, { headers: { "content-type": req.headers["content-type"] } }).formData()
  const file = form.get("file")
  const bytes = Buffer.from(await file.arrayBuffer())
  const seq = Number(/chunk-(\d+)\.wav/.exec(file.name)?.[1] ?? -1)
  const fields = Object.fromEntries([...form.entries()].filter(([k]) => k !== "file"))
  let audio = null
  let audioError = ""
  try {
    audio = readWAV(bytes)
  } catch (e) {
    audioError = String(e)
  }
  calls.push({
    audioError,
    pcmSha256: audio?.sha256 ?? "",
    seconds: audio?.seconds ?? 0,
    samples: audio?.samples ?? 0,
    fixtureOffset: audio?.offset ?? -1,
    seq,
    fileName: file.name,
    fileType: file.type,
    fileBytes: bytes.length,
    riff: bytes.subarray(0, 4).toString(),
    authorization: req.headers.authorization ?? "",
    fields,
  })

  if (!audio) {
    res.writeHead(422, { "content-type": "application/json" })
    return res.end(JSON.stringify({ detail: `could not decode audio: ${audioError}` }))
  }
  // 2 つ目の区間は 1 回だけ再試行されないエラーにする(失敗→再送の確認用)
  if (seq === 1 && !failedOnce.has(seq)) {
    failedOnce.add(seq)
    res.writeHead(400, { "content-type": "application/json" })
    return res.end(JSON.stringify({ detail: "simulated failure" }))
  }
  const text = `E2E 発話 ${seq}`
  const end = audio.seconds
  res.writeHead(200, { "content-type": "application/json" })
  res.end(
    JSON.stringify({
      text,
      segments: [{ start: 0, end, text, words: [{ word: " E2E", start: 0.5, end: 0.9 }, { word: `発話${seq}`, start: 1.0, end: 1.6 }] }],
      language: fields.language,
      total_time: 0.1,
    })
  )
}

prepare()
createServer((req, res) => {
  const chunks = []
  req.on("data", (c) => chunks.push(c))
  req.on("end", async () => {
    const body = Buffer.concat(chunks)
    try {
      if (req.method === "GET" && req.url === "/health") return res.end("ok")
      if (req.method === "GET" && req.url === "/__calls") {
        res.writeHead(200, { "content-type": "application/json" })
        return res.end(JSON.stringify(calls))
      }
      if (req.method === "POST" && req.url === "/v1/audio/transcriptions") {
        return await handleTranscription(req, res, body)
      }
      res.writeHead(404).end()
    } catch (e) {
      res.writeHead(500).end(String(e))
    }
  })
}).listen(PORT, "127.0.0.1", () => console.log(`fake transcription server on ${PORT}, fixtures in ${root}`))
