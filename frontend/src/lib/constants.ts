// 文字起こしに使えるモデル(Hugging Face の ID)。初回の文字起こしでサーバーがダウンロードする
// mlx-community のものは mlx-audio 用に 8bit へ変換済みで、軽くて速い
export const MODELS = [
  { value: "CohereLabs/cohere-transcribe-2.0", label: "Transcribe 2(2B・約 4.3GB)" },
  { value: "mlx-community/cohere-transcribe-2.0-8bit", label: "Transcribe 2 8bit(2B・約 2.6GB)" },
  { value: "CohereLabs/cohere-transcribe-2.0-nano", label: "Transcribe 2 Nano(450M・約 0.9GB)" },
  { value: "mlx-community/cohere-transcribe-2.0-nano-8bit", label: "Transcribe 2 Nano 8bit(450M・約 0.6GB)" },
]

// uv があれば入れずにそのまま起動できる。[server] がないと FastAPI が入らず起動しない
export const SERVER_COMMAND =
  'uvx --python 3.12 --from "mlx-audio[server]>=0.6.10" mlx_audio.server --host 127.0.0.1 --port 8000'

export const LANGUAGES = [
  { value: "ja", label: "日本語" },
  { value: "en", label: "英語" },
  { value: "auto", label: "自動判定" },
  { value: "zh", label: "中国語" },
  { value: "ko", label: "韓国語" },
  { value: "fr", label: "フランス語" },
  { value: "de", label: "ドイツ語" },
  { value: "es", label: "スペイン語" },
  { value: "it", label: "イタリア語" },
  { value: "pt", label: "ポルトガル語" },
  { value: "nl", label: "オランダ語" },
  { value: "pl", label: "ポーランド語" },
  { value: "el", label: "ギリシャ語" },
  { value: "vi", label: "ベトナム語" },
  { value: "ar", label: "アラビア語" },
]

export const DEFAULT_DEVICE = "__default__"
