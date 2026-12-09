package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"live-transcribe/internal/audio"
	"live-transcribe/internal/config"
	"live-transcribe/internal/filesource"
	"live-transcribe/internal/live"
	"live-transcribe/internal/mic"
	"live-transcribe/internal/models"
	"live-transcribe/internal/transcript"
)

// フロントエンドに送るイベント名
const (
	EventSegment = "live:segment"
	EventLevel   = "live:level"
	EventState   = "live:state"
	EventModel   = "models:progress"
)

// platform は Wails のランタイムや外部とのやり取りをまとめたものです。
// テストと E2E(ビルドタグ e2e)で差し替えます。
type platform struct {
	emit      func(ctx context.Context, name string, data any)
	quit      func(ctx context.Context)
	logf      func(ctx context.Context, format string, args ...any)
	newStore  func() (*config.Store, error)
	newSource func(deviceID string) live.Source
	// newTranscriber は文字起こしのエンジンです。モデルがまだ使えなければエラーを返します
	newTranscriber func(modelID string) (live.Transcriber, error)
	// diarize は録音全体(16kHz の float32)を話者ごとの区間に分けます
	diarize func(ctx context.Context, modelID string, pcm []float32) ([]live.SpeakerSpan, error)
	// newModels はモデルの置き場所、installed はモデルを使える状態か(E2E で差し替える)
	newModels func() (*models.Store, error)
	installed func(s *models.Store, e models.Entry) bool
	// convertAudio は音声ファイルを 16kHz モノラルの WAV に変換します
	convertAudio func(ctx context.Context, in, out string) error
	// encodeAudio は録音の WAV を、保存する m4a に変換します
	encodeAudio func(ctx context.Context, in, out string) error
	// newFileSource は変換した WAV を、文字起こしが追いつくのを待ちながら流す入力です
	newFileSource func(path string, onEnd func()) live.Source
	// openAudioFile は取り込む音声ファイルを選ぶダイアログです
	openAudioFile func(ctx context.Context) (string, error)
	// quitAfter は閉じたあと送信の完了を待つ上限、cancelGrace はそこで通信を打ち切ってから待つ時間、
	// stopWait は終了時にマイクの停止を待つ上限
	quitAfter   time.Duration
	cancelGrace time.Duration
	stopWait    time.Duration
	// show は閉じるのを止めて知らせるとき、最小化や非表示のウィンドウを前に出す
	show func(ctx context.Context)
	// reserveFile は保存ファイルを作る(テストで、作っている途中を止めるために差し替える)
	reserveFile func(dir, base, initial string) (string, error)
	// writeFile は自動保存の書き込み(テストで、保存先が応答しない場合を作るために差し替える)
	writeFile func(path string, data []byte) error
}

func defaultPlatform() platform {
	return platform{
		// Wails の関数は起動前の ctx(ロガーなどがない)で呼ぶとプロセスを終了させるので、確かめてから呼ぶ
		emit: func(ctx context.Context, name string, data any) {
			if ctx != nil && ctx.Value("events") != nil {
				runtime.EventsEmit(ctx, name, data)
			}
		},
		quit: runtime.Quit,
		logf: func(ctx context.Context, format string, args ...any) {
			if ctx != nil && ctx.Value("logger") != nil {
				runtime.LogErrorf(ctx, format, args...)
				return
			}
			log.Printf(format, args...)
		},
		newStore:       config.DefaultStore,
		newSource:      func(id string) live.Source { return &mic.Source{DeviceID: id} },
		newTranscriber: native.transcriber,
		diarize:        native.diarize,
		newModels:      native.store,
		installed:      func(s *models.Store, e models.Entry) bool { return s.Installed(e) },
		convertAudio:   convertAudio,
		encodeAudio:    encodeAudio,
		newFileSource:  func(path string, onEnd func()) live.Source { return &filesource.Paced{Path: path, OnEnd: onEnd} },
		openAudioFile:  openAudioFile,
		quitAfter:      2 * time.Minute,
		cancelGrace:    5 * time.Second,
		stopWait:       3 * time.Second,
		show: func(ctx context.Context) {
			runtime.WindowUnminimise(ctx)
			runtime.WindowShow(ctx)
		},
		reserveFile: reserveFile,
		writeFile:   func(path string, data []byte) error { return os.WriteFile(path, data, 0o644) },
	}
}

// platformHooks は e2e ビルドで登録されます(hooks_e2e.go)。
var platformHooks []func(*platform)

// stateStarting はマイクの準備中(許可ダイアログ待ちや、取り込む音声の変換を含む)。App だけの状態です。
const stateStarting live.State = "starting"

// stateSpeakers は文字起こしを終えて、録音全体の話者を分けているところ。App だけの状態です。
const stateSpeakers live.State = "speakers"

// recording は 1 回の録音です。停止後の再送もこの録音の保存先に書きます。
type recording struct {
	id      int
	session *live.Session
	title   string
	file    string
	// saveMu はこの録音のファイルへの書き込みを順番にする(録音ごとなので、
	// 前の録音の保存先が応答しなくても、次の録音の保存は止まらない)
	saveMu sync.Mutex
	// 以下は a.mu で守る
	discarded bool  // 開始に失敗して捨てた録音。遅れて届くイベントは無視する
	saveErr   error // 最後の自動保存の失敗(成功したら nil)
	// changes は保存が要る変更の通し番号、saved は保存を終えた番号。saved < changes なら未保存の本文がある
	changes, saved int
	written        string // 最後にファイルへ書けた本文。同じ本文なら書き直さない(利用者の手修正を残す)
	saving         bool   // 裏の自動保存が動いている
	leaveWarned    bool   // 手放す前(閉じる・次の録音)の注意を出した。同じ状態でもう一度操作したら通す
	warnedAt       int    // 注意を出したときの changes。そのあと本文が変わったら、もう一度確かめる
	dropWarned     bool   // 入力の取りこぼしを知らせた
	// 録音全体。tap に書いておき、文字起こしが終わったら音声を保存して、diarizer のモデルで話者を分ける
	// (diarizer が空なら分けない)
	tap         *pcmTap
	diarizer    string
	// base は作ったときの議事録のファイル(続きのファイルに移っても、音声の名前はこれに合わせる)
	base string
	// audio は保存した音声のファイル、audioDone は保存を試し終えた(a.mu で守る)。audioMu は保存を 1 つにする
	audio     string
	audioDone bool
	audioMu   sync.Mutex
	diarizing   bool               // 話者を分けている(a.mu で守る)
	diarizeDone bool               // 分け終えた(失敗を含む)。もう一度は分けない
	cancelDiar  context.CancelFunc // 話者分離を打ち切る(閉じるときの期限)
	// imported は音声ファイルの取り込みのとき、その長さ(秒)
	imported float64
}

