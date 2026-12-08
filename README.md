# Live Transcribe

[![Live Transcribe の紹介動画](promo/out/thumbnail-1280.png)](promo/out/promo.mp4)

会議の音声をマイクから録音し続け、[Cohere Transcribe 2](https://cohere.com/blog/transcribe-2) で文字起こしして順に画面へ表示していく macOS アプリです。Transcribe 2 はオープンウェイト(Apache 2.0)なので、モデルはローカルで動かします。音声は外に出ず、API キーも要りません。画像をクリックすると 30 秒の紹介動画が開きます。

Wails v2(Go)、React 19、[UI SDK](https://ui-sdk.dev/)、Tailwind CSS v4 で作っています。

## しくみ

モデルは [mlx-audio](https://github.com/Blaizzy/mlx-audio) のサーバー(`mlx_audio.server`)で動かし、アプリは OpenAI 互換の `POST /v1/audio/transcriptions` に音声を送ります。このエンドポイントはファイル単位でしか受け付けないので、ストリーミングではなく、音声を区切って 1 つずつ送ります。

1. Go 側で miniaudio(malgo)を使い、マイク入力を 16kHz モノラルで録音し続ける
2. 音量からノイズフロアを推定し、8 秒を過ぎてから 0.6 秒の無音が続いたところで区切る。無音がないまま 25 秒たったら、直近 2 秒のうち一番静かな位置で区切る
3. 無音だけの区間は捨て、残りを WAV にして 1 区間ずつサーバーに送る。接続できないときや 5xx が返ったときは、間隔をあけて最大 4 回までリトライする
4. 返ってきた結果を区間の順に画面へ並べ、確定するたびに Markdown を自動保存する

話してから画面に出るまで、数秒から十数秒かかります。区切りの長さは設定で変えられます。

## 必要なもの

- Apple Silicon の Mac(mlx-audio は Apple の MLX で動きます)
- [mise](https://mise.jdx.dev/)(Go、Node、uv、Wails CLI のバージョンは `mise.toml` で固定しています)
- Xcode Command Line Tools(miniaudio を cgo でビルドするのに使います)

## 使い方

```bash
mise install
(cd frontend && npm install)
mise run local-server  # 文字起こしサーバーを起動(別のターミナルで動かしたままにする)
mise run dev           # 開発モード
mise run build         # build/bin/live-transcribe.app を作る
mise run test          # 単体テスト(Go とフロントエンド)と型チェック
mise run e2e           # E2E テスト
```

`mise run local-server` は uv で mlx-audio を取得して、127.0.0.1:8000 で待ち受けます。アプリが音声を送る先はローカル(`127.0.0.1`、`::1`、`localhost`)だけです。設定の URL にほかのホストは指定できず、サーバーからリダイレクトが返っても従いません。

mlx-audio を pip で入れるときは `[server]` を付けてください。付けないと FastAPI が入らず、サーバーが起動しません。

```bash
pip install -U "mlx-audio[server]>=0.6.10"
```

初めて録音を始めると、macOS がマイクの使用許可を求めます。拒否してしまったときは「システム設定 > プライバシーとセキュリティ > マイク」で許可してください。

### 保存と書き出し

- 文字起こしは `~/Documents/LiveTranscribe/日付_会議名.md` に自動保存されます
- 送信に失敗した区間は、画面の「再送」から送り直せます
- 自動保存されたファイルを手で編集したあとで本文が変わったとき(再送したときなど)は、編集したファイルは上書きせず、続きを `…_続き.md` に保存して画面で知らせます
- 保存先に書き込めないときは、設定フォルダの `recovered` に保存して、そのパスを画面に表示します
- 画面下のボタンで、全文のコピーと、Markdown、テキスト、SRT への書き出しができます
- 設定は `~/Library/Application Support/LiveTranscribe/settings.json` に保存されます

### ウィンドウを閉じるとき

録音中や送信中にウィンドウを閉じても、すぐには終了しません。残りの区間を送り終えてから終了します。2 分たっても終わらないときは送信を打ち切り、途中の区間は「失敗」として保存します。再送できる区間が残っていれば、ウィンドウを前面に出して知らせます。

閉じるときや次の録音を始めるときに、再送できる区間や未保存の文字起こしが残っていれば、操作をいったん止めて知らせます。そのままでよければ、もう一度同じ操作をすると先に進みます。

### モデル

設定の「モデル」で選びます。Apple Silicon の Mac で日本語の会議音声を試したところ、どのモデルでも文字起こしの結果は同じでした。モデルを読み込んだあとは、13 秒の音声を 0.1〜0.3 秒で文字起こしできます。

| モデル | サイズ | |
| --- | --- | --- |
| `CohereLabs/cohere-transcribe-2.0` | 約 4.3GB | 本家の 2B。デフォルト |
| `mlx-community/cohere-transcribe-2.0-8bit` | 約 2.6GB | 2B を mlx-audio 用に 8bit へ変換したもの |
| `CohereLabs/cohere-transcribe-2.0-nano` | 約 0.9GB | 本家の Nano(450M) |
| `mlx-community/cohere-transcribe-2.0-nano-8bit` | 約 0.6GB | Nano の 8bit |

- モデルは最初の文字起こしのときに Hugging Face からダウンロードされ、`~/.cache/huggingface` に残ります。そのため最初の 1 区間だけ、20〜70 秒ほどかかります
- mlx-audio のサーバーは整形モードに対応していないので、話したとおりそのまま書き起こします。「えー」などのフィラーや言い直しも残ります
- 4bit などに量子化したモデルを使いたいときは、mlx-audio の変換コマンドで作ったフォルダのパスを `settings.json` の `model` に書きます

### オンライン会議の相手の声も録るには

アプリが録るのは入力デバイスの音だけです。Zoom や Meet の相手の声も残したいときは、[BlackHole](https://github.com/ExistentialAudio/BlackHole) などの仮想オーディオデバイスを入れ、「Audio MIDI 設定」で次の 2 つを作ります。

1. 「複数出力装置」: ふだん使っている出力デバイス(ヘッドホンやスピーカー)と BlackHole をまとめたもの。会議アプリ(または macOS)の出力先をこれにすると、相手の声が耳にも BlackHole にも届きます
2. 「機器セット」: マイクと BlackHole をまとめたもの。このアプリの設定で、入力デバイスにこれを選びます

出力先に BlackHole が入っていないと、相手の声は録れません。自分の声は録れるので、録れていないことに気づきにくい点に注意してください。

## テスト

| 種類 | コマンド | 内容 |
| --- | --- | --- |
| Go の単体テスト | `go test ./...`(先に `cd frontend && npm run build` で `frontend/dist` を作っておく。`mise run test` は自動で用意します) | サーバーのクライアント(テスト用のフェイク HTTP サーバー相手)、区切り、WAV、セッションの順序と再送と停止、設定の保存と古い設定の引き継ぎ、書き出し形式、`App` の録音〜自動保存〜終了時の待ち合わせ |
| フロントエンドの単体テスト | `cd frontend && npm test` | Vitest + Testing Library。Go のバインディングとイベントはモックに差し替え |
| E2E | `mise run e2e` | Playwright で、開発モード + `-tags e2e` でビルドしたアプリの画面を操作する |

E2E 用のアプリは `frontend/e2e/start-app.sh` が `frontend/e2e/.bin` にビルドします(`wails dev` は配布用の `build/bin` を上書きするので使いません)。`-tags e2e` のときだけ入るフック(`hooks_e2e.go`)と、先に書いておく設定ファイルで、次の 3 つを差し替えます。マイクやモデルは使いません。

- マイク入力 → `frontend/e2e/.tmp/speech.wav` を 4 倍速で流す
- 文字起こしサーバー → `frontend/e2e/fake-server.mjs`(mlx-audio と同じ形で返し、2 区間目だけ一度 400 を返す)
- 設定と保存先 → `frontend/e2e/.tmp` の中

録音 → 区切って送信 → 失敗の再送 → 停止 → Markdown の自動保存までを、画面の表示、フェイクサーバーが受け取ったリクエスト、保存されたファイルの 3 点から確かめます。Chrome が必要です。実行中はアプリのウィンドウも開きます。

### 実機での確認

単体テストと E2E では実際のモデルとマイクを使わないので、そこは手動で確認します。先に `mise run local-server` でサーバーを起動しておきます。`test-local` と `e2e-local` は、必要な環境変数が未設定のままテストをスキップして通ってしまうのを防ぐため、未設定ならエラーで止まります。

テスト用の音声は macOS の `say` で作れます。

```bash
say -v Kyoko -o sample.wav --data-format=LEI16@16000 "それでは定例を始めます。先週の振り返りからお願いします。"
```

音声ファイルを 1 つサーバーに送ります。モデルは `LOCAL_ASR_MODEL` で変えられます(デフォルトは Nano)。

```bash
LOCAL_ASR_URL=http://127.0.0.1:8000 TRANSCRIBE_TEST_AUDIO="$PWD/sample.wav" mise run test-local
```

アプリ全体(音声の区切り → サーバー → 画面 → Markdown 保存)を本物のモデルで通すときは、間をはさんだ会議の音声を作って E2E を流します。`E2E_EXPECT` には、保存された Markdown に含まれていてほしい語句を `|` 区切りで指定します。

```bash
say -v Kyoko -o meeting.wav --data-format=LEI16@16000 "それでは定例会議を始めます。[[slnc 1500]] 次回は木曜日の午後三時からです。"
```

```bash
LOCAL_ASR_URL=http://127.0.0.1:8000 E2E_AUDIO_FILE="$PWD/meeting.wav" E2E_EXPECT="定例会議|木曜日" mise run e2e-local
```

マイクから 2 秒録れるかを確かめます(マイク許可のダイアログが出ます)。

```bash
mise run test-mic
```

## 構成

| パス | 内容 |
| --- | --- |
| `app.go` | フロントエンドに公開するメソッド(開始、停止、再送、設定、書き出し)とイベント |
| `internal/asr` | 文字起こしサーバー(mlx-audio、OpenAI 互換)のクライアント |
| `internal/audio` | 区切り(無音検出)と WAV エンコード |
| `internal/live` | 区切り → 送信 → 結果の順序管理をまとめたセッション |
| `internal/mic` | malgo によるマイク入力とデバイス一覧 |
| `internal/filesource` | WAV をマイクの代わりに流す音声ソース(E2E 用) |
| `internal/config` | 設定の保存と、古い設定ファイルの引き継ぎ |
| `internal/transcript` | Markdown / テキスト / SRT への変換 |
| `hooks_e2e.go` | `-tags e2e` のときだけ入る差し替え(設定の場所と音声ソース) |
| `frontend/e2e` | Playwright の E2E とフェイクの文字起こしサーバー |
| `frontend/src` | React の画面。`src/dev/mockWails.ts` は `npm run dev` を `http://localhost:5173/?mock` で開いたときだけ使うモック |
| `promo` | 紹介動画とサムネイル。`promo.html` を Playwright で 1 フレームずつ撮り、ffmpeg でつなぐ。BGM は `music.py` で合成する |

## ライセンス

MIT です。詳しくは [LICENSE](LICENSE) を見てください。
