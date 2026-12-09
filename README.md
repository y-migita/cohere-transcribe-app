# Live Transcribe

[![Live Transcribe の紹介動画](promo/out/thumbnail-1280.png)](promo/out/promo.mp4)

会議の音声をマイクから録音し続け、[Cohere Transcribe 2](https://cohere.com/blog/transcribe-2) で文字起こしして順に画面へ表示していく macOS アプリです。録音済みの音声ファイルも取り込めます。録音を止めたあとは、録音全体を見て「話者1」「話者2」…と話者を分けます。

Transcribe 2 はオープンウェイト(Apache 2.0)なので、文字起こしも話者分離もアプリの中で動かします。音声は外に出ず、API キーも、別に起動するサーバーも要りません。ネットにつなぐのは、最初にモデルをダウンロードするときだけです。画像をクリックすると紹介動画(約 47 秒、ナレーションあり)が開きます。

Wails v2(Go)、React 19、[UI SDK](https://ui-sdk.dev/)、Tailwind CSS v4 で作っています。

## ダウンロード

[Releases](https://github.com/y-migita/cohere-transcribe-app/releases) から zip をダウンロードし、中の「Live Transcribe」を「アプリケーション」に移してください。Developer ID で署名し、Apple の公証を受けています。macOS 14 以降、Apple シリコン(M1 以降)の Mac で動きます。

初めて起動すると、文字起こしのモデルをダウンロードするよう案内が出ます。

## しくみ

文字起こしと話者分離には [transcribe.cpp](https://github.com/handy-computer/transcribe.cpp)(ggml、Metal で GPU を使う)を使います。アプリに静的リンクしているので、Python やサーバーは要りません。ストリーミングではなく、音声を区切って 1 区間ずつ文字起こしします。

1. Go 側で miniaudio(malgo)を使い、マイク入力を 16kHz モノラルで録音し続ける
2. 音量からノイズフロアを推定し、8 秒を過ぎてから 0.6 秒の無音が続いたところで区切る。無音がないまま 25 秒たったら、直近 2 秒のうち一番静かな位置で区切る
3. 無音だけの区間は捨て、残りを 1 区間ずつ文字起こしする。メモリが足りないときなどは、間隔をあけて最大 4 回までリトライする
4. 結果を区間の順に画面へ並べ、確定するたびに Markdown を自動保存する
5. 録音を止めて全区間の文字起こしが終わったら、録音全体を話者分離のモデルにかけ、単語ごとの時刻を使って発言を話者ごとに分ける

話してから画面に出るまでは数秒です。手元の M シリーズの Mac では、110 秒の音声を 2B のモデルで 1.6 秒ほど(モデルの読み込みを含む)で文字起こしできました。区切りの長さは設定で変えられます。

## ソースからビルドする

必要なもの:

- Apple シリコンの Mac(macOS 14 以降)
- [mise](https://mise.jdx.dev/)(Go、Node、Wails CLI のバージョンは `mise.toml` で固定しています)
- Xcode Command Line Tools と cmake(transcribe.cpp と miniaudio を cgo でビルドするのに使います。cmake は `brew install cmake`)

```bash
mise install
(cd frontend && npm install)
mise run dev           # 開発モード
mise run build         # build/bin/live-transcribe.app を作る
mise run test          # 単体テスト(Go とフロントエンド)と型チェック
mise run e2e           # E2E テスト
```

最初のビルドでは `mise run native` が transcribe.cpp をバージョン固定で取ってきて `.native` にビルドします(2 分ほど)。2 回目からはビルド済みのものを使います。cgo のフラグ(対応する macOS の指定など)は `mise.toml` の `[env]` に入っているので、`go build` や `go test` は `mise exec --` 経由か、mise を有効にしたシェルで実行してください。

## 使い方

初めて録音を始めると、macOS がマイクの使用許可を求めます。拒否してしまったときは「システム設定 > プライバシーとセキュリティ > マイク」で許可してください。

### 音声ファイルの取り込み

「取り込む」を押して音声ファイル(m4a、mp3、wav、aiff、caf、flac、mp4 など)を選ぶと、録音したときと同じように区切って文字起こしします。ファイルは macOS の `afconvert` で 16kHz モノラルに変換してから流すので、macOS で再生できる形式ならたいてい読めます。ファイル名が会議名になり、最後まで終わると自動で止まって話者を分けます。文字起こしが追いつくのを待ちながら流すので、長いファイルでも区間を落としません。

### 話者分離

設定の「話者を分ける」がオンなら、録音を止めたあと(取り込みなら最後まで終わったあと)に、録音全体の話者を分けます。画面と保存したファイルでは、発言ごとに「話者1」「話者2」…と付きます。番号は話し始めた順で、名前の割り当てはしません。

話者分離のために、録音中は録音全体を一時ファイル(`$TMPDIR/livetranscribe-rec-*.pcm`、自分だけが読める権限)に書いておき、話者を分け終えたら消します(落ちたり強制終了したりして残ったものは、次に起動したときに消します)。話者分離をオフにすると、一時ファイルも作りません。

長い録音ほど、話者分離でメモリを使います。手元で測ったところ、60 分で約 2 GB、3 時間で約 5.6 GB でした(かかった時間は 7〜12 秒)。メモリの少ない Mac で長い会議を録るときは、話者分離をオフにするか、録音を分けてください。

声の似た話者(たとえば同じくらいの声の高さの男性 2 人)は、1 人にまとめられることがあります。少人数の会議なら、Sortformer のほうがうまく分けられることがあります。

### 再生と編集

録音(取り込みを含む)を止めて文字起こしと話者分離が終わると、画面の下に再生バーが出ます。

- 再生・一時停止、5 秒戻る・進む、シークバーでの移動、再生速度(0.75〜2 倍)の切り替えができます
- 区間の時刻や本文を押すと、そこから再生します。再生中の発言は色が付きます
- 区間にマウスを乗せると出る鉛筆のボタンで、その区間を直せます。直せるのは文、話者(話者1〜8)、開始と終了の時刻(字幕の時刻。録音の先頭からの「分:秒」)です。時刻の欄の隣のボタンで、今の再生位置を入れられます。⌘↩ で保存、esc でやめます
- 直した内容は自動保存の Markdown と、書き出し(Markdown・テキスト・字幕)に反映します。録音・文字起こし・話者分離の途中は直せません
- 開けるのは今の録音・取り込みだけです(前に保存した議事録を開き直す機能はありません)

### 保存と書き出し

- 文字起こしは `~/Documents/LiveTranscribe/日付_会議名.md` に自動保存されます
- 録音(取り込みを含む)の音声は、文字起こしを終えたあと、同じ名前の `日付_会議名.m4a`(AAC 32 kbps、1 時間で約 12 MB)として隣に保存します。同じ名前のファイルがあれば上書きせず `_2` などを付けます。0.5 秒未満の録音は残しません
- 文字起こしに失敗した区間は、画面の「再実行」からやり直せます
- 自動保存されたファイルを手で編集したあとで本文が変わったとき(再実行したときなど)は、編集したファイルは上書きせず、続きを `…_続き.md` に保存して画面で知らせます
- 保存先に書き込めないときは、設定フォルダの `recovered` に保存して、そのパスを画面に表示します
- 画面下のボタンで、全文のコピーと、Markdown、テキスト、SRT への書き出しができます
- 設定は `~/Library/Application Support/LiveTranscribe/settings.json` に保存されます

### ウィンドウを閉じるとき

録音中や送信中にウィンドウを閉じても、すぐには終了しません。残りの区間を送り終えてから終了します。2 分たっても終わらないときは送信を打ち切り、途中の区間は「失敗」として保存します。再実行できる区間が残っていれば、ウィンドウを前面に出して知らせます。

閉じるときや次の録音を始めるときに、再実行できる区間や未保存の文字起こしが残っていれば、操作をいったん止めて知らせます。そのままでよければ、もう一度同じ操作をすると先に進みます。再実行できる区間が残っているときは、録音や取り込みを始める前に、破棄してよいかをダイアログで確かめます。

### モデル

設定で選び、その場でダウンロードや削除ができます。どれも transcribe.cpp 用の GGUF(Q8_0)です。

| モデル | 用途 | サイズ | ライセンス | |
| --- | --- | --- | --- | --- |
| Cohere Transcribe 2 | 文字起こし | 2.4 GB | Apache-2.0 | 2B。デフォルト |
| Cohere Transcribe 2 nano | 文字起こし | 530 MB | Apache-2.0 | 450M。軽量・高速 |
| Nemotron 3 Diarization | 話者分離 | 110 MB | OpenMDW-1.1 | 最大 8 人。デフォルト |
| Streaming Sortformer v2.1 | 話者分離 | 140 MB | NVIDIA Open Model License | 最大 4 人 |

- モデルは Hugging Face から、コミットを固定した URL でダウンロードし、SHA-256 が一致したものだけを使います。ダウンロード先は `~/Library/Application Support/LiveTranscribe/models` です。途中で止めても、次は続きからダウンロードします
- アプリがネットにつなぐのは、このモデルのダウンロード(`huggingface.co` と、そこからリダイレクトされる `*.hf.co` に HTTPS で)だけです。音声や文字起こしは送りません
- 話したとおりそのまま文字起こしします。「えー」などのフィラーや言い直しも残ります
- 録音中や文字起こしの途中は、モデルを削除できません

### オンライン会議の相手の声も録るには

アプリが録るのは入力デバイスの音だけです。Zoom や Meet の相手の声も残したいときは、[BlackHole](https://github.com/ExistentialAudio/BlackHole) などの仮想オーディオデバイスを入れ、「Audio MIDI 設定」で次の 2 つを作ります。

1. 「複数出力装置」: ふだん使っている出力デバイス(ヘッドホンやスピーカー)と BlackHole をまとめたもの。会議アプリ(または macOS)の出力先をこれにすると、相手の声が耳にも BlackHole にも届きます
2. 「機器セット」: マイクと BlackHole をまとめたもの。このアプリの設定で、入力デバイスにこれを選びます

出力先に BlackHole が入っていないと、相手の声は録れません。自分の声は録れるので、録れていないことに気づきにくい点に注意してください。

## テスト

| 種類 | コマンド | 内容 |
| --- | --- | --- |
| Go の単体テスト | `mise exec -- go test ./...`(先に `cd frontend && npm run build` で `frontend/dist` を作っておく。`mise run test` は自動で用意します) | 区切り、WAV、セッションの順序と再実行と停止、話者の割り当て、モデルのダウンロード(続きから、ハッシュの照合、ホストの制限)、設定の保存と古い設定の引き継ぎ、書き出し形式、`App` の録音〜取り込み〜話者分離〜自動保存〜終了時の待ち合わせ |
| フロントエンドの単体テスト | `cd frontend && npm test` | Vitest + Testing Library。Go のバインディングとイベントはモックに差し替え |
| E2E | `mise run e2e` | Playwright で、開発モード + `-tags e2e` でビルドしたアプリの画面を操作する |

E2E 用のアプリは `frontend/e2e/start-app.sh` が `frontend/e2e/.bin` にビルドします(`wails dev` は配布用の `build/bin` を上書きするので使いません)。`-tags e2e` のときだけ入るフック(`hooks_e2e.go`)と、先に書いておく設定ファイルで、次のものを差し替えます。マイクやモデルは使いません。

- マイク入力 → `frontend/e2e/.tmp/speech.wav` を 4 倍速で流す
- 文字起こしのエンジン → `frontend/e2e/fake-server.mjs`(OpenAI 互換の形で返し、2 区間目だけ一度 400 を返す)
- 話者分離 → 10 秒ごとに話者 1・2 を交互に割り当てる
- 取り込むファイルを選ぶダイアログ → `speech.wav` を選んだことにする
- 設定、モデル、保存先 → `frontend/e2e/.tmp` の中

録音 → 区切って文字起こし → 失敗の再実行 → 停止 → 話者分離 → Markdown の自動保存までと、音声ファイルの取り込みを、画面の表示、フェイクサーバーが受け取った音声、保存されたファイルの 3 点から確かめます。Chrome が必要です。実行中はアプリのウィンドウも開きます。

### 本物のモデルでの確認

単体テストと E2E では本物のモデルとマイクを使わないので、そこは別に確かめます。モデルは先にアプリでダウンロードしておきます。どれも、必要な環境変数がないとテストを飛ばして通ってしまうので、変数がなければエラーで止まります。

テスト用の音声は macOS の `say` で作れます。

```bash
say -v Kyoko -o meeting.wav --data-format=LEI16@16000 "それでは定例会議を始めます。[[slnc 1500]] 次回は木曜日の午後三時からです。"
```

エンジンだけを確かめます(文字起こしと話者分離)。

```bash
M="$HOME/Library/Application Support/LiveTranscribe/models"
ENGINE_TEST_MODEL="$M/cohere-transcribe-2.0-Q8_0.gguf" ENGINE_TEST_DIARIZER="$M/Nemotron-3-Diarization-Q8_0.gguf" ENGINE_TEST_AUDIO="$PWD/meeting.wav" mise run test-engine
```

アプリ全体(取り込み → 文字起こし → 話者分離 → 画面 → Markdown 保存)を本物のモデルで通します。`E2E_EXPECT` には、文字起こしに含まれていてほしい語句を `|` 区切りで指定します。

```bash
E2E_AUDIO_FILE="$PWD/meeting.wav" E2E_EXPECT="定例会議|木曜日" mise run e2e-real
```

マイクから 2 秒録れるかを確かめます(マイク許可のダイアログが出ます)。

```bash
mise run test-mic
```

## リリース

`mise run release` で、配布用のアプリをビルドし、Developer ID で署名(Hardened Runtime)・公証して、GitHub Releases に下書きを作ります。バージョンは `wails.json` の `info.productVersion` です。先に次の 2 つを用意します。

1. Apple Developer の Certificates で「Developer ID Application」の証明書を作り(Account Holder だけが作れます)、キーチェーンに入れる
2. appleid.apple.com で App 用パスワードを作り、公証用のプロファイルを保存する

```bash
xcrun notarytool store-credentials live-transcribe-notary --apple-id <Apple ID> --team-id <チーム ID>
```

変更をコミットして push してから実行します。足りないものがあれば、ビルドの前に止まります。下書きの中身を確かめてから、GitHub で公開してください。証明書なしで手元の確認用だけを作るときは `mise run release -- --adhoc` です。

transcribe.cpp と ggml を静的リンクしているので、それらのライセンスを `Live Transcribe.app/Contents/Resources/licenses` に同梱しています。

## 構成

| パス | 内容 |
| --- | --- |
| `app.go` | フロントエンドに公開するメソッド(開始、停止、再実行、設定、書き出し)とイベント |
| `app_native.go` | 文字起こしのエンジンをモデルごとに開いて使い回す |
| `app_models.go` | モデルの一覧、ダウンロード、削除 |
| `app_import.go` | 音声ファイルの取り込み(afconvert で変換して流す) |
| `app_speakers.go` | 録音全体の一時ファイルと、止めたあとの話者分離 |
| `internal/engine` | transcribe.cpp を cgo で呼ぶ部分(文字起こしと話者分離) |
| `internal/models` | モデルの一覧(コミットと SHA-256 を固定)と、続きからのダウンロード |
| `internal/asr` | 文字起こしの要求と結果の型と、OpenAI 互換の HTTP クライアント(E2E 用) |
| `internal/audio` | 区切り(無音検出)と WAV エンコード |
| `internal/live` | 区切り → 文字起こし → 結果の順序管理と、話者の割り当てをまとめたセッション |
| `internal/mic` | malgo によるマイク入力とデバイス一覧 |
| `internal/filesource` | WAV をマイクの代わりに流す音声ソース(取り込みと E2E 用) |
| `internal/config` | 設定の保存と、古い設定ファイルの引き継ぎ |
| `internal/transcript` | Markdown / テキスト / SRT への変換 |
| `hooks_e2e.go` | `-tags e2e` のときだけ入る差し替え(設定とモデルの場所、音声ソース、文字起こし、話者分離) |
| `scripts` | transcribe.cpp のビルド(`build-native.sh`)と、署名・公証・リリース(`release.sh`) |
| `frontend/e2e` | Playwright の E2E とフェイクの文字起こしサーバー |
| `frontend/src` | React の画面。`src/dev/mockWails.ts` は `npm run dev` を `http://localhost:5173/?mock` で開いたときだけ使うモック |
| `promo` | 紹介動画とサムネイル。モックで動かしたアプリの画面を Playwright で 1 フレームずつ撮り、`studio.html` で壁紙・カメラ・カーソルを重ねて ffmpeg でつなぐ。ナレーションは Irodori-TTS v5、BGM は `music.py` で合成する。手順は `promo/storyboard.md` |

## ライセンス

MIT です。詳しくは [LICENSE](LICENSE) を見てください。