// abortReason は終了の期限を過ぎて打ち切った区間に付ける理由です。
const abortReason = "アプリを閉じるため送信を打ち切りました"

type App struct {
	ctx   context.Context
	p     platform
	store *config.Store

	mu            sync.Mutex
	settings      config.Settings
	cur           *recording // 画面に出している録音
	state         live.State
	backlog       int
	lastErr       string
	stopRequested bool // 準備中に停止された
	quitting      bool // 閉じる操作を受けて、送信が終わるのを待っている
	quitGen       int  // 閉じる操作の回数。取りやめた終了の期限が後から動かないようにする
	retrying      int  // 再送を受け付けて、まだセッションに渡し終えていない数
	switching     bool // 次の録音を準備中。画面の録音(cur)からの状態の知らせで状態を変えない
	nextID        int
	rev           int64 // 状態の知らせの通し番号。画面は古い知らせを捨てる
	// forceQuit は終了の期限を過ぎた。画面の録音が forceQuitRec のままなら、次に閉じたときは待たずに終了する
	forceQuit    bool
	guarding     bool
	settingsMu   sync.Mutex // UpdateSettings を 1 つずつにする // 期限のあと、終了の前の確かめ(保存・退避・知らせ)をしている
	forceQuitRec *recording
	errSeq       int64 // 注意を出した回数。同じ文でも出し直すたびに画面へ知らせる
	quitOnce     sync.Once

	models    *models.Store
	downloads map[string]*download // ダウンロード中のモデル(a.mu で守る)
}

func NewApp() *App {
	p := defaultPlatform()
	for _, h := range platformHooks {
		h(&p)
	}
	a := newApp(p)
	// 画面は起動処理と同時に動き出すので、設定は画面が呼ぶより前に読んでおく
	a.loadSettings(context.Background())
	return a
}

func newApp(p platform) *App {
	a := &App{p: p, state: live.StateIdle, downloads: map[string]*download{}}
	if p.newModels != nil {
		st, err := p.newModels()
		if err != nil {
			p.logf(context.Background(), "モデルの置き場所を決められません: %v", err)
			st = &models.Store{Dir: filepath.Join(os.TempDir(), "LiveTranscribe", "models")}
		}
		a.models = st
	}
	return a
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	go removeStaleTemp(os.TempDir(), time.Now())
	a.mu.Lock()
	loaded := a.store != nil
	a.mu.Unlock()
	if !loaded {
		a.loadSettings(ctx)
	}
}

func (a *App) loadSettings(ctx context.Context) {
	store, err := a.p.newStore()
	if err != nil {
		a.p.logf(ctx, "設定の保存先を決められません: %v", err)
		store = &config.Store{Path: filepath.Join(os.TempDir(), "LiveTranscribe", "settings.json")}
	}
	s, err := store.Load()
	a.mu.Lock()
	a.store, a.settings = store, s
	if err != nil {
		// 壊れた設定ファイルでも起動はする。画面にも出して、設定を見直してもらう
		a.setErrLocked(fmt.Sprintf("設定ファイルを読めなかったため、デフォルトの設定で起動しました(%v)", err))
	}
	a.mu.Unlock()
	if err != nil {
		a.p.logf(ctx, "設定を読めませんでした: %v", err)
	}
}

// beforeClose は録音中や送信中に閉じられたとき、いったん閉じるのを止めて
// 残りの区間を送り終えてから終了します。何度閉じても待ち、上限(quitAfter)を過ぎたら
// 通信を打ち切って、その結果まで保存してから終了します。
// 止まっていても、保存できていない文字起こしや再送できる区間があれば一度だけ止めて知らせます。
func (a *App) beforeClose(ctx context.Context) bool {
	a.mu.Lock()
	rec := a.cur
	if a.forceQuit && a.forceQuitRec == rec {
		// 期限のあとの知らせを用意している間は待つ(知らせる前に終わらせない)
		guarding := a.guarding
		a.mu.Unlock()
		if guarding {
			return true
		}
		// 知らせたあとに本文が変わっていれば(遅れて返事が来たなど)、もう一度確かめる
		if msg, ok := a.leaveGuard(rec, -1, "もう一度閉じると終了します"); !ok {
			a.showError(rec, msg)
			a.p.show(ctx)
			return true
		}
		return false
	}
	if !a.busyLocked() {
		a.mu.Unlock()
		msg, ok := a.leaveGuard(rec, -1, "もう一度閉じると終了します")
		if !ok {
			a.showError(rec, msg)
			a.p.show(ctx)
			return true
		}
		a.mu.Lock()
		// 確かめている間に再送が始まったら、送り終えるのを待つ
		if !a.busyLocked() && a.cur == rec {
			a.mu.Unlock()
			return false
		}
	}
	// 「忙しい」と判断したのと同じロックの中で待ちに入る(その間に届いた「停止」を取りこぼさない)
	first := !a.quitting
	if first {
		a.quitting = true
		a.quitGen++
	}
	gen := a.quitGen
	a.mu.Unlock()
	if first {
		// 期限を先に動かす。マイクの停止が固まっても、期限が来れば終われるようにする
		go a.quitDeadline(ctx, gen)
		go a.Stop()
	}
	return true
}

// busyLocked は録音中・送信中・再送の受付中かを返します。
func (a *App) busyLocked() bool {
	return a.state != live.StateIdle || a.retrying > 0 || a.switching
}

