package live

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"live-transcribe/internal/asr"
	"live-transcribe/internal/audio"
)

// fakeSource は渡した音声を 10ms ずつ流してから止まる入力です。
type fakeSource struct {
	samples []int16
	done    chan struct{}
	onFail  func(error)
}

func (f *fakeSource) Start(on func([]int16), onFail func(error)) error {
	f.done = make(chan struct{})
	f.onFail = onFail
	go func() {
		defer close(f.done)
		for i := 0; i < len(f.samples); i += 160 {
			on(f.samples[i:min(i+160, len(f.samples))])
			if i%16000 == 0 {
				time.Sleep(time.Millisecond) // チャネルがあふれないように少し譲る
			}
		}
	}()
	return nil
}

func (f *fakeSource) Stop() error { <-f.done; return nil }

type fakeClient struct {
	mu       sync.Mutex
	calls    int
	failOnce map[string]bool
}

func (c *fakeClient) Transcribe(_ context.Context, req asr.Request) (*asr.Result, error) {
	c.mu.Lock()
	c.calls++
	fail := c.failOnce[req.FileName]
	delete(c.failOnce, req.FileName)
	c.mu.Unlock()
	if fail {
		return nil, &asr.APIError{Status: 429, Message: "rate limited"}
	}
	if req.Language != "ja" || req.Model != asr.ModelTranscribe2 {
		return nil, &asr.APIError{Status: 400, Message: "bad params"}
	}
	// 後ろの区間ほど早く返して、順番が入れ替わっても困らないことを確かめる
	if strings.HasSuffix(req.FileName, "00000.wav") {
		time.Sleep(30 * time.Millisecond)
	}
	return &asr.Result{
		Text:  "text " + req.FileName,
		Words: []asr.Word{{Word: "w", Start: 0.5, End: 1.0}},
	}, nil
}

func tone(sec float64) []int16 {
	out := make([]int16, int(sec*16000))
	for i := range out {
		out[i] = int16(4000 * math.Sin(2*math.Pi*200*float64(i)/16000))
	}
	return out
}

func silence(sec float64) []int16 { return make([]int16, int(sec*16000)) }

