package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"live-transcribe/internal/asr"
	"live-transcribe/internal/config"
	"live-transcribe/internal/filesource"
	"live-transcribe/internal/live"
	"live-transcribe/internal/models"
)

type event struct {
	name string
	data any
}

type harness struct {
	app     *App
	dir     string
	mu      sync.Mutex
	events  []event
	quits   int
	shows   int
	logs    []string
	src     *scriptedSource
	client  *fakeClient
	modelID string
	// diarized は話者分離に渡された音声のサンプル数(呼ばれなければ 0)
	diarized int
	spans    []live.SpeakerSpan
	diarErr  error
}

// scriptedSource は渡した音声を流し、Stop まで無音を流し続ける入力です。
type scriptedSource struct {
	samples  []int16
	startErr error
	// startGate があると、閉じられるまで Start が戻らない(マイク許可待ちの再現)
	startGate chan struct{}
	starts    atomic.Int32
	played    atomic.Bool // 渡した音声を流し終えた
	onFail    func(error)
	stop      chan struct{}
	done      chan struct{}
}

func (s *scriptedSource) Start(on func([]int16), onFail func(error)) error {
	s.starts.Add(1)
	if s.startGate != nil {
		<-s.startGate
	}
	s.onFail = onFail
	if s.startErr != nil {
		return s.startErr
	}
	s.stop, s.done = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(s.done)
		for i := 0; ; i += 160 {
			select {
			case <-s.stop:
				return
			default:
			}
			if i < len(s.samples) {
				on(s.samples[i:min(i+160, len(s.samples))])
			} else {
				s.played.Store(true)
				on(make([]int16, 160))
			}
			if i%8000 == 0 {
				time.Sleep(time.Millisecond)
			}
		}
	}()
	return nil
}

func (s *scriptedSource) Stop() error {
	if s.stop != nil {
		close(s.stop)
		<-s.done
		s.stop = nil
	}
	return nil
}

type fakeClient struct {
	mu   sync.Mutex
	reqs []asr.Request
	err  error
	gate chan struct{} // nil でなければ、閉じられるまで応答を返さない
	// words があると、本文全体を 1 語にした単語の時刻も返す(話者分離のテスト用)
	words bool
}

func (c *fakeClient) Transcribe(ctx context.Context, req asr.Request) (*asr.Result, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, req)
	gate, err := c.gate, c.err
	c.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	res := &asr.Result{Text: "発話 " + req.FileName}
	c.mu.Lock()
	words := c.words
	c.mu.Unlock()
	if words {
		res.Words = []asr.Word{{Word: res.Text, Start: 0.2, End: 1}}
	}
	return res, nil
}

func tone(sec float64) []int16 {
	out := make([]int16, int(sec*16000))
	for i := range out {
		out[i] = int16(4000 * math.Sin(2*math.Pi*200*float64(i)/16000))
	}
	return out
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{dir: t.TempDir(), src: &scriptedSource{}, client: &fakeClient{}}
	p := platform{
		emit: func(_ context.Context, name string, data any) {
			h.mu.Lock()
			h.events = append(h.events, event{name, data})
			h.mu.Unlock()
		},
		quit: func(context.Context) { h.mu.Lock(); h.quits++; h.mu.Unlock() },
		logf: func(_ context.Context, f string, args ...any) {
			h.mu.Lock()
			h.logs = append(h.logs, f)
			h.mu.Unlock()
		},
		newStore: func() (*config.Store, error) {
			return &config.Store{Path: filepath.Join(h.dir, "config", "settings.json")}, nil
		},
		newSource: func(string) live.Source { return h.src },
		newTranscriber: func(id string) (live.Transcriber, error) {
			h.mu.Lock()
			h.modelID = id
			h.mu.Unlock()
			return h.client, nil
		},
		diarize: func(ctx context.Context, id string, pcm []float32) ([]live.SpeakerSpan, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.diarized = len(pcm)
			return h.spans, h.diarErr
		},
		newModels: func() (*models.Store, error) { return &models.Store{Dir: filepath.Join(h.dir, "models")}, nil },
		installed: func(*models.Store, models.Entry) bool { return true },
		convertAudio: func(_ context.Context, in, out string) error {
			b, err := os.ReadFile(in)
			if err != nil {
				return err
			}
			return os.WriteFile(out, b, 0o600)
		},
		// 保存する音声は、変換せずに WAV のまま写す
		encodeAudio: func(_ context.Context, in, out string) error {
			b, err := os.ReadFile(in)
			if err != nil {
				return err
			}
			return os.WriteFile(out, b, 0o600)
		},
		newFileSource: func(path string, onEnd func()) live.Source { return &filesource.Paced{Path: path, OnEnd: onEnd} },
		openAudioFile: func(context.Context) (string, error) { return "", nil },
		quitAfter:     time.Hour,
		cancelGrace:   time.Hour,
		stopWait:      time.Second,
		show:          func(context.Context) { h.mu.Lock(); h.shows++; h.mu.Unlock() },
		reserveFile:   reserveFile,
		writeFile:     func(path string, data []byte) error { return os.WriteFile(path, data, 0o644) },
	}
	h.app = newApp(p)
	h.app.startup(context.Background())
	h.app.settings.SaveDir = filepath.Join(h.dir, "out")
	return h
}

func (h *harness) quitCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.quits
}

func (h *harness) states() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, e := range h.events {
		if e.name == EventState {
			out = append(out, string(e.data.(Status).State))
		}
	}
	return out
}

func (h *harness) waitState(t *testing.T, want live.State) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if h.app.GetStatus().State == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("state %s never reached; events: %v", want, h.states())
}

func (h *harness) waitRequests(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.client.mu.Lock()
		got := len(h.client.reqs)
		h.client.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("client never received %d requests", n)
}