// quitDeadline は終了の期限です。送信を打ち切り、残りを「失敗」で確定して保存してから終了します。
func (a *App) quitDeadline(ctx context.Context, gen int) {
	time.Sleep(a.p.quitAfter)
	still := func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.quitting && a.quitGen == gen
	}
	if !still() {
		return
	}
	a.mu.Lock()
	rec := a.cur
	a.mu.Unlock()
	if rec != nil {
		a.cancelDiarize(rec) // 話者分離も打ち切る(文字起こしはそのまま残る)
		rec.session.Cancel() // 送信中の区間は「失敗」で確定し、idle になれば onState が終了させる
		time.Sleep(a.p.cancelGrace)
		if !still() {
			return // 待っている間に終わったか、終了を取りやめた(そのあとの再送を打ち切りにしない)
		}
		rec.session.FailPending(abortReason) // 送る順番を待っていた区間も、結果がないまま終わらせない
	}
	a.mu.Lock()
	if !a.quitting || a.quitGen != gen {
		a.mu.Unlock()
		return
	}
	// この録音のままなら、次に閉じたときは待たずに終了する(録音がまだない準備中も含む)。
	// ただし知らせを出し終えるまでは、閉じても待つ(guarding)
	a.forceQuit, a.forceQuitRec = true, rec
	a.mu.Unlock()
	a.finishQuit(ctx, rec)
}

// finishQuit は送信が終わった(または打ち切った)あとの終了です。失いそうなものがあれば
// 終了を取りやめて知らせ、なければ終了します。何か所から呼ばれても、終了の判断は 1 回だけします。
func (a *App) finishQuit(ctx context.Context, rec *recording) {
	a.mu.Lock()
	if !a.quitting {
		a.mu.Unlock()
		return
	}
	a.quitting = false // ここで受け持つ(同時に来たほかの知らせは何もしない)
	a.guarding = true  // 確かめ終えるまで、閉じても待つ
	a.mu.Unlock()
	msg, ok := a.leaveGuard(rec, -1, "もう一度閉じると終了します")
	// 終了する前に外す(macOS の runtime.Quit はもう一度閉じる判定を呼ぶので、自分で止めない)
	a.mu.Lock()
	a.guarding = false
	a.mu.Unlock()
	if !ok {
		a.showError(rec, msg)
		a.p.show(ctx)
		return
	}
	a.quit(ctx)
}

// leaveGuard は録音を手放す前(閉じる・次の録音)に、失いそうなものがないかを確かめます。
// 保存できていなければ保存し直し、だめなら設定フォルダの recovered に退避します。
// 知らせることがあれば、その文と false を返します。同じ録音で 2 回目は通します。
// discard は画面で破棄を確かめた失敗区間の数(-1 は確かめていない)。それより多く残っていれば知らせます。
func (a *App) leaveGuard(rec *recording, discard int, next string) (string, bool) {
	if rec == nil {
		return "", true
	}
	a.mu.Lock()
	// 知らせたあとに本文が変わっていたら(再送が終わったなど)、もう一度確かめる
	warned := rec.leaveWarned && rec.warnedAt == rec.changes
	unsaved := rec.saveErr != nil || rec.saved < rec.changes
	checked := rec.changes
	a.mu.Unlock()
	if warned {
		return "", true
	}
	var parts []string
	if unsaved {
		// 最後の自動保存が失敗したか、まだ書き終えていない(保存先が応答しないなど)
		// 保存先が応答しなくなっていても、ここで固まらないよう上限を設ける
		if err := a.within(func() error { return a.autosave(rec) }); err != nil {
			var alt string
			aerr := a.within(func() (e error) { alt, e = a.saveRecovered(rec); return })
			if aerr == nil {
				parts = append(parts, fmt.Sprintf("保存先に書けなかったため、文字起こしを %s に保存しました。", alt))
			} else {
				a.p.logf(a.ctx, "退避先にも保存できませんでした: %v", aerr)
				parts = append(parts, fmt.Sprintf("文字起こしを保存できていません(%v)。コピーか書き出しで残してください。", err))
			}
		}
	}
	if n := rec.session.RetryableFailed(); n > max(discard, 0) {
		parts = append(parts, fmt.Sprintf("文字起こしに失敗した区間が %d 件あり、まだ再実行できます。", n))
	}
	if len(parts) == 0 {
		return "", true
	}
	a.mu.Lock()
	rec.leaveWarned = true
	rec.warnedAt = checked // 退避した(確かめた)本文の版。これより新しい変更があれば、次もまた確かめる
	a.mu.Unlock()
	return strings.Join(parts, "") + next, false
}

// errSaveTimeout は保存先が応答しないときのエラーです。
var errSaveTimeout = errors.New("保存先が応答しません")

// within は f を上限(stopWait)まで待ちます。過ぎたら待つのをやめて errSaveTimeout を返します。
func (a *App) within(f func() error) error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(a.p.stopWait):
		return errSaveTimeout
	}
}

// showError は画面の録音に注意を出します。同じ文でも、出すたびに画面に知らせます。
func (a *App) showError(rec *recording, msg string) {
	a.mu.Lock()
	cur := a.cur == rec
	if cur {
		a.setErrLocked(msg)
	}
	a.mu.Unlock()
	if cur {
		a.emitState()
	}
}

func (a *App) setErrLocked(msg string) {
	a.lastErr = msg
	a.errSeq++
}

// saveRecovered は保存先に書けないときの退避先(設定ファイルの隣の recovered フォルダ)に書きます。
func (a *App) saveRecovered(rec *recording) (string, error) {
	base := os.TempDir()
	if a.store != nil {
		base = filepath.Dir(a.store.Path)
	}
	dir := filepath.Join(base, "recovered")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := strings.TrimSuffix(filepath.Base(a.fileOf(rec)), ".md")
	return reserveFile(dir, name, transcript.Markdown(rec.title, rec.session.StartedAt(), rec.session.Segments()))
}

func (a *App) quit(ctx context.Context) {
	a.quitOnce.Do(func() { a.p.quit(ctx) })
}