func concat(parts ...[]int16) []int16 {
	var out []int16
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestSessionTranscribesChunksInOrderWithOffsets(t *testing.T) {
	src := &fakeSource{samples: concat(tone(9), silence(1), silence(12), tone(9), silence(1), tone(3))}
	client := &fakeClient{failOnce: map[string]bool{"chunk-00002.wav": true}}

	var mu sync.Mutex
	var states []State
	idle := make(chan struct{})
	s := New(Config{
		Model: asr.ModelTranscribe2, Language: "ja",
		Backoff: func(int) time.Duration { return time.Millisecond },
	}, src, client, Events{
		OnState: func(st State, _ int, _ error) {
			mu.Lock()
			states = append(states, st)
			mu.Unlock()
			if st == StateIdle {
				close(idle)
			}
		},
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	select {
	case <-idle:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not finish")
	}

	segs := s.Segments()
	// 0: 発話 9s+間, 1: 無音だけ(送らない), 2: 発話 9s+間(1 回 429 のあと成功), 3: 末尾の発話
	if len(segs) != 3 {
		t.Fatalf("got %d segments: %+v", len(segs), segs)
	}
	for i, seg := range segs {
		if seg.Status != StatusDone {
			t.Errorf("segment %d status=%s err=%s", seg.Seq, seg.Status, seg.Error)
		}
		if i > 0 && seg.Start < segs[i-1].End-0.001 {
			t.Errorf("segments overlap or out of order: %+v", segs)
		}
		if len(seg.Words) != 1 || math.Abs(seg.Words[0].Start-(seg.Start+0.5)) > 1e-6 {
			t.Errorf("word timestamps not offset: seg %d start=%.2f words=%+v", seg.Seq, seg.Start, seg.Words)
		}
	}
	if segs[0].Seq != 0 || segs[1].Seq != 2 || segs[1].Attempts != 2 {
		t.Errorf("unexpected seq/attempts: %+v", segs)
	}
	if client.calls != 4 {
		t.Errorf("calls = %d, want 4 (3 区間 + リトライ 1 回)", client.calls)
	}
	mu.Lock()
	defer mu.Unlock()
	if states[0] != StateRecording || states[len(states)-1] != StateIdle {
		t.Errorf("states = %v", states)
	}
	if s.DroppedSeconds() != 0 {
		t.Errorf("dropped %.2fs of audio", s.DroppedSeconds())
	}
	_ = audio.DefaultSegmenterConfig
}

func TestSessionFailedSegmentCanBeRetried(t *testing.T) {
	src := &fakeSource{samples: tone(3)}
	client := &fakeClient{}
	idle := make(chan struct{}, 4)
	s := New(Config{Model: asr.ModelTranscribe2, Language: "en", MaxAttempts: 1}, src, client, Events{
		OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				idle <- struct{}{}
			}
		},
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	<-idle
	segs := s.Segments()
	if len(segs) != 1 || segs[0].Status != StatusFailed {
		t.Fatalf("want one failed segment (400 は再試行しない): %+v", segs)
	}
	s.cfg.Language = "ja"
	if err := s.Retry(segs[0].Seq); err != nil {
		t.Fatal(err)
	}
	<-idle
	if got := s.Segments()[0]; got.Status != StatusDone || got.Text == "" {
		t.Fatalf("retry failed: %+v", got)
	}
}

type slowClient struct{ delay time.Duration }

func (c slowClient) Transcribe(ctx context.Context, req asr.Request) (*asr.Result, error) {
	select {
	case <-time.After(c.delay):
		return &asr.Result{Text: req.FileName}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// 停止したあとも、送信中・未送信の区間は最後まで処理されること(終了時に取りこぼさない)。
func TestStopFinishesInFlightSegments(t *testing.T) {
	src := &fakeSource{samples: concat(tone(9), silence(1), tone(9), silence(1), tone(4))}
	idle := make(chan struct{})
	s := New(Config{Model: asr.ModelTranscribe2, Language: "ja", Workers: 1}, src, slowClient{300 * time.Millisecond}, Events{
		OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				close(idle)
			}
		},
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	select {
	case <-idle:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not finish")
	}
	segs := s.Segments()
	if len(segs) != 3 {
		t.Fatalf("got %d segments", len(segs))
	}
	for _, seg := range segs {
		if seg.Status != StatusDone {
			t.Errorf("segment %d left %s", seg.Seq, seg.Status)
		}
	}
}

type flakyClient struct {
	mu    sync.Mutex
	times []time.Time
}

func (c *flakyClient) Transcribe(context.Context, asr.Request) (*asr.Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.times = append(c.times, time.Now())
	if len(c.times) == 1 {
		return nil, &asr.APIError{Status: 500, Message: "model is loading"}
	}
	return &asr.Result{Text: "ok"}, nil
}

// サーバーの 500 はバックオフを待ってから送り直すこと。
func TestServerErrorIsRetriedAfterBackoff(t *testing.T) {
	client := &flakyClient{}
	idle := make(chan struct{})
	s := New(Config{Backoff: func(int) time.Duration { return 300 * time.Millisecond }},
		&fakeSource{samples: tone(3)}, client, Events{OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				close(idle)
			}
		}})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	<-idle
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.times) != 2 {
		t.Fatalf("calls = %d", len(client.times))
	}
	if gap := client.times[1].Sub(client.times[0]); gap < 290*time.Millisecond {
		t.Errorf("retried after %v, want ≥ backoff (300ms)", gap)
	}
}

func TestRetryRejectsSegmentsThatAreNotFailed(t *testing.T) {
	idle := make(chan struct{})
	s := New(Config{}, &fakeSource{samples: tone(3)}, &flakyClient{times: []time.Time{{}}}, Events{
		OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				close(idle)
			}
		},
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	<-idle
	if err := s.Retry(0); err == nil {
		t.Error("a done segment must not be retried")
	}
	if err := s.Retry(99); err == nil {
		t.Error("an unknown segment must not be retried")
	}
}

// gatedSource は gate が閉じられるまで Start が戻らない入力です(マイクの許可ダイアログ待ちの再現)。
// 戻ったあとも Stop されるまで音声を流し続ける。
type gatedSource struct {
	gate     chan struct{}
	startErr error
	mu       sync.Mutex
	stops    int
	quit     chan struct{}
}

func (g *gatedSource) Start(on func([]int16), _ func(error)) error {
	<-g.gate
	if g.startErr != nil {
		return g.startErr
	}
	g.mu.Lock()
	g.quit = make(chan struct{})
	quit := g.quit
	g.mu.Unlock()
	go func() {
		for {
			select {
			case <-quit:
				return
			default:
				on(make([]int16, 160)) // Stop のあとに届いても落ちないこと
				time.Sleep(time.Millisecond)
			}
		}
	}()
	return nil
}

func (g *gatedSource) Stop() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stops++
	if g.quit != nil {
		close(g.quit)
		g.quit = nil
	}
	return nil
}

// マイクの準備中に止められたら、準備ができたところでマイクを閉じ、落ちずに idle になること。
func TestStopWhileSourceIsStarting(t *testing.T) {
	for _, startErr := range []error{nil, errMicDenied} {
		src := &gatedSource{gate: make(chan struct{}), startErr: startErr}
		idle := make(chan struct{}, 1)
		s := New(Config{}, src, &fakeClient{}, Events{OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				idle <- struct{}{}
			}
		}})
		started := make(chan error, 1)
		go func() { started <- s.Start() }()
		time.Sleep(20 * time.Millisecond)
		s.Stop() // アプリの終了処理などから
		close(src.gate)
		if err := <-started; err != startErr {
			t.Errorf("Start = %v, want %v", err, startErr)
		}
		select {
		case <-idle:
		case <-time.After(5 * time.Second):
			t.Fatalf("idle にならない (startErr=%v)", startErr)
		}
		s.Stop()
		if startErr == nil {
			src.mu.Lock()
			if src.quit != nil {
				t.Error("準備中に止められたら、開いたマイクを閉じること")
			}
			src.mu.Unlock()
		}
		if !s.Idle() {
			t.Error("Idle() = false")
		}
	}
}

