// Package live はマイク入力を区切って文字起こしサーバーに送り、結果を順に返すセッションです。
package live

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"live-transcribe/internal/asr"
	"live-transcribe/internal/audio"
)

// Source は 16kHz モノラル S16 の音声を流す入力です。
type Source interface {
	// Start は onSamples を音声スレッドから呼びます。onSamples はブロックしません。
	// デバイスが外れるなどして入力が勝手に止まったときは onFail を 1 回呼びます(Stop で止めたときは呼ばない)。
	Start(onSamples func([]int16), onFail func(error)) error
	Stop() error
}

// PacedSource は、受け手が追いつくまで待てる入力です(音声ファイルの取り込み)。
// push は受け取ったら true、セッションが閉じていたら false を返します。待つあいだはブロックします。
type PacedSource interface {
	Source
	StartPaced(push func([]int16) bool, onFail func(error)) error
}

// Transcriber は文字起こしのエンジンです(テストで差し替える)。
type Transcriber interface {
	Transcribe(ctx context.Context, req asr.Request) (*asr.Result, error)
}

type Status string

const (
	StatusPending Status = "pending"
	StatusDone    Status = "done"
	StatusFailed  Status = "failed"
)

// Segment は画面に出す 1 区間です。
type Segment struct {
	Seq      int        `json:"seq"`
	Start    float64    `json:"start"` // セッション開始からの秒
	End      float64    `json:"end"`
	WallTime time.Time  `json:"wallTime"`
	Status   Status     `json:"status"`
	Text     string     `json:"text"`
	Words    []asr.Word `json:"words,omitempty"` // 時刻はセッション開始からの秒に直してある
	// Utterances は話者を分けたあとの、話者ごとの発言です(分ける前や、分けられなかったときは空)
	Utterances []Utterance `json:"utterances,omitempty"`
	Error      string      `json:"error,omitempty"`
	Attempts   int         `json:"attempts"`
	// Rev は区間が変わるたびに増える番号。画面は古い知らせで新しい状態を上書きしない
	Rev int `json:"rev"`
}

// emptyResult は発話のある区間に文字が返ってこなかったときの理由です。音声を残して再送できるようにします。
const emptyResult = "音声はありましたが、文字が返ってきませんでした(物音だけなら無視してかまいません)"

type State string

const (
	StateRecording State = "recording"
	StateFinishing State = "finishing" // 録音は止めたが、送信中のチャンクが残っている
	StateIdle      State = "idle"
)

// Events は UI に知らせるためのコールバックです。nil のものは呼ばれません。
type Events struct {
	OnSegment func(Segment)
	OnLevel   func(audio.Level)
	OnState   func(state State, backlog int, err error)
}

type Config struct {
	Model     string
	Language  string
	Segmenter audio.SegmenterConfig
	// Workers は同時に送る区間の数。手元のサーバーは 1 本ずつ処理するので、デフォルトは 1。
	// 手動の再送もこの数に含める
	Workers int
	// StopTimeout はマイクの停止を待つ上限。過ぎたら待たずに、録れた分を区切って送る。0 なら 2 秒
	StopTimeout time.Duration
	// MaxAttempts は 1 チャンクあたりの最大試行回数
	MaxAttempts int
	// Backoff は n 回目の失敗後の待ち時間
	Backoff func(attempt int) time.Duration
	// Tap は区切りに渡すのと同じ音声を、同じ順で受け取ります(録音全体の話者分離に使う)。
	// 区切りと同じ時間軸なので、区間の時刻と話者の時刻がずれません
	Tap func([]int16)
	// PacedBacklog は PacedSource から読むとき、送信待ちがこの数を超えたら読むのを待ちます(0 なら 2)
	PacedBacklog int
}