// shutdown はアプリが終わる直前に呼ばれます。マイクの停止と保存は上限まで待ち、残りを確定して保存します。
func (a *App) shutdown(context.Context) {
	a.mu.Lock()
	rec := a.cur
	for _, d := range a.downloads {
		d.cancel() // 途中の分は残るので、次に起動したときに続きから
	}
	a.mu.Unlock()
	if rec == nil {
		return
	}
	if err := a.within(func() error { rec.session.Stop(); return nil }); err != nil {
		a.p.logf(a.ctx, "マイクの停止を待ちきれませんでした")
	}
	a.cancelDiarize(rec)
	rec.session.Cancel()
	rec.session.FailPending(abortReason)
	if rec.tap != nil {
		// まだなら音声を保存してから(上限まで待つ)、録音全体の一時ファイルを消す
		if err := a.within(func() error { return a.saveAudio(rec) }); err != nil {
			a.p.logf(a.ctx, "録音の音声を保存できませんでした: %v", err)
		}
		rec.tap.discard()
	}
	if err := a.within(func() error { return a.saveIfDirty(rec) }); err != nil {
		var alt string
		if a.within(func() (e error) { alt, e = a.saveRecovered(rec); return }) == nil {
			a.p.logf(a.ctx, "文字起こしを %s に退避しました", alt)
		}
	}
}

// SettingsView はフロントエンドに見せる設定です(config.Settings と同じ並び)。
type SettingsView struct {
	Model      string  `json:"model"`
	Diarize    bool    `json:"diarize"`
	Diarizer   string  `json:"diarizer"`
	Language   string  `json:"language"`
	DeviceID   string  `json:"deviceId"`
	SaveDir    string  `json:"saveDir"`
	MinSeconds float64 `json:"minSeconds"`
	MaxSeconds float64 `json:"maxSeconds"`
}

type SettingsInput = SettingsView

func (a *App) viewLocked() SettingsView {
	return SettingsView(a.settings)
}

func (a *App) GetSettings() SettingsView {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.viewLocked()
}

func (a *App) UpdateSettings(in SettingsInput) (SettingsView, error) {
	if !config.ValidSegment(in.MinSeconds, in.MaxSeconds) {
		return a.GetSettings(), errors.New("区切りの長さは 3〜120 秒で、最長は最短より 2 秒以上長くしてください")
	}
	in.Model = strings.TrimSpace(in.Model)
	in.Diarizer = strings.TrimSpace(in.Diarizer)
	in.Language = strings.TrimSpace(in.Language)
	if !config.ValidModel(in.Model, models.KindTranscribe) {
		return a.GetSettings(), errors.New("文字起こしのモデルを一覧から選んでください")
	}
	if !config.ValidModel(in.Diarizer, models.KindDiarize) {
		return a.GetSettings(), errors.New("話者分離のモデルを一覧から選んでください")
	}
	if in.Language == "" {
		return a.GetSettings(), errors.New("言語を指定してください")
	}
	// 保存と反映を順番にする(続けて保存したとき、メモリとファイルの設定が食い違わないように)
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	a.mu.Lock()
	prev := a.settings
	a.mu.Unlock()
	next := config.Settings(in)
	if strings.TrimSpace(next.SaveDir) == "" {
		next.SaveDir = prev.SaveDir
	}
	// 保存はロックの外で行う(保存先が遅くても、録音中の知らせを止めない)
	if err := a.store.Save(next); err != nil {
		return a.GetSettings(), fmt.Errorf("設定を保存できませんでした: %w", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.settings = next
	return a.viewLocked(), nil
}

func (a *App) ListDevices() ([]mic.Device, error) {
	return mic.ListDevices()
}

func (a *App) ChooseSaveDir() (string, error) {
	a.mu.Lock()
	cur := a.settings.SaveDir
	a.mu.Unlock()
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "保存先のフォルダ",
		DefaultDirectory: a.usableDir(cur),
	})
}

// usableDir はダイアログの最初のフォルダに使えるかを確かめます。ないフォルダや、応答しない
// 保存先(外れた共有など)を渡すとダイアログが開かないので、そのときは指定しません。
func (a *App) usableDir(dir string) string {
	if dir == "" {
		return ""
	}
	err := a.within(func() error {
		fi, err := os.Stat(dir)
		if err == nil && !fi.IsDir() {
			err = errors.New("フォルダではありません")
		}
		return err
	})
	if err != nil {
		return ""
	}
	return dir
}

// Status は現在の状態です。画面を開き直したときに使います。
type Status struct {
	State     live.State     `json:"state"`
	Backlog   int            `json:"backlog"`
	File      string         `json:"file"`
	Title     string         `json:"title"`
	StartedAt string         `json:"startedAt"`
	Error     string         `json:"error"`
	Segments  []live.Segment `json:"segments"`
	// Rec は画面に出している録音の番号。変わったら画面は区間を入れ替える
	Rec int `json:"rec"`
	// Rev は状態の通し番号。画面は今より古い番号の状態を捨てる
	Rev int64 `json:"rev"`
	// ErrorID は注意を出した回数。同じ文でも増えたら画面はもう一度知らせる
	ErrorID int64 `json:"errorId"`
	// Imported は音声ファイルの取り込みのとき、その長さ(秒)。マイクの録音なら 0
	Imported float64 `json:"imported"`
	// Speakers は分けた話者の人数(まだ分けていなければ 0)
	Speakers int `json:"speakers"`
	// Audio は保存した録音の音声のファイル(まだなら空)。画面は audioPath?rec= から読む
	Audio string `json:"audio"`
	// Editable は区間を直せるか(録音・文字起こし・話者分離を終えた)
	Editable bool `json:"editable"`
}

// SegmentEvent は区間の知らせです。どの録音の区間かを付けて送ります。
type SegmentEvent struct {
	live.Segment
	Rec int `json:"rec"`
}

func (a *App) statusLocked() Status {
	st := Status{State: a.state, Backlog: a.backlog, Error: a.lastErr, Rev: a.rev, ErrorID: a.errSeq}
	if a.cur != nil {
		st.Rec = a.cur.id
		st.File, st.Title = a.cur.file, a.cur.title
		if t := a.cur.session.StartedAt(); !t.IsZero() {
			st.StartedAt = t.Format(time.RFC3339)
		}
		st.Segments = a.cur.session.Segments()
		st.Imported = a.cur.imported
		st.Speakers = a.cur.session.Speakers()
		st.Audio = a.cur.audio
		st.Editable = a.editableLocked(a.cur)
	}
	return st
}