func TestRecordingFlowAutosavesInOrder(t *testing.T) {
	h := newHarness(t)
	h.src.samples = append(append(tone(9), make([]int16, 16000)...), tone(3)...)

	st, err := h.app.Start(` 週次/定例:"A" `, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != live.StateRecording || st.Title != `週次/定例:"A"` {
		t.Errorf("status = %+v", st)
	}
	if base := filepath.Base(st.File); !strings.HasSuffix(base, `_週次_定例_A.md`) || filepath.Dir(st.File) != h.app.settings.SaveDir {
		t.Errorf("file = %s (パスに使えない文字を置き換えること)", st.File)
	}
	if _, err := h.app.Start("二重", 0); err == nil {
		t.Error("starting twice must fail")
	}
	h.mu.Lock()
	if h.modelID != config.DefaultModel {
		t.Errorf("model = %q", h.modelID)
	}
	h.mu.Unlock()

	h.waitRequests(t, 1)                      // 最初の区間が送られ、
	waitFor(t, "音声を流し終える", h.src.played.Load) // 2 つ目の発話も入ってから止める
	h.app.Stop()
	h.waitState(t, live.StateIdle)

	segs := h.app.GetStatus().Segments
	if len(segs) != 2 {
		t.Fatalf("segments = %+v", segs)
	}
	b, err := os.ReadFile(st.File)
	if err != nil {
		t.Fatal(err)
	}
	md := string(b)
	i0 := strings.Index(md, "発話 chunk-00000.wav")
	i1 := strings.Index(md, "発話 chunk-00001.wav")
	if i0 < 0 || i1 < 0 || i0 > i1 || !strings.HasPrefix(md, `# 週次/定例:"A"`) {
		t.Errorf("autosave:\n%s", md)
	}
	got := h.states()
	if got[0] != "starting" || got[1] != "recording" || got[len(got)-1] != "idle" {
		t.Errorf("state events = %v", got)
	}
	h.client.mu.Lock()
	defer h.client.mu.Unlock()
	for _, r := range h.client.reqs {
		if r.Model != config.DefaultModel || r.Language != "ja" {
			t.Errorf("request used %q %q, want the saved settings", r.Model, r.Language)
		}
	}
}

func TestStartFailureLeavesAppIdle(t *testing.T) {
	h := newHarness(t)
	h.src.startErr = errors.New("マイクを開けませんでした")
	if _, err := h.app.Start("", 0); err == nil {
		t.Fatal("want error")
	}
	if st := h.app.GetStatus(); st.State != live.StateIdle || h.app.cur != nil {
		t.Errorf("status = %+v", st)
	}
	if files, _ := os.ReadDir(h.app.settings.SaveDir); len(files) != 0 {
		t.Errorf("開始に失敗したら確保したファイルを消すこと: %v", files)
	}
	h.src.startErr = nil
	if _, err := h.app.Start("", 0); err != nil {
		t.Fatalf("should be able to start again: %v", err)
	}
	if !strings.HasSuffix(h.app.GetStatus().File, "_会議メモ.md") {
		t.Errorf("empty title should fall back: %s", h.app.GetStatus().File)
	}
	h.app.Stop()
	h.waitState(t, live.StateIdle)
}

func TestCloseWhileRecordingWaitsForInFlightThenQuits(t *testing.T) {
	h := newHarness(t)
	h.client.gate = make(chan struct{})
	h.src.samples = tone(9)
	if _, err := h.app.Start("x", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1) // 1 区間が送信中(応答待ち)になってから閉じる
	if h.app.beforeClose(context.Background()) != true {
		t.Fatal("closing while recording must be prevented")
	}
	if h.app.beforeClose(context.Background()) != true {
		t.Fatal("何度閉じても、送信中は終了を待つこと")
	}
	h.waitState(t, live.StateFinishing)
	h.mu.Lock()
	quits := h.quits
	h.mu.Unlock()
	if quits != 0 {
		t.Fatal("must not quit while a segment is in flight")
	}
	close(h.client.gate)
	h.waitState(t, live.StateIdle)
	// 「停止中」を出したあとで終了するので、終了の呼び出しを待つ
	waitFor(t, "終了", func() bool { return h.quitCount() >= 1 })
	if n := h.quitCount(); n != 1 {
		t.Errorf("quits = %d, want 1 after the last segment finished", n)
	}
	if segs := h.app.GetStatus().Segments; len(segs) != 1 || segs[0].Status != live.StatusDone {
		t.Errorf("segments = %+v", segs)
	}
}

func TestCloseWhenIdleIsAllowed(t *testing.T) {
	h := newHarness(t)
	if h.app.beforeClose(context.Background()) {
		t.Error("closing an idle app must not be prevented")
	}
}

func TestUpdateSettingsValidatesAndPersists(t *testing.T) {
	h := newHarness(t)
	in := SettingsInput{Model: " " + models.Transcribe2Nano + " ", Diarizer: models.Sortformer4, Language: "en",
		DeviceID: "dev", SaveDir: "", MinSeconds: 5, MaxSeconds: 20}
	v, err := h.app.UpdateSettings(in)
	if err != nil {
		t.Fatal(err)
	}
	if v.Model != models.Transcribe2Nano || v.Diarize || v.Diarizer != models.Sortformer4 || v.Language != "en" || v.SaveDir == "" {
		t.Errorf("view = %+v (前後の空白を落とし、空の保存先は今の値を残すこと)", v)
	}
	saved, _ := h.app.store.Load()
	if saved.Diarizer != v.Diarizer || saved.Model != v.Model || saved.DeviceID != "dev" || saved.MinSeconds != 5 || saved.Diarize {
		t.Errorf("not persisted: %+v", saved)
	}
	good := SettingsInput{Model: models.Transcribe2, Diarizer: models.Nemotron3Diar, Language: "ja", MinSeconds: 8, MaxSeconds: 25}
	for _, mut := range []func(*SettingsInput){
		func(in *SettingsInput) { in.MinSeconds = 2 },
		func(in *SettingsInput) { in.MinSeconds, in.MaxSeconds = 10, 11 },
		func(in *SettingsInput) { in.MaxSeconds = 121 },
		func(in *SettingsInput) { in.Model = "CohereLabs/cohere-transcribe-2.0" },
		func(in *SettingsInput) { in.Model = models.Nemotron3Diar },
		func(in *SettingsInput) { in.Diarizer = models.Transcribe2 },
		func(in *SettingsInput) { in.Model = "  " },
		func(in *SettingsInput) { in.Language = "" },
	} {
		bad := good
		mut(&bad)
		if _, err := h.app.UpdateSettings(bad); err == nil {
			t.Errorf("%+v should be rejected", bad)
		}
	}
	if got := h.app.GetSettings(); got.Language != "en" || got.Model != models.Transcribe2Nano {
		t.Errorf("rejected input must not change settings: %+v", got)
	}
}

// 設定ファイルに書けなかったら、画面の設定も変えない(次の録音で黙って使わない)。
func TestUpdateSettingsKeepsOldValuesWhenSaveFails(t *testing.T) {
	h := newHarness(t)
	blocker := filepath.Join(h.dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.app.store = &config.Store{Path: filepath.Join(blocker, "settings.json")} // ファイルの下には書けない
	in := SettingsInput{Model: models.Transcribe2Nano, Diarizer: models.Nemotron3Diar, Language: "en", MinSeconds: 8, MaxSeconds: 25}
	if _, err := h.app.UpdateSettings(in); err == nil || !strings.Contains(err.Error(), "保存できませんでした") {
		t.Fatalf("err = %v", err)
	}
	if got := h.app.GetSettings(); got.Model != config.DefaultModel || got.Language != "ja" {
		t.Errorf("settings changed in memory: %+v", got)
	}
}

func TestSameTitleInSameMinuteDoesNotOverwrite(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	first, err := h.app.Start("定例", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)

	h.src.samples = nil // 2 回目は無音だけ
	second, err := h.app.Start("定例", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.app.Stop()
	h.waitState(t, live.StateIdle)

	if first.File == second.File {
		t.Fatalf("同じファイルに保存している: %s", first.File)
	}
	// 同じ分なら _2 を付ける(分をまたいだときは、日時が違うので付かない)
	stamp := func(f string) string { return filepath.Base(f)[:len("2006-01-02_1504")] }
	if stamp(first.File) == stamp(second.File) && !strings.HasSuffix(second.File, "_定例_2.md") {
		t.Errorf("2 回目のファイル名 = %s", second.File)
	}
	b, _ := os.ReadFile(first.File)
	if !strings.Contains(string(b), "発話 chunk-00000.wav") {
		t.Errorf("1 回目の文字起こしが消えた:\n%s", b)
	}
}

func TestStartWhileMicIsStartingIsRejectedAndStopIsHonored(t *testing.T) {
	h := newHarness(t)
	h.src.startGate = make(chan struct{})
	done := make(chan error, 1)
	go func() { _, err := h.app.Start("a", 0); done <- err }()
	h.waitState(t, stateStarting)

	if _, err := h.app.Start("b", 0); err == nil {
		t.Error("マイクの準備中に 2 回目の開始が通った")
	}
	h.app.Stop() // 準備中の停止は、準備ができたところで効く
	close(h.src.startGate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	h.waitState(t, live.StateIdle)
	if n := h.src.starts.Load(); n != 1 {
		t.Errorf("マイクを %d 回開いた", n)
	}
}

func TestCloseWhileMicIsStartingQuitsAfterwards(t *testing.T) {
	h := newHarness(t)
	h.src.startGate = make(chan struct{})
	h.src.startErr = errors.New("許可されませんでした")
	done := make(chan struct{})
	go func() { _, _ = h.app.Start("a", 0); close(done) }()
	h.waitState(t, stateStarting)
	if !h.app.beforeClose(context.Background()) {
		t.Fatal("準備中に閉じたら、準備が終わるまで待つこと")
	}
	close(h.src.startGate)
	<-done
	if h.quitCount() != 1 {
		t.Errorf("quits = %d", h.quitCount())
	}
}

func TestRetryAfterStopKeepsAppBusyUntilSaved(t *testing.T) {
	h := newHarness(t)
	h.client.err = &asr.APIError{Status: 400, Message: "bad"}
	h.src.samples = tone(9)
	st, err := h.app.Start("再送", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	if segs := h.app.GetStatus().Segments; len(segs) != 1 || segs[0].Status != live.StatusFailed {
		t.Fatalf("segments = %+v", segs)
	}

	h.client.mu.Lock()
	h.client.err = nil
	h.client.gate = make(chan struct{})
	h.client.mu.Unlock()
	if err := h.app.Retry(0); err != nil {
		t.Fatal(err)
	}
	h.waitState(t, live.StateFinishing)
	if _, err := h.app.Start("次の会議", 0); err == nil {
		t.Fatal("再送が終わる前に次の録音を始められた")
	}
	close(h.client.gate)
	h.waitState(t, live.StateIdle)
	b, _ := os.ReadFile(st.File)
	if !strings.Contains(string(b), "発話 chunk-00000.wav") {
		t.Errorf("再送の結果が元の会議のファイルに入っていない:\n%s", b)
	}
}

func TestCloseTimeoutCancelsSavesAndQuits(t *testing.T) {
	h := newHarness(t)
	h.app.p.quitAfter = 50 * time.Millisecond
	h.app.p.cancelGrace = 50 * time.Millisecond
	h.client.gate = make(chan struct{}) // 応答は返ってこない
	h.src.samples = tone(9)
	st, err := h.app.Start("時間切れ", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	if !h.app.beforeClose(context.Background()) {
		t.Fatal("closing while busy must be prevented")
	}
	// 期限で打ち切った区間はまだ再送できるので、終了を取りやめて知らせる
	waitFor(t, "再送できる区間の知らせ", func() bool { return strings.Contains(h.app.GetStatus().Error, "まだ再実行できます") })
	time.Sleep(100 * time.Millisecond)
	if n := h.quitCount(); n != 0 {
		t.Fatalf("再送できる音声を残したまま終了した (quits=%d)", n)
	}
	b, _ := os.ReadFile(st.File)
	if !strings.Contains(string(b), "文字起こしに失敗") {
		t.Errorf("打ち切った区間を失敗として保存すること:\n%s", b)
	}
	if h.app.beforeClose(context.Background()) {
		t.Error("知らせたあとは、もう一度閉じれば待たずに終了できること")
	}
}

func TestSourceFailureStopsRecordingWithError(t *testing.T) {
	h := newHarness(t)
	if _, err := h.app.Start("抜けた", 0); err != nil {
		t.Fatal(err)
	}
	h.src.onFail(errors.New("入力デバイスが止まりました"))
	h.waitState(t, live.StateIdle)
	if st := h.app.GetStatus(); !strings.Contains(st.Error, "入力デバイスが止まりました") {
		t.Errorf("error = %q", st.Error)
	}
}

func TestAutosaveFailureIsReported(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	h.app.p.writeFile = func(string, []byte) error { return errors.New("ディスクがいっぱいです") } // 書き込みを失敗させる
	if _, err := h.app.Start("保存失敗", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	if e := h.app.GetStatus().Error; !strings.Contains(e, "自動保存に失敗しました") {
		t.Errorf("error = %q", e)
	}
}

func TestStartUsesSavedServerAndModel(t *testing.T) {
	h := newHarness(t)
	in := SettingsInput{Model: models.Transcribe2Nano, Diarizer: models.Nemotron3Diar,
		Language: "ja", SaveDir: h.app.settings.SaveDir, MinSeconds: 8, MaxSeconds: 25}
	if _, err := h.app.UpdateSettings(in); err != nil {
		t.Fatal(err)
	}
	h.src.samples = tone(9)
	if _, err := h.app.Start("ローカル", 0); err != nil {
		t.Fatalf("API キーなどの準備なしで始められること: %v", err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	h.mu.Lock()
	if h.modelID != models.Transcribe2Nano {
		t.Errorf("model = %q", h.modelID)
	}
	h.mu.Unlock()
	h.client.mu.Lock()
	defer h.client.mu.Unlock()
	r := h.client.reqs[0]
	if r.Model != models.Transcribe2Nano || r.Language != "ja" {
		t.Errorf("request = %q %q", r.Model, r.Language)
	}
}

// stuckClient は打ち切られても応答を返さないサーバーです(期限で区間を確定できるかを見る)。
type stuckClient struct{ calls atomic.Int32 }

func (c *stuckClient) Transcribe(context.Context, asr.Request) (*asr.Result, error) {
	c.calls.Add(1)
	select {}
}

// stuckSource は Stop が戻ってこない入力です。
type stuckSource struct{ scriptedSource }

func (s *stuckSource) Stop() error { select {} }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s にならなかった", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCloseDeadlineSettlesSegmentsEvenIfServerIgnoresCancel(t *testing.T) {
	h := newHarness(t)
	h.app.p.quitAfter = 30 * time.Millisecond
	h.app.p.cancelGrace = 30 * time.Millisecond
	c := &stuckClient{}
	h.app.p.newTranscriber = func(string) (live.Transcriber, error) { return c, nil }
	h.src.samples = tone(9)
	st, err := h.app.Start("固まったサーバー", 0)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "送信開始", func() bool { return c.calls.Load() > 0 })
	h.app.beforeClose(context.Background())
	waitFor(t, "再送できる区間の知らせ", func() bool { return strings.Contains(h.app.GetStatus().Error, "まだ再実行できます") })
	if h.app.beforeClose(context.Background()) {
		t.Error("知らせたあとは、もう一度閉じれば終了できること")
	}
	b, _ := os.ReadFile(st.File)
	if !strings.Contains(string(b), "文字起こしに失敗") || !strings.Contains(string(b), abortReason) {
		t.Errorf("結果の出ない区間を打ち切りとして保存すること:\n%s", b)
	}
}

func TestCloseKeepsAppOpenWhenFinalSaveFails(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	h.client.gate = make(chan struct{})
	h.app.p.writeFile = func(string, []byte) error { return errors.New("ディスクがいっぱいです") } // 書き込みを失敗させる
	if _, err := h.app.Start("最後の保存", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	if !h.app.beforeClose(context.Background()) {
		t.Fatal("送信中は閉じるのを止めること")
	}
	close(h.client.gate)
	h.waitState(t, live.StateIdle)
	waitFor(t, "退避の知らせ", func() bool { return strings.Contains(h.app.GetStatus().Error, "recovered") })
	if n := h.quitCount(); n != 0 {
		t.Fatalf("保存できないまま終了した (quits=%d)", n)
	}
	matches, _ := filepath.Glob(filepath.Join(h.dir, "config", "recovered", "*.md"))
	if len(matches) != 1 {
		t.Fatalf("退避ファイル = %v", matches)
	}
	if b, _ := os.ReadFile(matches[0]); !strings.Contains(string(b), "発話 chunk-00000.wav") {
		t.Errorf("退避ファイルに文字起こしがない:\n%s", b)
	}
	if h.app.beforeClose(context.Background()) {
		t.Error("退避したあとは、もう一度閉じれば終了できること")
	}
}

func TestStartAndRetryAreRefusedWhileQuitting(t *testing.T) {
	h := newHarness(t)
	h.client.gate = make(chan struct{})
	h.src.samples = tone(9)
	if _, err := h.app.Start("終了中", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.beforeClose(context.Background())
	if _, err := h.app.Start("次", 0); err == nil || !strings.Contains(err.Error(), "閉じている") {
		t.Errorf("Start err = %v", err)
	}
	if err := h.app.Retry(0); err == nil || !strings.Contains(err.Error(), "閉じている") {
		t.Errorf("Retry err = %v", err)
	}
	close(h.client.gate)
	waitFor(t, "終了", func() bool { return h.quitCount() == 1 })
}

func TestStaleIdleEventDoesNotShowIdleWhileBusy(t *testing.T) {
	h := newHarness(t)
	h.client.gate = make(chan struct{})
	h.src.samples = tone(9)
	if _, err := h.app.Start("古い知らせ", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateFinishing)
	rec := h.app.cur
	h.app.onState(rec, live.StateIdle, 0, nil) // 送信中なのに「停止」の知らせが届いた
	if s := h.app.GetStatus().State; s != live.StateFinishing {
		t.Fatalf("state = %s, want finishing", s)
	}
	if _, err := h.app.Start("次", 0); err == nil {
		t.Fatal("送信中に次の録音を始められた")
	}
	close(h.client.gate)
	h.waitState(t, live.StateIdle)
}

func TestShutdownDoesNotHangOnStuckMic(t *testing.T) {
	h := newHarness(t)
	h.app.p.stopWait = 50 * time.Millisecond
	src := &stuckSource{}
	h.app.p.newSource = func(string) live.Source { return src }
	st, err := h.app.Start("止まらないマイク", 0)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { h.app.shutdown(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown がマイクの停止で固まった")
	}
	if _, err := os.Stat(st.File); err != nil {
		t.Errorf("保存ファイルがない: %v", err)
	}
}

func TestExportToAutosaveFileOnlyAsMarkdown(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	st, err := h.app.Start("書き出し", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	rec := h.app.cur
	if err := h.app.exportTo(rec, st.File, "txt"); err == nil {
		t.Error("自動保存のファイルを txt で上書きできてしまう")
	}
	if err := h.app.exportTo(rec, st.File, "md"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(st.File); !strings.Contains(string(b), "発話 chunk-00000.wav") {
		t.Errorf("md の書き出しで中身が変わった:\n%s", b)
	}
	other := filepath.Join(h.dir, "out.srt")
	if err := h.app.exportTo(rec, other, "srt"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(other); !strings.Contains(string(b), "-->") {
		t.Errorf("srt の中身:\n%s", b)
	}
}

func TestCloseWithStuckMicStillQuitsAtDeadline(t *testing.T) {
	h := newHarness(t)
	h.app.p.quitAfter = 50 * time.Millisecond
	h.app.p.cancelGrace = 20 * time.Millisecond
	src := &stuckSource{}
	src.samples = tone(9)
	h.app.p.newSource = func(string) live.Source { return src }
	st, err := h.app.Start("止まらないマイク", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	done := make(chan bool)
	go func() { done <- h.app.beforeClose(context.Background()) }()
	select {
	case prevented := <-done:
		if !prevented {
			t.Fatal("録音中は閉じるのを止めること")
		}
	case <-time.After(time.Second):
		t.Fatal("beforeClose がマイクの停止で固まった")
	}
	waitFor(t, "終了", func() bool { return h.quitCount() == 1 })
	if b, _ := os.ReadFile(st.File); !strings.Contains(string(b), "発話 chunk-00000.wav") {
		t.Errorf("終了前に保存していない:\n%s", b)
	}
}

func TestCloseWhenStoppedWithFailedSegmentsWarnsOnce(t *testing.T) {
	h := newHarness(t)
	h.client.err = &asr.APIError{Status: 400, Message: "bad"}
	h.src.samples = tone(9)
	if _, err := h.app.Start("失敗あり", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	if !h.app.beforeClose(context.Background()) {
		t.Fatal("再送できる区間があるのに、知らせずに閉じた")
	}
	if e := h.app.GetStatus().Error; !strings.Contains(e, "1 件") || !strings.Contains(e, "もう一度閉じると") {
		t.Errorf("error = %q", e)
	}
	if h.app.beforeClose(context.Background()) {
		t.Error("知らせたあとは、もう一度閉じれば終了できること")
	}
}

func TestCloseWhenStoppedWithUnsavedTextSavesToRecovered(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	h.app.p.writeFile = func(string, []byte) error { return errors.New("ディスクがいっぱいです") } // 書き込みを失敗させる
	if _, err := h.app.Start("保存できない", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	if !h.app.beforeClose(context.Background()) {
		t.Fatal("保存できていない文字起こしがあるのに、知らせずに閉じた")
	}
	if e := h.app.GetStatus().Error; !strings.Contains(e, "recovered") {
		t.Errorf("error = %q", e)
	}
	matches, _ := filepath.Glob(filepath.Join(h.dir, "config", "recovered", "*.md"))
	if len(matches) != 1 {
		t.Fatalf("退避ファイル = %v", matches)
	}
	if b, _ := os.ReadFile(matches[0]); !strings.Contains(string(b), "発話 chunk-00000.wav") {
		t.Errorf("退避ファイルに文字起こしがない:\n%s", b)
	}
}

func TestStartWithUnsavedOrFailedPreviousAsksFirst(t *testing.T) {
	h := newHarness(t)
	h.client.err = &asr.APIError{Status: 400, Message: "bad"}
	h.src.samples = tone(9)
	first, err := h.app.Start("前の会議", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	h.client.mu.Lock()
	h.client.err = nil
	h.client.mu.Unlock()

	// 画面が失敗に気づいていなくても(discardFailed=false)、Go 側で一度止める
	if _, err := h.app.Start("次の会議", 0); err == nil || !strings.Contains(err.Error(), "まだ再実行できます") {
		t.Fatalf("err = %v", err)
	}
	if st := h.app.GetStatus(); st.File != first.File {
		t.Fatalf("前の録音が手放された: %s", st.File)
	}
	// もう一度押せば始められる
	if st, err := h.app.Start("次の会議", 0); err != nil || st.File == first.File {
		t.Fatalf("2 回目の開始: %v %s", err, st.File)
	}
	h.waitRequests(t, 2)
	h.app.Stop()
	h.waitState(t, live.StateIdle)

	// 画面で破棄を確かめたとき(discardFailed=true)は、すぐ始める
	h.client.mu.Lock()
	h.client.err = &asr.APIError{Status: 400, Message: "bad"}
	h.client.mu.Unlock()
	if _, err := h.app.Start("3 つ目", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 3)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	if _, err := h.app.Start("4 つ目", 1); err != nil {
		t.Fatalf("破棄を確かめたのに始められない: %v", err)
	}
}

func TestOldRecordingEventsDoNotUndoStarting(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	if _, err := h.app.Start("前", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	old := h.app.cur
	// 次の録音の保存ファイルを作るところで止める(画面の録音はまだ前の録音のまま)
	gate, reached := make(chan struct{}), make(chan struct{})
	h.app.p.reserveFile = func(dir, base, initial string) (string, error) {
		close(reached)
		<-gate
		return reserveFile(dir, base, initial)
	}
	done := make(chan error)
	go func() { _, err := h.app.Start("次", 0); done <- err }()
	<-reached
	if h.app.cur != old {
		t.Fatal("この時点では、画面の録音はまだ前の録音のはず")
	}
	h.app.onState(old, live.StateIdle, 0, nil) // 前の録音から遅れて届いた「停止」
	if s := h.app.GetStatus().State; s != stateStarting {
		t.Fatalf("前の録音の知らせで準備中が戻った: %s", s)
	}
	if _, err := h.app.Start("割り込み", 0); err == nil {
		t.Fatal("準備中に 2 つ目の録音を始められた")
	}
	close(gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStateEventsCarryIncreasingRevAndRecording(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	if _, err := h.app.Start("番号", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	h.mu.Lock()
	defer h.mu.Unlock()
	var last int64
	segEvents := 0
	for _, e := range h.events {
		switch e.name {
		case EventState:
			d := e.data.(Status)
			if d.Rev <= last {
				t.Errorf("rev が増えていない: %d → %d", last, d.Rev)
			}
			last = d.Rev
		case EventSegment:
			d, ok := e.data.(SegmentEvent)
			if !ok {
				t.Fatalf("区間の知らせに録音番号が付いていない: %T", e.data)
			}
			if d.Rec != 1 || d.Rev == 0 {
				t.Errorf("区間の知らせ: %+v", d)
			}
			segEvents++
		}
	}
	if segEvents < 2 { // 送信中と確定の 2 回
		t.Errorf("区間の知らせが %d 件しかない", segEvents)
	}
}

func TestCloseDeadlineWhileFileCreationHangsStillQuits(t *testing.T) {
	h := newHarness(t)
	h.app.p.quitAfter = 30 * time.Millisecond
	h.app.p.cancelGrace = 10 * time.Millisecond
	h.app.p.reserveFile = func(string, string, string) (string, error) { select {} } // 保存先が応答しない
	go func() { _, _ = h.app.Start("固まる保存先", 0) }()
	waitFor(t, "準備中", func() bool { return h.app.GetStatus().State == stateStarting })
	if !h.app.beforeClose(context.Background()) {
		t.Fatal("準備中は閉じるのを止めること")
	}
	waitFor(t, "終了", func() bool { return h.quitCount() == 1 })
	// 終了の処理がもう一度閉じる判定を呼んでも、止めない(macOS の runtime.Quit はそうする)
	if h.app.beforeClose(context.Background()) {
		t.Error("期限を過ぎたあとは閉じられること")
	}
}

func TestConcurrentIdleNoticesDoNotSkipTheWarning(t *testing.T) {
	h := newHarness(t)
	h.client.err = &asr.APIError{Status: 400, Message: "bad"}
	h.src.samples = tone(9)
	if _, err := h.app.Start("同時", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	rec := h.app.cur
	h.app.mu.Lock()
	h.app.quitting = true // 閉じる操作を受けて待っているところ
	h.app.mu.Unlock()
	var wg sync.WaitGroup
	for range 4 { // 再送の完了の知らせが同時にいくつも届く
		wg.Add(1)
		go func() { defer wg.Done(); h.app.finishQuit(context.Background(), rec) }()
	}
	wg.Wait()
	if n := h.quitCount(); n != 0 {
		t.Fatalf("知らせを出す前に終了した (quits=%d)", n)
	}
	if !strings.Contains(h.app.GetStatus().Error, "まだ再実行できます") {
		t.Errorf("error = %q", h.app.GetStatus().Error)
	}
	h.mu.Lock()
	shows := h.shows
	h.mu.Unlock()
	if shows == 0 {
		t.Error("知らせるときにウィンドウを前に出すこと")
	}
}

func TestStartBlocksWhenMoreFailedThanConfirmed(t *testing.T) {
	h := newHarness(t)
	h.client.err = &asr.APIError{Status: 400, Message: "bad"}
	h.src.samples = append(append(tone(9), make([]int16, 16000)...), tone(9)...)
	if _, err := h.app.Start("2 件失敗", 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "音声を流し終える", h.src.played.Load)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	if n := h.app.cur.session.RetryableFailed(); n != 2 {
		t.Fatalf("RetryableFailed = %d", n)
	}
	// 画面では 1 件しか見えていなかった(破棄を確かめたのは 1 件)
	if _, err := h.app.Start("次", 1); err == nil || !strings.Contains(err.Error(), "2 件") {
		t.Fatalf("err = %v", err)
	}
}

func TestExportFailureKeepsExistingFile(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	st, err := h.app.Start("書き出し失敗", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	dir := t.TempDir()
	dst := filepath.Join(dir, "会議.txt")
	neighbor := dst + ".tmp" // 利用者がたまたま置いていたファイル
	_ = os.WriteFile(dst, []byte("元の内容"), 0o644)
	_ = os.WriteFile(neighbor, []byte("隣のファイル"), 0o644)
	if err := h.app.exportTo(h.app.cur, dst, "txt"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(neighbor); string(b) != "隣のファイル" {
		t.Errorf("隣のファイルを書き換えた: %q", b)
	}
	if err := os.Chmod(dir, 0o555); err != nil { // 書き込みを失敗させる
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	before, _ := os.ReadFile(dst)
	if err := h.app.exportTo(h.app.cur, dst, "srt"); err == nil {
		t.Fatal("書き込めないのに成功した")
	}
	if after, _ := os.ReadFile(dst); string(after) != string(before) {
		t.Errorf("失敗した書き出しで元のファイルが変わった")
	}
	_ = st
}

// 保存先が応答しなくなっても、閉じる期限は効き、本文は退避先に残して知らせる。
func TestCloseDeadlineWithHungSaveDirStillQuits(t *testing.T) {
	h := newHarness(t)
	h.app.p.quitAfter = 50 * time.Millisecond
	h.app.p.cancelGrace = 10 * time.Millisecond
	h.app.p.stopWait = 100 * time.Millisecond
	hang := make(chan struct{})                                           // 最後まで開けない(開けると、片付け中のフォルダに書き込んでしまう)
	h.app.p.writeFile = func(string, []byte) error { <-hang; return nil } // 保存先が応答しない
	h.client.gate = make(chan struct{})                                   // 文字起こしの返事も来ない
	h.src.samples = append(append(tone(9), make([]int16, 16000)...), tone(9)...)
	if _, err := h.app.Start("保存先が固まる", 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "音声を流し終える", h.src.played.Load)
	if !h.app.beforeClose(context.Background()) {
		t.Fatal("録音中は閉じるのを止めること")
	}
	// 期限で打ち切り、保存できていない本文は退避して知らせる(終了はまだしない)
	waitFor(t, "知らせ", func() bool { return strings.Contains(h.app.GetStatus().Error, "まだ再実行できます") })
	if h.quitCount() != 0 {
		t.Fatal("知らせる前に終了した")
	}
	done := make(chan bool, 1)
	go func() { done <- h.app.beforeClose(context.Background()) }()
	select {
	case prevent := <-done:
		if prevent {
			t.Error("2 回目に閉じたら終了できること")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("2 回目に閉じても応答しない")
	}
}

// 最後の本文を書いている途中で保存先が止まったら、閉じる前に退避して知らせる。
func TestCloseWhenLastSaveHangsSavesToRecovered(t *testing.T) {
	h := newHarness(t)
	h.app.p.stopWait = 100 * time.Millisecond
	hang := make(chan struct{}) // 最後まで開けない(開けると、片付け中のフォルダに書き込んでしまう)
	h.src.samples = tone(9)
	h.app.p.writeFile = func(string, []byte) error { <-hang; return nil } // ここから保存先が応答しない
	if _, err := h.app.Start("最後の保存", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	if !h.app.beforeClose(context.Background()) {
		t.Fatal("保存できていない本文があるのに、知らせずに閉じた")
	}
	msg := h.app.GetStatus().Error
	if !strings.Contains(msg, "recovered") {
		t.Fatalf("error = %q", msg)
	}
	dir := filepath.Join(filepath.Dir(h.app.store.Path), "recovered")
	files, _ := os.ReadDir(dir)
	if len(files) != 1 {
		t.Fatalf("退避先のファイル: %v", files)
	}
	b, _ := os.ReadFile(filepath.Join(dir, files[0].Name()))
	if !strings.Contains(string(b), "発話 chunk-00000.wav") {
		t.Errorf("退避した本文に文字起こしがない: %s", b)
	}
}

// 前の録音の保存先が応答しなくなっても、次の録音の自動保存は止まらない。
func TestHungSaveOfPreviousRecordingDoesNotBlockNext(t *testing.T) {
	h := newHarness(t)
	h.app.p.stopWait = 100 * time.Millisecond
	hang := make(chan struct{}) // 最後まで開けない(開けると、片付け中のフォルダに書き込んでしまう)
	h.app.p.writeFile = func(p string, b []byte) error {
		if strings.Contains(p, "一つ目") {
			<-hang
		}
		return os.WriteFile(p, b, 0o644)
	}
	h.src.samples = tone(9)
	if _, err := h.app.Start("一つ目", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	if _, err := h.app.Start("二つ目", 0); err == nil || !strings.Contains(err.Error(), "recovered") {
		t.Fatalf("保存できていない本文を退避して知らせること: %v", err)
	}
	h.src = &scriptedSource{samples: tone(9)}
	h.app.p.newSource = func(string) live.Source { return h.src }
	st, err := h.app.Start("二つ目", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 2)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	b, _ := os.ReadFile(st.File)
	if !strings.Contains(string(b), "発話 chunk-00000.wav") {
		t.Errorf("次の録音の文字起こしが保存されていない:\n%s", b)
	}
}

// 期限のあと、知らせを用意している間に閉じても、知らせる前に終了しない。
func TestCloseWhileDeadlineGuardRunsWaits(t *testing.T) {
	h := newHarness(t)
	h.app.mu.Lock()
	h.app.forceQuit, h.app.forceQuitRec, h.app.guarding = true, nil, true
	h.app.mu.Unlock()
	if !h.app.beforeClose(context.Background()) {
		t.Error("知らせを用意している間に閉じられた")
	}
	h.app.mu.Lock()
	h.app.guarding = false
	h.app.mu.Unlock()
	if h.app.beforeClose(context.Background()) {
		t.Error("知らせたあとは閉じられること")
	}
}

// 書き出しが上限を過ぎて失敗と返したあと、書き込みが進んでも元のファイルを置き換えない。
func TestTimedOutExportDoesNotReplaceFileLater(t *testing.T) {
	h := newHarness(t)
	h.app.p.stopWait = 100 * time.Millisecond
	h.src.samples = tone(9)
	if _, err := h.app.Start("書き出し", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	dst := filepath.Join(t.TempDir(), "議事録.txt")
	_ = os.WriteFile(dst, []byte("元の議事録"), 0o644)
	release := make(chan struct{})
	wrote := make(chan struct{})
	h.app.p.writeFile = func(p string, b []byte) error {
		if strings.Contains(p, "議事録.txt") {
			<-release // 書き出し先が一時的に応答しない
			defer close(wrote)
		}
		return os.WriteFile(p, b, 0o644)
	}
	if err := h.app.exportTo(h.app.cur, dst, "txt"); !errors.Is(err, errSaveTimeout) {
		t.Fatalf("err = %v", err)
	}
	close(release)
	<-wrote
	time.Sleep(50 * time.Millisecond)
	if b, _ := os.ReadFile(dst); string(b) != "元の議事録" {
		t.Errorf("失敗と返したあとで書き換えた: %q", b)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(dst), ".*.tmp")); len(left) != 0 {
		t.Errorf("一時ファイルが残った: %v", left)
	}
}

// 保存先が応答しなくても、録音開始は「準備中」のまま固まらない。
func TestStartWithHungSaveDirFailsInsteadOfHanging(t *testing.T) {
	h := newHarness(t)
	h.app.p.stopWait = 100 * time.Millisecond
	h.app.p.reserveFile = func(string, string, string) (string, error) { select {} }
	_, err := h.app.Start("固まる保存先", 0)
	if err == nil || !strings.Contains(err.Error(), "応答しません") {
		t.Fatalf("err = %v", err)
	}
	if s := h.app.GetStatus().State; s != live.StateIdle {
		t.Errorf("state = %s", s)
	}
}

// 壊れた設定ファイルでも、起動前(Wails の ctx がない)に落ちず、デフォルトで起動して知らせる。
func TestBrokenSettingsFileDoesNotCrashBeforeStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	_ = os.WriteFile(path, []byte(`{"model": "x",}`), 0o600)
	p := defaultPlatform()
	p.newStore = func() (*config.Store, error) { return &config.Store{Path: path}, nil }
	a := newApp(p)
	a.loadSettings(context.Background()) // 直す前は runtime.LogErrorf が log.Fatalf で終了していた
	if !strings.Contains(a.GetStatus().Error, "設定ファイルを読めなかった") {
		t.Errorf("error = %q", a.GetStatus().Error)
	}
	if a.GetSettings().Model == "" {
		t.Error("デフォルトの設定で起動すること")
	}
}

// 停止後に利用者が自動保存のファイルを直しても、変更がなければ終了時に古い本文で上書きしない。
func TestShutdownDoesNotOverwriteUserEditsWhenNothingChanged(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	st, err := h.app.Start("手で直す", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	waitFor(t, "保存", func() bool {
		h.app.mu.Lock()
		defer h.app.mu.Unlock()
		return h.app.cur.saved >= h.app.cur.changes && !h.app.cur.saving
	})
	_ = os.WriteFile(st.File, []byte("# 手で直した議事録\n"), 0o644)
	h.app.shutdown(context.Background())
	if b, _ := os.ReadFile(st.File); string(b) != "# 手で直した議事録\n" {
		t.Errorf("終了時に利用者の修正を上書きした:\n%s", b)
	}
}

// 書き出しで既存のファイルを置き換えても、そのファイルの権限を広げない。
func TestExportKeepsPermissionsOfReplacedFile(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	if _, err := h.app.Start("権限", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	dst := filepath.Join(t.TempDir(), "秘密の議事録.md")
	_ = os.WriteFile(dst, []byte("old"), 0o600)
	if err := h.app.exportTo(h.app.cur, dst, "md"); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(dst)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o", fi.Mode().Perm())
	}
}

// macOS の runtime.Quit は閉じる判定をもう一度呼ぶ。終了の確かめが自分の終了を止めない。
func TestFinishQuitIsNotBlockedByItsOwnGuard(t *testing.T) {
	h := newHarness(t)
	reCheck := make(chan bool, 1)
	h.app.p.quit = func(ctx context.Context) { reCheck <- h.app.beforeClose(ctx) }
	h.app.mu.Lock()
	h.app.quitting, h.app.forceQuit = true, true
	h.app.mu.Unlock()
	h.app.finishQuit(context.Background(), nil)
	select {
	case prevent := <-reCheck:
		if prevent {
			t.Error("終了の途中で、自分の確かめが終了を止めた")
		}
	case <-time.After(time.Second):
		t.Fatal("終了しなかった")
	}
}

// 裏の保存と閉じる前の保存が同じ版で重なっても、2 回は書かない(1 回目のあとに
// 利用者が直したファイルを、2 回目が古い本文で上書きしない)。
func TestSameVersionIsNotWrittenTwiceWhenSavesOverlap(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	if _, err := h.app.Start("重なる保存", 0); err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	rec := h.app.cur
	waitFor(t, "保存", func() bool {
		h.app.mu.Lock()
		defer h.app.mu.Unlock()
		return rec.saved >= rec.changes && !rec.saving
	})
	var mu sync.Mutex
	writes := 0
	release := make(chan struct{})
	h.app.p.writeFile = func(p string, b []byte) error {
		mu.Lock()
		writes++
		first := writes == 1
		mu.Unlock()
		if first {
			<-release // 1 回目は遅い保存先
		}
		return os.WriteFile(p, b, 0o644)
	}
	h.app.mu.Lock()
	rec.changes++    // 保存の要る変更が 1 つ来た
	rec.written = "" // 本文も変わった(前に書いた本文とは違う)
	h.app.mu.Unlock()
	done := make(chan struct{}, 2)
	go func() { _, _ = h.app.save(rec); done <- struct{}{} }()
	waitFor(t, "1 回目の書き込み", func() bool { mu.Lock(); defer mu.Unlock(); return writes == 1 })
	// 2 回目は前の判定を通らずにすぐ保存の順番を待つ(待つ前に 1 回目が終わっても、ロックの中で確かめる)
	go func() { _, _ = h.app.save(rec); done <- struct{}{} }()
	time.Sleep(50 * time.Millisecond)
	close(release)
	<-done
	<-done
	mu.Lock()
	defer mu.Unlock()
	if writes != 1 {
		t.Errorf("同じ版を %d 回書いた", writes)
	}
}

// 変更の知らせが来ても本文が前と同じなら(同じ理由で再送に失敗したなど)、書き直さない。
// 停止後に利用者が直したファイルを、同じ本文で上書きしない。
func TestUnchangedTextIsNotRewritten(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	st, err := h.app.Start("同じ本文", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	rec := h.app.cur
	waitFor(t, "保存", func() bool {
		h.app.mu.Lock()
		defer h.app.mu.Unlock()
		return rec.saved >= rec.changes && !rec.saving
	})
	_ = os.WriteFile(st.File, []byte("# 手で直した議事録\n"), 0o644)
	h.app.mu.Lock()
	rec.changes++ // 本文の変わらない知らせ
	h.app.mu.Unlock()
	if _, err := h.app.save(rec); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(st.File); string(b) != "# 手で直した議事録\n" {
		t.Errorf("本文が同じなのに書き直した:\n%s", b)
	}
	h.app.mu.Lock()
	defer h.app.mu.Unlock()
	if rec.saved < rec.changes {
		t.Error("書かずに済んだ変更を未保存のままにした")
	}
}

// 自動保存に失敗したあと、同じファイルへ書き出せたら、閉じるときに同じ本文で書き直さない
// (書き出したあとに利用者が直したファイルを残す)。
func TestExportToAutosaveFileCountsAsSaved(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	fail := true
	var mu sync.Mutex
	h.app.p.writeFile = func(p string, b []byte) error {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return errors.New("書き込めません")
		}
		return os.WriteFile(p, b, 0o644)
	}
	st, err := h.app.Start("書き出しで保存", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	rec := h.app.cur
	waitFor(t, "保存の失敗", func() bool {
		h.app.mu.Lock()
		defer h.app.mu.Unlock()
		return rec.saveErr != nil && !rec.saving
	})
	mu.Lock()
	fail = false // 保存先が戻った
	mu.Unlock()
	if err := h.app.exportTo(rec, st.File, "md"); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(st.File, []byte("# 手で直した議事録\n"), 0o644)
	if h.app.beforeClose(context.Background()) {
		t.Fatal("閉じるのを止めた")
	}
	if b, _ := os.ReadFile(st.File); string(b) != "# 手で直した議事録\n" {
		t.Errorf("書き出したあとの手修正を、閉じるときに上書きした:\n%s", b)
	}
}

// 作ったばかりのファイルと同じ本文になるだけなら(空の結果だけなど)、書き直さない。
func TestInitialFileIsNotRewrittenWithSameText(t *testing.T) {
	h := newHarness(t)
	st, err := h.app.Start("作ったまま", 0)
	if err != nil {
		t.Fatal(err)
	}
	rec := h.app.cur
	b, _ := os.ReadFile(st.File)
	h.app.mu.Lock()
	initial := rec.written
	h.app.mu.Unlock()
	if string(b) != initial {
		t.Fatalf("作った本文を覚えていない: %q / %q", b, initial)
	}
	h.app.Stop()
	h.waitState(t, live.StateIdle)
}

// 停止後に利用者が自動保存のファイルを直していたら、再送などで本文が変わっても上書きしない。
// 続きは隣の新しいファイルに書き、そのことを知らせる。
func TestUserEditedAutosaveFileIsNotOverwritten(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	st, err := h.app.Start("手で直した", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	rec := h.app.cur
	waitFor(t, "保存", func() bool {
		h.app.mu.Lock()
		defer h.app.mu.Unlock()
		return rec.saved >= rec.changes && !rec.saving
	})
	_ = os.WriteFile(st.File, []byte("# 手で直した議事録\n"), 0o644)
	h.app.mu.Lock()
	rec.changes++
	rec.written += "x" // 本文が変わった(再送の結果などで)ことにする
	h.app.mu.Unlock()
	// ファイルの中身は written とも違う
	if _, err := h.app.save(rec); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(st.File); string(b) != "# 手で直した議事録\n" {
		t.Errorf("手で直したファイルを上書きした:\n%s", b)
	}
	got := h.app.GetStatus()
	if got.File == st.File || !strings.Contains(got.File, "_続き") {
		t.Fatalf("続きのファイル = %q", got.File)
	}
	if b, _ := os.ReadFile(got.File); !strings.Contains(string(b), "# 手で直した") || !strings.Contains(string(b), "**[") {
		t.Errorf("続きのファイルに本文がない:\n%s", b)
	}
	if !strings.Contains(got.Error, "手で変更されていた") {
		t.Errorf("知らせがない: %q", got.Error)
	}
}

// 手で直したファイルの続きを置けなくても(_続き の名前を使い切った)、直したファイルは上書きせず、
// 保存できていない扱いにする(閉じる前に退避して知らせる)。
func TestUserEditedFileIsKeptWhenContinuationCannotBeCreated(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	st, err := h.app.Start("使い切り", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	rec := h.app.cur
	waitFor(t, "保存", func() bool {
		h.app.mu.Lock()
		defer h.app.mu.Unlock()
		return rec.saved >= rec.changes && !rec.saving
	})
	base := strings.TrimSuffix(st.File, ".md") + "_続き"
	_ = os.WriteFile(base+".md", nil, 0o644)
	for i := 2; i < 1000; i++ {
		_ = os.WriteFile(fmt.Sprintf("%s_%d.md", base, i), nil, 0o644)
	}
	_ = os.WriteFile(st.File, []byte("# 手で直した議事録\n"), 0o644)
	h.app.mu.Lock()
	rec.changes++
	rec.written += "x"
	h.app.mu.Unlock()
	if _, err := h.app.save(rec); err == nil {
		t.Fatal("続きを置けなかったのに、保存できたことにした")
	}
	if b, _ := os.ReadFile(st.File); string(b) != "# 手で直した議事録\n" {
		t.Errorf("手で直したファイルを上書きした:\n%s", b)
	}
	h.app.mu.Lock()
	defer h.app.mu.Unlock()
	if rec.saveErr == nil {
		t.Error("保存できていない扱いになっていない")
	}
}

// 一時ファイルを書いている間に利用者がファイルを直したら、置き換えずに続きのファイルへ書く。
func TestEditDuringAutosaveWriteIsKept(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(9)
	st, err := h.app.Start("書いている間", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.waitRequests(t, 1)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	rec := h.app.cur
	waitFor(t, "保存", func() bool {
		h.app.mu.Lock()
		defer h.app.mu.Unlock()
		return rec.saved >= rec.changes && !rec.saving
	})
	h.app.p.writeFile = func(p string, b []byte) error {
		_ = os.WriteFile(st.File, []byte("# 書いている間に直した\n"), 0o644) // 利用者がエディタで保存した
		return os.WriteFile(p, b, 0o644)
	}
	// 前回このアプリが書いた本文がファイルにあり、そこから本文が変わった(書く前の確かめは通る)
	_ = os.WriteFile(st.File, []byte("# 前回の本文\n"), 0o644)
	h.app.mu.Lock()
	rec.changes++
	rec.written = "# 前回の本文\n"
	h.app.mu.Unlock()
	if _, err := h.app.save(rec); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(st.File); string(b) != "# 書いている間に直した\n" {
		t.Errorf("書いている間の手修正を上書きした:\n%s", b)
	}
	if got := h.app.GetStatus().File; !strings.Contains(got, "_続き") {
		t.Errorf("続きのファイルに移っていない: %q", got)
	}
}

// マイクの準備中に利用者が書き足したファイルは、開始に失敗しても消さない。
func TestStartFailureKeepsFileEditedDuringPreparation(t *testing.T) {
	h := newHarness(t)
	h.src.startGate = make(chan struct{})
	h.src.startErr = errors.New("マイクの使用が許可されていません")
	errc := make(chan error, 1)
	go func() { _, err := h.app.Start("準備中に追記", 0); errc <- err }()
	var file string
	waitFor(t, "ファイル作成", func() bool { file = h.app.GetStatus().File; return file != "" })
	_ = os.WriteFile(file, []byte("# 準備中に追記\n\n議題メモ\n"), 0o644)
	close(h.src.startGate)
	if err := <-errc; err == nil {
		t.Fatal("開始に失敗するはず")
	}
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), "議題メモ") {
		t.Errorf("書き足したファイルを消した: %v", err)
	}
}