type Session struct {
	cfg    Config
	src    Source
	client Transcriber
	ev     Events

	startedAt time.Time
	gotAudio  bool // 最初の音声が届いたか。届いた時刻から開始時刻を決め直す
	ctx       context.Context
	cancel    context.CancelFunc

	samples chan []int16
	// pushMu は samples を閉じるのと音声スレッドの送信がぶつからないようにする
	pushMu    sync.RWMutex
	closed    bool
	closeOnce sync.Once
	jobs      chan int
	sendSem   chan struct{}  // 同時に送る数(Workers)の上限
	wg        sync.WaitGroup // ワーカー
	readerWG  sync.WaitGroup

	mu       sync.Mutex
	segments map[int]*Segment
	audioBuf map[int][]int16 // 送信が終わるまで(失敗時はリトライ用に)音声を持つ
	sending  map[int]bool    // いま送信している区間。FailPending で「失敗」にしても、終わるまで再送させない
	clear    map[int]bool    // はっきりした発話のある区間。文字が返らなければ失敗にする
	inFlight int
	stopped  bool
	drained  bool // 停止後、残りの音声をすべて区切って送り出した
	dropped  int
	speakers []SpeakerSpan // 話者分離の結果。あとから文字起こしが終わった区間にも使う
}

func New(cfg Config, src Source, client Transcriber, ev Events) *Session {
	if cfg.Workers <= 0 {
		cfg.Workers = 1
	}
	if cfg.StopTimeout <= 0 {
		cfg.StopTimeout = 2 * time.Second
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 4
	}
	if cfg.Backoff == nil {
		cfg.Backoff = func(n int) time.Duration { return time.Duration(1<<n) * time.Second }
	}
	if cfg.Segmenter.SampleRate == 0 {
		cfg.Segmenter = audio.DefaultSegmenterConfig()
	}
	if cfg.PacedBacklog <= 0 {
		cfg.PacedBacklog = 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Session{
		cfg: cfg, src: src, client: client, ev: ev,
		ctx: ctx, cancel: cancel,
		// 約 30 秒分のバッファ(10ms コールバック想定)。あふれたら数えて知らせる
		samples: make(chan []int16, 3000),
		// 送信待ちの区間番号。サーバーが止まっていても区切りが詰まらないよう十分に取る(数十時間分)
		jobs:     make(chan int, 1<<16),
		sendSem:  make(chan struct{}, cfg.Workers),
		segments: map[int]*Segment{},
		audioBuf: map[int][]int16{},
		sending:  map[int]bool{},
		clear:    map[int]bool{},
	}
}

func (s *Session) StartedAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startedAt
}

// Start は録音と送信を始めます。
// Start より先に Stop されていたら、何も始めずに戻ります。
func (s *Session) Start() error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.startedAt = time.Now()
	// Stop の drain が Wait するより前に数えておく(同じロックの中で)
	s.wg.Add(s.cfg.Workers)
	s.readerWG.Add(1)
	s.mu.Unlock()
	for range s.cfg.Workers {
		go s.worker()
	}
	go s.reader(audio.NewSegmenter(s.cfg.Segmenter))

	onFail := func(err error) { go s.stop(err) }
	var err error
	if ps, ok := s.src.(PacedSource); ok {
		err = ps.StartPaced(s.pushWait, onFail)
	} else {
		err = s.src.Start(s.push, onFail)
	}
	if err != nil {
		s.mu.Lock()
		s.stopped = true // このあと Stop されても何もしない
		s.mu.Unlock()
		s.drain()
		s.Cancel()
		return err
	}
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	if stopped {
		// マイクの準備中(許可ダイアログ待ちなど)に止められた。開いたマイクをすぐ閉じる
		_ = s.src.Stop()
		return nil
	}
	s.emitState(StateRecording, nil)
	return nil
}

// drain は入力を閉じ、残りを区切って送り終えるまで待ちます。何度呼んでも 1 回だけ動きます。
func (s *Session) drain() {
	s.closeOnce.Do(func() {
		s.pushMu.Lock()
		s.closed = true
		close(s.samples)
		s.pushMu.Unlock()
		s.readerWG.Wait()
		close(s.jobs)
		s.wg.Wait()
	})
}