func (a *App) GetStatus() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statusLocked()
}

var unsafeName = regexp.MustCompile(`[\\/:*?"<>|\s]+`)

// Start は録音と文字起こしを始めます。discardFailed は、前の録音の失敗した区間のうち
// 破棄してよいと画面で確かめた数です。それより多く残っていれば、いったん止めて知らせます。
func (a *App) Start(title string, discardFailed int) (Status, error) {
	return a.begin(title, discardFailed, func(_ context.Context, s config.Settings) (input, error) {
		return input{src: a.p.newSource(s.DeviceID)}, nil
	})
}

// input は 1 回の録音の入力です。cleanup はセッションが入力を読み込んだあとに呼びます。
type input struct {
	src      live.Source
	onEnd    *func() // ファイルを流し終えたときに呼ぶ関数を入れる場所(録音を作ったあとに入れる)
	imported float64
	cleanup  func()
}

// begin は Start と ImportAudio の共通部分です。prepare は「準備中」にしたあとで入力を用意します。
func (a *App) begin(title string, discardFailed int, prepare func(ctx context.Context, s config.Settings) (input, error)) (Status, error) {
	ready := func() error {
		if a.quitting {
			return errors.New("アプリを閉じているところなので、録音は始められません")
		}
		if a.state != live.StateIdle || a.retrying > 0 || a.switching {
			return errors.New("前の録音の処理がまだ終わっていません")
		}
		return nil
	}
	a.mu.Lock()
	err := ready()
	prev := a.cur
	a.mu.Unlock()
	if err != nil {
		return a.GetStatus(), err
	}
	// 前の録音を手放す前に、保存できていない文字起こしや再送できる区間がないか確かめる
	if msg, ok := a.leaveGuard(prev, max(discardFailed, 0), "もう一度「録音開始」を押すと、次の録音を始めます"); !ok {
		return a.GetStatus(), errors.New(msg) // 画面は Start のエラーとして知らせる(二重に出さない)
	}
	a.mu.Lock()
	if err := ready(); err != nil || a.cur != prev {
		a.mu.Unlock()
		if err == nil {
			err = errors.New("前の録音の処理がまだ終わっていません")
		}
		return a.GetStatus(), err
	}
	// ここで状態を変えておき、マイクの準備中に Start が重ならないようにする。
	// 前の録音から遅れて届く知らせで、この状態を戻さない(switching)
	a.state = stateStarting
	a.switching = true
	a.stopRequested = false
	a.lastErr = ""
	a.backlog = 0
	a.nextID++
	id := a.nextID
	s := a.settings
	a.mu.Unlock()
	a.emitState()

	var cleanups []func()
	cleanup := func() {
		for _, f := range cleanups {
			f()
		}
		cleanups = nil
	}
	fail := func(err error) (Status, error) {
		cleanup()
		a.mu.Lock()
		a.state = live.StateIdle
		a.switching = false
		quit := a.quitting
		a.mu.Unlock()
		a.emitState()
		if quit {
			a.quit(a.ctx)
		}
		return a.GetStatus(), err
	}

	// モデルがなければ、ファイルを作る前に止める(ダウンロードしてもらう)
	client, err := a.p.newTranscriber(s.Model)
	if err != nil {
		return fail(err)
	}
	in, err := prepare(a.ctx, s)
	if err != nil {
		return fail(err)
	}
	if in.cleanup != nil {
		cleanups = append(cleanups, in.cleanup)
	}

	title = strings.TrimSpace(title)
	if title == "" {
		title = "会議メモ"
	}
	// 保存先が応答しなくても「準備中」のまま固まらないよう、上限まで待つ
	var file string
	initial := transcript.Markdown(title, time.Now(), nil)
	err = a.within(func() error {
		if err := os.MkdirAll(s.SaveDir, 0o755); err != nil {
			return fmt.Errorf("保存先のフォルダを作れませんでした: %w", err)
		}
		f, err := a.p.reserveFile(s.SaveDir, time.Now().Format("2006-01-02_1504")+"_"+safeName(title), initial)
		if err != nil {
			return fmt.Errorf("保存ファイルを作れませんでした: %w", err)
		}
		file = f
		return nil
	})
	if errors.Is(err, errSaveTimeout) {
		return fail(fmt.Errorf("保存先(%s)が応答しません。設定で保存先を確かめてください", s.SaveDir))
	}
	if err != nil {
		return fail(err)
	}

	segCfg := audio.DefaultSegmenterConfig()
	segCfg.SampleRate = mic.SampleRate
	segCfg.MinSeconds = s.MinSeconds
	segCfg.MaxSeconds = s.MaxSeconds

	// 手元の GPU を取り合わないように 1 区間ずつ送る
	cfg := live.Config{Model: s.Model, Language: s.Language, Segmenter: segCfg, Workers: 1}
	rec := &recording{id: id, title: title, file: file, base: file, written: initial, imported: in.imported} // 作ったときの本文も、書いた本文として覚える
	var diarNote string
	// 録音全体を一時ファイルに書いておき、終わったら音声を保存して話者を分ける
	if tap, err := newPCMTap(); err == nil {
		rec.tap = tap
		cfg.Tap = tap.write
		cleanups = append(cleanups, func() { tap.discard() })
	} else {
		a.p.logf(a.ctx, "録音の一時ファイルを作れません: %v", err)
		diarNote = "一時ファイルを作れないため、この録音では音声を保存せず、話者も分けません"
	}
	if s.Diarize && rec.tap != nil {
		e, _ := models.Find(s.Diarizer)
		if a.models != nil && a.p.installed(a.models, e) {
			rec.diarizer = s.Diarizer
		} else {
			diarNote = fmt.Sprintf("話者分離のモデル(%s)がまだないため、この録音では話者を分けません。設定からダウンロードできます", e.Name)
		}
	}
	rec.session = live.New(cfg, in.src, client, live.Events{
		OnSegment: func(seg live.Segment) { a.onSegment(rec, seg) },
		OnLevel: func(l audio.Level) {
			a.mu.Lock()
			cur := a.cur == rec
			a.mu.Unlock()
			if cur {
				a.p.emit(a.ctx, EventLevel, l)
			}
		},
		OnState: func(st live.State, backlog int, err error) { a.onState(rec, st, backlog, err) },
	})
	if in.onEnd != nil {
		*in.onEnd = func() { go rec.session.Stop() } // 流し終えたら止めて、残りを仕上げる
	}

	a.mu.Lock()
	a.cur = rec
	a.switching = false
	if diarNote != "" {
		a.setErrLocked(diarNote)
	}
	a.mu.Unlock()
	if err := rec.session.Start(); err != nil {
		a.mu.Lock()
		rec.discarded = true // このあと届くイベントで、消したファイルを作り直さない
		a.cur = prev         // 前の会議の文字起こしは残す
		a.mu.Unlock()
		_ = a.within(func() error {
			rec.saveMu.Lock()
			defer rec.saveMu.Unlock()
			// 作ったときのままなら消す(準備中に利用者が書き足していたら残す)
			if b, err := os.ReadFile(file); err != nil || string(b) != initial {
				return nil
			}
			return os.Remove(file)
		})
		return fail(err)
	}
	// 入力は読み込み済み(取り込みは WAV を読み終えている)。話者分離の一時ファイルは録音が終わるまで残す
	if in.cleanup != nil {
		in.cleanup()
	}
	a.mu.Lock()
	stop := a.stopRequested
	a.mu.Unlock()
	if stop {
		rec.session.Stop()
	}
	return a.GetStatus(), nil
}