var errMicDenied = &asr.APIError{Status: 403, Message: "denied"}

// 期限切れのときは、結果が出ていない区間を失敗にして画面にも知らせる。
func TestFailPendingMarksOnlyPendingSegments(t *testing.T) {
	client := &holdClient{release: make(chan struct{})}
	var mu sync.Mutex
	var events []Segment
	s := New(Config{}, &fakeSource{samples: concat(tone(9), silence(1), tone(9), silence(1))}, client, Events{
		OnSegment: func(seg Segment) { mu.Lock(); events = append(events, seg); mu.Unlock() },
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(s.Segments()) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	s.FailPending("打ち切り")
	for _, seg := range s.Segments() {
		if seg.Status != StatusFailed || seg.Error != "打ち切り" {
			t.Errorf("segment %d = %s %q", seg.Seq, seg.Status, seg.Error)
		}
	}
	mu.Lock()
	n := 0
	for _, e := range events {
		if e.Status == StatusFailed {
			n++
		}
	}
	mu.Unlock()
	if n != 2 {
		t.Errorf("failed events = %d, want 2", n)
	}
	// 送信中の区間は、応答が返るまで再送させない(同じ区間を二重に送らない)
	if err := s.Retry(0); err == nil {
		t.Error("送信中の区間を再送できてしまう")
	}
	s.Stop()
	s.Cancel()
	close(client.release)
}

// holdClient は release が閉じられるか打ち切られるまで応答しない。
type holdClient struct{ release chan struct{} }

func (c *holdClient) Transcribe(ctx context.Context, _ asr.Request) (*asr.Result, error) {
	select {
	case <-c.release:
		return &asr.Result{Text: "ok"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestRefusedDestinationIsNotRetried(t *testing.T) {
	if retryable(asr.CheckBaseURL("http://192.168.1.10:8000")) {
		t.Error("この Mac の外の送り先は、何度送っても同じなので再送しないこと")
	}
}

type emptyClient struct{}

func (emptyClient) Transcribe(context.Context, asr.Request) (*asr.Result, error) {
	return &asr.Result{Text: "  "}, nil
}

func TestEmptyResultForClearSpeechKeepsAudioForRetry(t *testing.T) {
	idle := make(chan struct{})
	s := New(Config{}, &fakeSource{samples: concat(tone(9), silence(1))}, emptyClient{}, Events{
		OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				close(idle)
			}
		},
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	<-idle
	segs := s.Segments()
	if len(segs) != 1 || segs[0].Status != StatusFailed || segs[0].Error != emptyResult {
		t.Fatalf("segments = %+v", segs)
	}
	if n := s.RetryableFailed(); n != 1 {
		t.Errorf("RetryableFailed = %d, want 1", n)
	}
}

func TestFailPendingKeepsFinishedSegments(t *testing.T) {
	s := New(Config{}, &fakeSource{}, &fakeClient{}, Events{})
	s.segments[0] = &Segment{Seq: 0, Status: StatusDone, Text: "確定"}
	s.segments[1] = &Segment{Seq: 1, Status: StatusPending}
	s.segments[2] = &Segment{Seq: 2, Status: StatusFailed, Error: "前の失敗"}
	s.FailPending("打ち切り")
	got := s.Segments()
	if got[0].Status != StatusDone || got[0].Text != "確定" {
		t.Errorf("確定した区間が変わった: %+v", got[0])
	}
	if got[1].Status != StatusFailed || got[1].Error != "打ち切り" {
		t.Errorf("未完了の区間: %+v", got[1])
	}
	if got[2].Error != "前の失敗" {
		t.Errorf("失敗済みの区間の理由が変わった: %+v", got[2])
	}
}

// countingHold は release まで応答せず、送られた回数を区間ごとに数える。
type countingHold struct {
	release chan struct{}
	mu      sync.Mutex
	calls   map[string]int
}

func (c *countingHold) Transcribe(ctx context.Context, req asr.Request) (*asr.Result, error) {
	c.mu.Lock()
	c.calls[req.FileName]++
	c.mu.Unlock()
	select {
	case <-c.release:
		return &asr.Result{Text: "ok " + req.FileName}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// 送信待ちの区間を期限で「失敗」にして再送したあと、列に残った元の送信が二重に送ったり上書きしたりしない。
func TestQueuedSegmentRetriedAfterFailPendingIsNotSentTwice(t *testing.T) {
	client := &countingHold{release: make(chan struct{}), calls: map[string]int{}}
	idle := make(chan struct{})
	var once sync.Once
	s := New(Config{}, &fakeSource{samples: concat(tone(9), silence(1), tone(9), silence(1))}, client, Events{
		OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				once.Do(func() { close(idle) })
			}
		},
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(s.Segments()) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	s.Stop()
	s.FailPending("打ち切り") // 区間 0 は送信中、区間 1 は列で待っている
	if err := s.Retry(1); err != nil {
		t.Fatalf("列で待っている区間は再送できること: %v", err)
	}
	close(client.release)
	<-idle
	for _, seg := range s.Segments() {
		if seg.Seq == 1 && (seg.Status != StatusDone || seg.Text != "ok chunk-00001.wav") {
			t.Errorf("再送の結果が上書きされた: %+v", seg)
		}
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if n := client.calls["chunk-00001.wav"]; n != 1 {
		t.Errorf("区間 1 を %d 回送った", n)
	}
}

// 物音だけ(はっきりした発話ではない)の区間に文字が返らなければ、失敗にせず終える。
func TestEmptyResultForWeakSoundIsDone(t *testing.T) {
	sine := func(rms, sec float64) []int16 {
		out := make([]int16, int(sec*16000))
		for i := range out {
			out[i] = int16(rms * math.Sqrt2 * math.Sin(2*math.Pi*180*float64(i)/16000))
		}
		return out
	}
	idle := make(chan struct{})
	// 環境音 RMS 120 のあとに RMS 240 の音: 送る(1.5 倍を超える)が、はっきりした発話(2.5 倍)ではない
	s := New(Config{}, &fakeSource{samples: concat(sine(120, 2), sine(240, 9), sine(120, 1))}, emptyClient{}, Events{
		OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				close(idle)
			}
		},
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	<-idle
	segs := s.Segments()
	if len(segs) == 0 {
		t.Fatal("弱い音の区間も送ること")
	}
	for _, seg := range segs {
		if seg.Status != StatusDone {
			t.Errorf("物音だけの区間が失敗になった: %+v", seg)
		}
	}
}

// hangingStopSource は音声を流し終えたあと、Stop が戻らない入力です(マイクの停止が固まった)。
type hangingStopSource struct{ fakeSource }

func (h *hangingStopSource) Stop() error { <-h.done; select {} }

// マイクの停止が戻らなくても、録れた分(最後の区切り前の発話)を送る。
func TestStopFlushesBufferedSpeechWhenMicStopHangs(t *testing.T) {
	client := &fakeClient{}
	idle := make(chan struct{})
	src := &hangingStopSource{fakeSource{samples: concat(tone(4), silence(0.2))}} // 区切りの最短より短い発話
	s := New(Config{StopTimeout: 50 * time.Millisecond}, src, client, Events{
		OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				close(idle)
			}
		},
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	<-src.done
	s.Stop()
	select {
	case <-idle:
	case <-time.After(5 * time.Second):
		t.Fatal("マイクの停止が固まると、送り終わらない")
	}
	segs := s.Segments()
	client.mu.Lock()
	calls := client.calls
	client.mu.Unlock()
	if len(segs) != 1 || calls != 1 {
		t.Fatalf("録れた発話を送っていない: calls=%d %+v", calls, segs)
	}
}

// concurrencyClient は同時に処理している数の最大を数える。
type concurrencyClient struct {
	mu        sync.Mutex
	now, peak int
	fail      bool
}

func (c *concurrencyClient) Transcribe(ctx context.Context, req asr.Request) (*asr.Result, error) {
	c.mu.Lock()
	c.now++
	c.peak = max(c.peak, c.now)
	fail := c.fail
	c.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	c.mu.Lock()
	c.now--
	c.mu.Unlock()
	if fail {
		return nil, &asr.APIError{Status: 400, Message: "bad"}
	}
	return &asr.Result{Text: "ok"}, nil
}

// 手動の再送も、手元のモデルに同時に送らない(Workers 本まで)。
func TestRetriesRespectWorkerLimit(t *testing.T) {
	client := &concurrencyClient{fail: true}
	var mu sync.Mutex
	idleCount := 0
	s := New(Config{}, &fakeSource{samples: concat(tone(9), silence(1), tone(9), silence(1), tone(9), silence(1))}, client, Events{
		OnState: func(st State, _ int, _ error) {
			if st == StateIdle {
				mu.Lock()
				idleCount++
				mu.Unlock()
			}
		},
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	waitIdle := func(n int) {
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			c := idleCount
			mu.Unlock()
			if c >= n && s.Idle() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("終わらない")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitIdle(1)
	client.mu.Lock()
	client.fail, client.peak = false, 0
	client.mu.Unlock()
	for _, seg := range s.Segments() {
		if err := s.Retry(seg.Seq); err != nil {
			t.Fatal(err)
		}
	}
	waitIdle(2)
	if client.peak != 1 {
		t.Errorf("再送を同時に %d 本送った", client.peak)
	}
}

type slowPermissionSource struct{ fakeSource }

func (p *slowPermissionSource) Start(on func([]int16), onFail func(error)) error {
	time.Sleep(300 * time.Millisecond) // 初回のマイク許可ダイアログを待っている
	return p.fakeSource.Start(on, onFail)
}

// マイクの許可を待った時間は、区間の時刻(開始時刻)に入れない。
func TestStartTimeExcludesPermissionWait(t *testing.T) {
	src := &slowPermissionSource{fakeSource{samples: tone(1)}}
	s := New(Config{}, src, &fakeClient{}, Events{})
	before := time.Now()
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	<-src.done
	if got := s.StartedAt().Sub(before); got < 250*time.Millisecond {
		t.Errorf("開始時刻が許可待ちの前のまま(押してから %v)", got)
	}
	s.Stop()
}