// push は音声スレッドから呼ばれる。ブロックしない。閉じたあとに届いた音声は捨てる。
func (s *Session) push(p []int16) {
	s.pushMu.RLock()
	defer s.pushMu.RUnlock()
	if s.closed {
		return
	}
	s.mu.Lock()
	if !s.gotAudio {
		// 初回のマイク許可を待っていた間を、区間の時刻に入れない(最初の音声の頭を開始時刻にする)
		s.gotAudio = true
		s.startedAt = time.Now().Add(-time.Duration(float64(len(p)) / float64(s.cfg.Segmenter.SampleRate) * float64(time.Second)))
	}
	s.mu.Unlock()
	select {
	case s.samples <- p:
	default:
		s.mu.Lock()
		s.dropped += len(p)
		s.mu.Unlock()
	}
}

// pushWait は PacedSource から呼ばれます。送信待ちが多いあいだと、受け口が埋まっているあいだは待ちます。
// 止めたあとは false を返します(待っていても戻ります)。
func (s *Session) pushWait(p []int16) bool {
	for {
		s.mu.Lock()
		stopped, backlog := s.stopped, s.inFlight
		s.mu.Unlock()
		if stopped {
			return false
		}
		if backlog <= s.cfg.PacedBacklog {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.pushMu.RLock()
	defer s.pushMu.RUnlock()
	if s.closed {
		return false
	}
	s.mu.Lock()
	if !s.gotAudio {
		s.gotAudio = true
		s.startedAt = time.Now()
	}
	s.mu.Unlock()
	s.samples <- p // 区切りが読み進めるので、閉じる前に必ず空く
	return true
}

func (s *Session) reader(seg *audio.Segmenter) {
	defer s.readerWG.Done()
	lastLevel := time.Time{}
	for p := range s.samples {
		if s.cfg.Tap != nil {
			s.cfg.Tap(p)
		}
		for _, c := range seg.Write(p) {
			s.enqueue(c)
		}
		if s.ev.OnLevel != nil && time.Since(lastLevel) > 80*time.Millisecond {
			lastLevel = time.Now()
			s.ev.OnLevel(seg.LastLevel())
		}
	}
	for _, c := range seg.Flush() {
		s.enqueue(c)
	}
}

func (s *Session) enqueue(c audio.Chunk) {
	rate := s.cfg.Segmenter.SampleRate
	if !c.HasSpeech {
		return // 無音だけの区間は送らない
	}
	seg := &Segment{
		Seq:      c.Seq,
		Start:    c.StartSeconds(rate),
		End:      c.EndSeconds(rate),
		WallTime: s.StartedAt().Add(time.Duration(c.StartSeconds(rate) * float64(time.Second))),
		Status:   StatusPending,
		Rev:      1,
	}
	s.mu.Lock()
	s.segments[c.Seq] = seg
	s.audioBuf[c.Seq] = c.Samples
	s.clear[c.Seq] = c.Confident
	s.inFlight++
	snap := *seg
	s.mu.Unlock()
	s.emitSegment(snap)
	s.jobs <- c.Seq
}

func (s *Session) worker() {
	defer s.wg.Done()
	for seq := range s.jobs {
		s.process(seq, true)
	}
}

// process は 1 区間を送ります。fromQueue は送信待ちの列から取り出したとき。
// 列で待つ間に「失敗」で確定した区間(終了の期限)や、もう一方(列と再送)が送っている・送り終えた区間は送らない。
func (s *Session) process(seq int, fromQueue bool) {
	s.mu.Lock()
	seg := s.segments[seq]
	if s.sending[seq] || seg.Status != StatusPending {
		s.inFlight--
		backlog, stopped := s.inFlight, s.stopped
		s.mu.Unlock()
		if stopped {
			s.emitStateBacklog(StateFinishing, backlog, nil)
		}
		return
	}
	samples := s.audioBuf[seq]
	start := seg.Start
	s.sending[seq] = true
	clear := s.clear[seq]
	s.mu.Unlock()
	// 列と再送を合わせて Workers 本までにする(手元のモデルに同時に投げない)
	s.sendSem <- struct{}{}
	defer func() { <-s.sendSem }()
	s.mu.Lock()
	ctx := s.ctx // 待っている間に打ち切られていれば、すぐ打ち切りで終わる(再送で作り直していればそちら)
	s.mu.Unlock()

	wav := audio.EncodeWAV(samples, s.cfg.Segmenter.SampleRate)
	var res *asr.Result
	var err error
	for attempt := 1; attempt <= s.cfg.MaxAttempts; attempt++ {
		s.mu.Lock()
		seg.Attempts++
		s.mu.Unlock()
		res, err = s.client.Transcribe(ctx, asr.Request{
			FileName: fmt.Sprintf("chunk-%05d.wav", seq),
			Audio:    wav,
			Model:    s.cfg.Model,
			Language: s.cfg.Language,
		})
		if err == nil || !retryable(err) || attempt == s.cfg.MaxAttempts {
			break
		}
		select {
		case <-time.After(s.cfg.Backoff(attempt)):
		case <-ctx.Done():
		}
	}

	if err == nil && clear && strings.TrimSpace(res.Text) == "" {
		err = errors.New(emptyResult)
	}

	s.mu.Lock()
	s.inFlight--
	delete(s.sending, seq)
	seg.Rev++
	if err != nil {
		seg.Status = StatusFailed
		seg.Error = err.Error()
		if errors.Is(err, context.Canceled) {
			seg.Error = "アプリを閉じるため送信を打ち切りました"
		}
	} else {
		seg.Status = StatusDone
		seg.Error = ""
		seg.Text = res.Text
		seg.Words = make([]asr.Word, len(res.Words))
		for i, w := range res.Words {
			seg.Words[i] = asr.Word{Word: w.Word, Start: w.Start + start, End: w.End + start}
		}
		seg.Utterances = nil
		if s.speakers != nil {
			seg.Utterances = utterances(*seg, s.speakers)
		}
		delete(s.audioBuf, seq) // 成功したら音声は手放す
	}
	snap := *seg
	backlog := s.inFlight
	stopped := s.stopped
	s.mu.Unlock()

	s.emitSegment(snap)
	if stopped {
		s.emitStateBacklog(StateFinishing, backlog, nil)
	}
}

func retryable(err error) bool {
	// 文字起こしサーバー(asr.APIError)とエンジン(engine.Error)のどちらも、試し直す見込みを自分で知っている
	var r interface{ Retryable() bool }
	if errors.As(err, &r) {
		return r.Retryable()
	}
	return !errors.Is(err, context.Canceled) && !errors.Is(err, asr.ErrRefused)
}

// Retry は失敗した区間をもう一度送ります。
func (s *Session) Retry(seq int) error {
	s.mu.Lock()
	seg, ok := s.segments[seq]
	if !ok || seg.Status != StatusFailed {
		s.mu.Unlock()
		return fmt.Errorf("区間 %d は再実行できません", seq)
	}
	if _, ok := s.audioBuf[seq]; !ok {
		s.mu.Unlock()
		return fmt.Errorf("区間 %d の音声が残っていません", seq)
	}
	if s.sending[seq] {
		s.mu.Unlock()
		return fmt.Errorf("区間 %d はまだ送信の応答を待っています", seq)
	}
	seg.Status = StatusPending
	seg.Error = ""
	seg.Rev++
	s.inFlight++
	if s.ctx.Err() != nil {
		// 終了の期限で打ち切ったあと、終了を取りやめて再送する。新しい通信で送り直す
		s.ctx, s.cancel = context.WithCancel(context.Background())
	}
	snap := *seg
	stopped := s.stopped
	s.mu.Unlock()
	s.emitSegment(snap)
	if stopped {
		// 停止後の再送は、終わるまで「仕上げ中」に戻す(次の録音と混ざらないように)
		s.emitState(StateFinishing, nil)
	}
	go func() {
		s.process(seq, false)
		s.finishIfDone()
	}()
	return nil
}

// Stop は録音を止め、送信中のチャンクが終わるのを待たずに戻ります。
// すべて終わると OnState(StateIdle) が呼ばれます。
func (s *Session) Stop() { s.stop(nil) }

// stop は Stop と、入力が勝手に止まったとき(cause に理由)の両方から呼ばれます。
func (s *Session) stop(cause error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.stopped = true
	s.mu.Unlock()

	// マイクの停止が戻らなくても、録れた分を区切って送れるよう、上限まで待って先へ進む
	stopped := make(chan error, 1)
	go func() { stopped <- s.src.Stop() }()
	var err error
	select {
	case err = <-stopped:
	case <-time.After(s.cfg.StopTimeout):
		err = errors.New("マイクの停止が応答しません。録れた分までを文字起こしします")
	}
	if cause != nil {
		err = cause
	}
	s.emitState(StateFinishing, err)
	go func() {
		s.drain()
		s.mu.Lock()
		s.drained = true
		s.mu.Unlock()
		s.finishIfDone()
	}()
}

func (s *Session) finishIfDone() {
	s.mu.Lock()
	done := s.drained && s.inFlight == 0
	s.mu.Unlock()
	if done {
		s.emitState(StateIdle, nil)
	}
}

// Idle は録音を止め、送信と再送がすべて終わっているかを返します。
func (s *Session) Idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.drained && s.inFlight == 0
}

// FailPending はまだ結果が出ていない区間をすべて「失敗」にします(終了の期限を過ぎたとき)。
// 送信中の数(inFlight)は減らさないので、応答が返らないままなら Idle にはなりません。
// 送信中の区間は、応答が返るまで再送を受け付けません(同じ区間を二重に送らない)。
func (s *Session) FailPending(reason string) {
	s.mu.Lock()
	var changed []Segment
	for _, seg := range s.segments {
		if seg.Status == StatusPending {
			seg.Status = StatusFailed
			seg.Error = reason
			seg.Rev++
			changed = append(changed, *seg)
		}
	}
	s.mu.Unlock()
	for _, seg := range changed {
		s.emitSegment(seg)
	}
}

// Cancel は送信中のリクエストも打ち切ります(アプリ終了時)。打ち切ったあとの再送は新しい通信で送ります。
func (s *Session) Cancel() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	cancel()
}

// RetryableFailed は失敗していて、音声が残っていて再送できる区間の数です。
func (s *Session) RetryableFailed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for seq, seg := range s.segments {
		// 応答を待っている区間も数える(閉じると音声が消えるので、知らせる)
		if _, ok := s.audioBuf[seq]; ok && seg.Status == StatusFailed {
			n++
		}
	}
	return n
}

// Segments は現在の区間を順番どおりに返します。
func (s *Session) Segments() []Segment {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Segment, 0, len(s.segments))
	for _, seg := range s.segments {
		out = append(out, *seg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// DroppedSeconds はバッファあふれで落とした音声の長さです。
func (s *Session) DroppedSeconds() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return float64(s.dropped) / float64(s.cfg.Segmenter.SampleRate)
}

func (s *Session) emitSegment(seg Segment) {
	if s.ev.OnSegment != nil {
		s.ev.OnSegment(seg)
	}
}

func (s *Session) emitState(st State, err error) {
	s.mu.Lock()
	backlog := s.inFlight
	s.mu.Unlock()
	s.emitStateBacklog(st, backlog, err)
}

func (s *Session) emitStateBacklog(st State, backlog int, err error) {
	if s.ev.OnState != nil {
		s.ev.OnState(st, backlog, err)
	}
}