func safeName(title string) string {
	safe := strings.Trim(unsafeName.ReplaceAllString(title, "_"), "_.")
	if safe == "" {
		return "会議メモ"
	}
	return safe
}

// reserveFile は dir/base.md を新しく作ります。同名があれば base_2.md, base_3.md … にします。
func reserveFile(dir, base, initial string) (string, error) {
	for i := 1; i < 1000; i++ {
		name := base + ".md"
		if i > 1 {
			name = fmt.Sprintf("%s_%d.md", base, i)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.WriteString(initial)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			_ = os.Remove(path)
			return "", werr
		}
		return path, nil
	}
	return "", fmt.Errorf("%s で始まるファイルが多すぎます", base)
}

func (a *App) emitState() {
	a.mu.Lock()
	a.rev++
	status := a.statusLocked()
	status.Segments = nil // 状態の通知には区間を載せない
	a.mu.Unlock()
	a.p.emit(a.ctx, EventState, status)
}

func (a *App) onSegment(rec *recording, seg live.Segment) {
	a.mu.Lock()
	cur := a.cur == rec
	discarded := rec.discarded
	a.mu.Unlock()
	if discarded {
		return
	}
	if seg.Status == live.StatusFailed {
		a.mu.Lock()
		rec.leaveWarned = false // 新しい失敗は、手放す前にもう一度知らせる
		a.mu.Unlock()
	}
	if cur {
		a.p.emit(a.ctx, EventSegment, SegmentEvent{Segment: seg, Rec: rec.id})
	}
	if seg.Status != live.StatusPending {
		a.requestSave(rec)
	}
}

// onState はセッションの状態を画面に反映します。イベントは別々の goroutine から届き、
// 順番が入れ替わることがあるので、「停止中」にするかはセッションに確かめてから決めます。
func (a *App) onState(rec *recording, st live.State, backlog int, err error) {
	a.mu.Lock()
	discarded := rec.discarded
	cur := a.cur == rec
	a.mu.Unlock()
	if discarded {
		return
	}
	idle := rec.session.Idle()
	if idle {
		// 文字起こしを終えたら、録音全体の話者を分ける(終わるともう一度ここに来る)
		a.startDiarize(rec)
		// 「停止中」を見せる前に最後の保存を終えておく(保存先が応答しなくても、上限で先へ進む)
		_ = a.within(func() error { return a.saveIfDirty(rec) })
	}
	if !cur {
		return // 画面から外れた録音は、保存だけする
	}
	a.mu.Lock()
	if a.cur != rec || a.switching {
		// 次の録音の準備中。前の録音の知らせで「準備中」を戻さない
		a.mu.Unlock()
		return
	}
	eff := st
	if a.retrying == 0 && rec.session.Idle() && rec.diarizing && rec.diarizer != "" {
		eff = stateSpeakers
	} else if a.retrying == 0 && rec.session.Idle() {
		// セッションが終わっていれば、遅れて届いた「録音中」などの知らせでも「停止中」にする
		eff = live.StateIdle
	} else if st == live.StateIdle {
		// 古い「停止」の知らせか、保存のあとで再送が始まった。終わればもう一度知らせが来る
		eff = live.StateFinishing
	}
	a.state = eff
	a.backlog = backlog
	if err != nil {
		a.setErrLocked(err.Error())
	}
	if d := rec.session.DroppedSeconds(); eff == live.StateIdle && d >= 0.05 && !rec.dropWarned {
		rec.dropWarned = true
		a.setErrLocked(fmt.Sprintf("処理が追いつかず、入力の音声を約 %.1f 秒取りこぼしました", d))
	}
	quit := eff == live.StateIdle && a.quitting
	a.mu.Unlock()
	a.emitState()
	if quit {
		a.finishQuit(a.ctx, rec)
	}
}

// requestSave は保存が要る変更を記録し、裏で保存します。セッションの知らせの中から呼ぶので、
// 保存先が応答しなくても待ちません(閉じるときに leaveGuard が保存できたかを確かめる)。
func (a *App) requestSave(rec *recording) {
	a.mu.Lock()
	rec.changes++
	start := !rec.saving
	rec.saving = true
	a.mu.Unlock()
	if !start {
		return // 動いている保存が、書き終えたあとにこの変更も書く
	}
	go func() {
		for {
			tried, _ := a.save(rec)
			a.mu.Lock()
			// 書いている間に新しい変更が来ていれば、失敗していてももう一度書く(同じ版は繰り返さない)
			if rec.changes <= tried || rec.discarded {
				rec.saving = false
				a.mu.Unlock()
				return
			}
			a.mu.Unlock()
		}
	}()
}

// saveIfDirty はまだ保存していない変更があるときだけ書きます。停止後に利用者が自動保存の
// ファイルを直していても、変更がなければ終了時などに古い本文で上書きしません。
func (a *App) saveIfDirty(rec *recording) error {
	a.mu.Lock()
	dirty := rec.saveErr != nil || rec.saved < rec.changes
	a.mu.Unlock()
	if !dirty {
		return nil
	}
	return a.autosave(rec)
}

// autosave は Markdown を丸ごと書き直します。失敗したら画面にも出します(同じ理由では 1 回だけ)。
func (a *App) autosave(rec *recording) error {
	_, err := a.save(rec)
	return err
}

// save は autosave の本体です。書こうとした変更の番号も返します。
func (a *App) save(rec *recording) (int, error) {
	rec.saveMu.Lock()
	defer rec.saveMu.Unlock()
	a.mu.Lock()
	discarded := rec.discarded
	gen := rec.changes // 本文を作る前に読む(この番号までの変更は本文に入っている)
	// 順番を待つ間に、ほかの保存がこの版まで書き終えていれば書かない(書いたあとに
	// 利用者が直したファイルを、同じ本文で上書きしない)
	clean := rec.saveErr == nil && rec.saved >= gen
	a.mu.Unlock()
	if discarded || clean {
		return gen, nil
	}
	md := transcript.Markdown(rec.title, rec.session.StartedAt(), rec.session.Segments())
	a.mu.Lock()
	same := rec.written != "" && rec.written == md
	if same {
		// 変更の知らせは来たが、ファイルに最後に書けた本文と同じ(同じ理由での再送の失敗など)。
		// 書き直さない(そのあと利用者が直していれば、それを残す)
		rec.saved = max(rec.saved, gen)
		rec.saveErr = nil
	}
	a.mu.Unlock()
	if same {
		return gen, nil
	}
	moved, err := a.keepUserEdits(rec, md, gen)
	if moved {
		return gen, nil
	}
	if err == nil {
		a.mu.Lock()
		written := rec.written
		a.mu.Unlock()
		// 一時ファイルを書いている間に利用者が直していたら、置き換えずに続きのファイルへ回す
		err = replaceFile(rec.file, []byte(md), a.p.writeFile, func(rename func() error) error {
			if b, rerr := os.ReadFile(rec.file); rerr == nil && string(b) != written {
				return errUserEdited
			}
			return rename()
		})
		if errors.Is(err, errUserEdited) {
			if moved, err = a.keepUserEdits(rec, md, gen); moved {
				return gen, nil
			}
		}
	}
	a.mu.Lock()
	if err == nil {
		rec.written = md
	}
	if err != nil && rec.saveErr == nil {
		rec.leaveWarned = false // 保存できなくなったことは、手放す前にもう一度知らせる
	}
	rec.saveErr = err
	if err == nil {
		rec.saved = max(rec.saved, gen)
	}
	a.mu.Unlock()
	if err == nil {
		return gen, nil
	}
	a.p.logf(a.ctx, "自動保存に失敗しました: %v", err)
	msg := fmt.Sprintf("自動保存に失敗しました(%s): %v", rec.file, err)
	a.mu.Lock()
	changed := a.cur == rec && a.lastErr != msg
	if changed {
		a.setErrLocked(msg)
	}
	a.mu.Unlock()
	if changed {
		a.emitState()
	}
	return gen, err
}

// errUserEdited は自動保存のファイルが書いている間に手で直されたことを表します。
var errUserEdited = errors.New("自動保存のファイルが手で変更されました")

// fileOf は録音の自動保存ファイルです(手で直されたファイルを避けて、途中で変わることがある)。
func (a *App) fileOf(rec *recording) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return rec.file
}

// keepUserEdits は、自動保存のファイルが最後に書いた本文から変わっていたら(利用者が手で直した)、
// 上書きせずに隣の新しいファイルへ続きを書き、以後はそちらに保存します。rec.saveMu を持って呼びます。
func (a *App) keepUserEdits(rec *recording, md string, gen int) (bool, error) {
	a.mu.Lock()
	file, written := rec.file, rec.written
	a.mu.Unlock()
	disk, err := os.ReadFile(file)
	if err != nil || written == "" || string(disk) == written {
		return false, nil // 読めない(消された・保存先の不調)なら、いつもどおり書く
	}
	base := strings.TrimSuffix(filepath.Base(file), ".md") + "_続き"
	next, err := reserveFile(filepath.Dir(file), base, md)
	if err != nil {
		// 続きを置けなくても、直したファイルは上書きしない(保存できていない扱いにして、閉じる前に退避と知らせ)
		return false, fmt.Errorf("%s が手で変更されていたので上書きしませんでした。続きのファイルも作れませんでした: %w", filepath.Base(file), err)
	}
	if fi, err := os.Stat(file); err == nil {
		_ = os.Chmod(next, fi.Mode().Perm()) // 元のファイルより読める人を増やさない
	}
	msg := fmt.Sprintf("%s が手で変更されていたので上書きせず、文字起こしの続きを %s に保存しました", filepath.Base(file), filepath.Base(next))
	a.p.logf(a.ctx, "%s", msg)
	a.mu.Lock()
	rec.file = next
	rec.written = md
	rec.saved = max(rec.saved, gen)
	rec.saveErr = nil
	cur := a.cur == rec
	if cur {
		a.setErrLocked(msg)
	}
	a.mu.Unlock()
	if cur {
		a.emitState()
	}
	return true, nil
}

// replaceFile は path の隣に新しく作った一時ファイルへ書いてから置き換えます。途中で失敗しても
// 元のファイルを壊さず、隣にある利用者のファイル(同じ名前 + .tmp など)にも触りません。
// 置き換えるファイルがあれば、その権限を引き継ぎます(0600 の議事録を他の人に読めるようにしない)。
// commit が nil でなければ、置き換え(rename)を commit の中で行います(取りやめの確認と同じロックの中で)。
func replaceFile(path string, data []byte, write func(string, []byte) error, commit func(func() error) error) error {
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = f.Close()
	if err == nil {
		err = write(tmp, data)
	}
	if err == nil {
		err = os.Chmod(tmp, mode)
	}
	if err == nil {
		rename := func() error { return os.Rename(tmp, path) }
		if commit != nil {
			err = commit(rename)
		} else {
			err = rename()
		}
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// Stop は録音を止めます。送信中の区間は裏で処理を続けます。
func (a *App) Stop() {
	a.mu.Lock()
	if a.state == stateStarting {
		a.stopRequested = true // マイクの準備ができたところで止める
		a.mu.Unlock()
		return
	}
	rec := a.cur
	a.mu.Unlock()
	if rec != nil {
		rec.session.Stop()
	}
}

// Retry は失敗した区間をもう一度送ります。停止後なら、終わるまで次の録音を始められないよう
// 先に「仕上げ中」にしておきます。
func (a *App) Retry(seq int) error {
	a.mu.Lock()
	rec := a.cur
	switch {
	case a.quitting:
		a.mu.Unlock()
		return errors.New("アプリを閉じているところなので、再実行はできません")
	case rec == nil || a.state == stateStarting:
		a.mu.Unlock()
		return errors.New("再実行できる区間がありません")
	}
	a.retrying++
	reserved := a.state == live.StateIdle
	if reserved {
		a.state = live.StateFinishing
	}
	a.mu.Unlock()
	if reserved {
		a.emitState()
	}
	err := rec.session.Retry(seq)
	a.mu.Lock()
	if err == nil {
		rec.leaveWarned = false
		a.forceQuit = false // 期限のあとに再送したなら、次に閉じたときもまた送り終えるのを待つ
	}
	a.retrying--
	settle := a.retrying == 0
	a.mu.Unlock()
	if settle && rec.session.Idle() && !a.diarizing(rec) {
		// 再送が失敗したか、受け付けている間に終わった。状態を確かめ直して「停止中」に戻す
		a.onState(rec, live.StateIdle, 0, nil)
	}
	return err
}

func (a *App) segments() ([]live.Segment, time.Time, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cur == nil {
		return nil, time.Time{}, "", errors.New("まだ文字起こしがありません")
	}
	return a.cur.session.Segments(), a.cur.session.StartedAt(), a.cur.title, nil
}

// CopyTranscript は全文をクリップボードにコピーします。
func (a *App) CopyTranscript() error {
	segs, _, _, err := a.segments()
	if err != nil {
		return err
	}
	return runtime.ClipboardSetText(a.ctx, transcript.Text(segs))
}

// Export はファイルに書き出します。format は "md" / "txt" / "srt"。キャンセルしたら空文字を返します。
func (a *App) Export(format string) (string, error) {
	switch format {
	case "md", "txt", "srt":
	default:
		return "", fmt.Errorf("未対応の形式です: %s", format)
	}
	a.mu.Lock()
	rec := a.cur
	dir := a.settings.SaveDir
	a.mu.Unlock()
	if rec == nil {
		return "", errors.New("まだ文字起こしがありません")
	}
	started := rec.session.StartedAt()
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "書き出し",
		DefaultDirectory: a.usableDir(dir),
		DefaultFilename:  started.Format("2006-01-02_1504") + "_" + safeName(rec.title) + "." + format,
	})
	if err != nil || path == "" {
		return "", err
	}
	return path, a.exportTo(rec, path, format)
}

// exportTo は上限まで待って書き出します。上限を過ぎたら失敗として返し、そのあと書き込みが
// 進んでも置き換えはしません(失敗と知らせたあとで、元のファイルを書き換えない)。
func (a *App) exportTo(rec *recording, path, format string) error {
	var mu sync.Mutex
	abandoned := false
	// 置き換えは、取りやめていないことを確かめたのと同じロックの中で行う
	commit := func(rename func() error) error {
		mu.Lock()
		defer mu.Unlock()
		if abandoned {
			return errSaveTimeout
		}
		return rename()
	}
	err := a.within(func() error { return a.writeExport(rec, path, format, commit) })
	if errors.Is(err, errSaveTimeout) {
		if !mu.TryLock() {
			// ちょうど置き換えている(書き出し先が遅い)。終わったかどうかは、ここでは分からない
			return errors.New("書き出し先が応答しません。書き出しが終わったかどうか、書き出し先のファイルを確かめてください")
		}
		abandoned = true
		mu.Unlock()
	}
	return err
}

// writeExport は書く直前に本文を作ります(ダイアログを開いている間にも区間が確定するため)。
// 自動保存と同じファイルを選んでも古い内容で上書きしないよう、自動保存と順番に書きます。
func (a *App) writeExport(rec *recording, path, format string, commit func(func() error) error) error {
	same := sameFile(path, a.fileOf(rec))
	if same {
		if format != "md" {
			return errors.New("自動保存のファイルには md 以外の形式で書き出せません。別の名前にしてください")
		}
		rec.saveMu.Lock()
		defer rec.saveMu.Unlock()
		// 順番を待つ間に自動保存が別のファイルへ移っていれば、選ばれたファイルへのふつうの書き出しにする
		same = sameFile(path, a.fileOf(rec))
	}
	a.mu.Lock()
	gen := rec.changes // 本文を作る前に読む
	a.mu.Unlock()
	segs := rec.session.Segments()
	var body string
	switch format {
	case "md":
		body = transcript.Markdown(rec.title, rec.session.StartedAt(), segs)
	case "txt":
		body = transcript.Text(segs)
	default:
		body = transcript.SRT(segs)
	}
	if err := replaceFile(path, []byte(body), a.p.writeFile, commit); err != nil {
		return err
	}
	if same {
		// 自動保存のファイルに書けた。自動保存で書いたのと同じに扱う(あとで同じ本文を書き直さない)
		a.mu.Lock()
		rec.written = body
		rec.saved = max(rec.saved, gen)
		rec.saveErr = nil
		a.mu.Unlock()
	}
	return nil
}

func sameFile(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}

// RevealFile は自動保存ファイルを Finder で表示します。
func (a *App) RevealFile() error {
	a.mu.Lock()
	file := ""
	if a.cur != nil {
		file = a.cur.file
	}
	a.mu.Unlock()
	if file == "" {
		return errors.New("まだ保存したファイルがありません")
	}
	return exec.Command("open", "-R", file).Start()
}
