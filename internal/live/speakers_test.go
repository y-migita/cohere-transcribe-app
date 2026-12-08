package live

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"live-transcribe/internal/asr"
)

func done(text string, start, end float64, words ...asr.Word) Segment {
	return Segment{Status: StatusDone, Text: text, Start: start, End: end, Words: words}
}

func w(text string, start, end float64) asr.Word { return asr.Word{Word: text, Start: start, End: end} }

func TestUtterancesSplitAtSpeakerChangeKeepingPunctuation(t *testing.T) {
	seg := done("はい、山田です。ありがとうございます。", 10, 16,
		w("はい", 10, 10.4), w("山田", 10.5, 11), w("です", 11, 11.5),
		w("ありがとう", 12, 13), w("ございます", 13, 14))
	spans := []SpeakerSpan{{Speaker: 2, Start: 9.8, End: 11.7}, {Speaker: 1, Start: 11.9, End: 14.2}}
	got := utterances(seg, spans)
	want := []Utterance{
		{Speaker: 2, Start: 10, End: 11.5, Text: "はい、山田です。"},
		{Speaker: 1, Start: 12, End: 14, Text: "ありがとうございます。"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestUtterancesEnglishKeepsSpaces(t *testing.T) {
	seg := done("Hello there. Hi, how are you?", 0, 5,
		w("Hello", 0, 0.5), w("there", 0.5, 1), w("Hi", 2, 2.4), w("how", 2.5, 2.8), w("are", 2.8, 3), w("you", 3, 3.5))
	got := utterances(seg, []SpeakerSpan{{1, 0, 1.2}, {2, 1.9, 3.6}})
	if len(got) != 2 || got[0].Text != "Hello there." || got[1].Text != "Hi, how are you?" {
		t.Fatalf("got %+v", got)
	}
}

func TestUtterancesMergesShortBlips(t *testing.T) {
	// 話者 2 の 0.3 秒の相づちは、前の話者にまとめる
	seg := done("今日はうん会議です", 0, 4, w("今日", 0, 0.8), w("は", 0.8, 1), w("うん", 1.1, 1.4), w("会議", 1.5, 2.5), w("です", 2.5, 3))
	got := utterances(seg, []SpeakerSpan{{1, 0, 1.05}, {2, 1.05, 1.45}, {1, 1.45, 3.2}})
	if len(got) != 1 || got[0].Speaker != 1 || got[0].Text != "今日はうん会議です" {
		t.Fatalf("got %+v", got)
	}
}

func TestUtterancesFallBackToWholeSegment(t *testing.T) {
	spans := []SpeakerSpan{{1, 0, 2}, {3, 2, 10}}
	// 単語の時刻がない
	if got := utterances(done("こんにちは", 1, 9), spans); len(got) != 1 || got[0].Speaker != 3 || got[0].Text != "こんにちは" {
		t.Errorf("no words: %+v", got)
	}
	// 単語が本文に見つからない
	if got := utterances(done("こんにちは", 1, 9, w("さようなら", 1, 2)), spans); len(got) != 1 || got[0].Speaker != 3 {
		t.Errorf("mismatch: %+v", got)
	}
	// 誰とも重ならず、1 秒以内にもいない
	if got := utterances(done("こんにちは", 20, 22), spans); got != nil {
		t.Errorf("far away: %+v", got)
	}
	// 失敗した区間・空の本文には付けない
	if got := utterances(Segment{Status: StatusFailed, Text: "x", Start: 0, End: 1}, spans); got != nil {
		t.Errorf("failed: %+v", got)
	}
}

func TestUtterancesUnmatchedWordsFollowNeighbours(t *testing.T) {
	// 最初の単語は誰とも重ならない(話者分離が拾わなかった)が、続く話者にそろえる
	seg := done("えっと、始めます", 0, 3, w("えっと", 0, 0.3), w("始め", 1.5, 2), w("ます", 2, 2.4))
	got := utterances(seg, []SpeakerSpan{{2, 1.4, 2.6}})
	if len(got) != 1 || got[0].Speaker != 2 || got[0].Text != "えっと、始めます" {
		t.Fatalf("got %+v", got)
	}
}

// pacedSource は受け手に合わせて流す入力です(取り込みと同じ)。
type pacedSource struct {
	samples []int16
	done    chan struct{}
	pushed  atomic.Int64
	ended   chan struct{}
}

func (p *pacedSource) Start(func([]int16), func(error)) error {
	return errors.New("StartPaced を使うはず")
}

func (p *pacedSource) StartPaced(push func([]int16) bool, _ func(error)) error {
	p.done, p.ended = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(p.done)
		for i := 0; i < len(p.samples); i += 1600 {
			if !push(p.samples[i:min(i+1600, len(p.samples))]) {
				return
			}
			p.pushed.Add(int64(min(1600, len(p.samples)-i)))
		}
		close(p.ended)
	}()
	return nil
}

func (p *pacedSource) Stop() error { <-p.done; return nil }

// countingClient は 1 区間ごとに少し待つエンジンです。同時に動いている数の最大も数えます。
type countingClient struct {
	mu        sync.Mutex
	inFlight  int
	maxFlight int
	calls     int
}

func (c *countingClient) Transcribe(ctx context.Context, req asr.Request) (*asr.Result, error) {
	c.mu.Lock()
	c.calls++
	c.inFlight++
	c.maxFlight = max(c.maxFlight, c.inFlight)
	c.mu.Unlock()
	time.Sleep(15 * time.Millisecond)
	c.mu.Lock()
	c.inFlight--
	c.mu.Unlock()
	return &asr.Result{Text: "x"}, nil
}

func TestPacedSourceIsNeverDroppedAndTapSeesEverything(t *testing.T) {
	// 実時間より十分速く流しても、受け手が追いつくまで待つので 1 サンプルも落とさない
	var parts [][]int16
	for range 40 {
		parts = append(parts, tone(4), silence(1.2))
	}
	src := &pacedSource{samples: concat(parts...)}
	client := &countingClient{}
	var tapped atomic.Int64
	idle := make(chan struct{})
	cfg := Config{Model: asr.ModelTranscribe2, Language: "ja", Tap: func(p []int16) { tapped.Add(int64(len(p))) }}
	cfg.Segmenter.SampleRate = 16000
	cfg.Segmenter.MinSeconds, cfg.Segmenter.MaxSeconds = 3, 8
	s := New(cfg, src, client, Events{OnState: func(st State, _ int, _ error) {
		if st == StateIdle {
			close(idle)
		}
	}})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-src.ended:
	case <-time.After(20 * time.Second):
		t.Fatal("流し終わりません")
	}
	s.Stop()
	select {
	case <-idle:
	case <-time.After(20 * time.Second):
		t.Fatal("終わりません")
	}
	if s.DroppedSeconds() != 0 {
		t.Errorf("%.2f 秒落としました", s.DroppedSeconds())
	}
	if tapped.Load() != int64(len(src.samples)) || src.pushed.Load() != int64(len(src.samples)) {
		t.Errorf("分岐に届いた数 %d、流した数 %d、音声 %d", tapped.Load(), src.pushed.Load(), len(src.samples))
	}
	if client.maxFlight > 1 {
		t.Errorf("同時に %d 区間を送りました", client.maxFlight)
	}
	segs := s.Segments()
	if len(segs) < 30 {
		t.Fatalf("区間が少なすぎます: %d", len(segs))
	}
	for _, seg := range segs {
		if seg.Status != StatusDone {
			t.Fatalf("終わっていない区間: %+v", seg)
		}
	}
}

func TestPacedSourceStopsWhileWaiting(t *testing.T) {
	src := &pacedSource{samples: tone(600)} // 区切りの間がないので、最長で切られた区間がたまる
	block := make(chan struct{})
	client := transcriberFunc(func(ctx context.Context, _ asr.Request) (*asr.Result, error) {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &asr.Result{Text: "x"}, nil
	})
	idle := make(chan struct{})
	cfg := Config{Model: asr.ModelTranscribe2, Language: "ja"}
	s := New(cfg, src, client, Events{OnState: func(st State, _ int, _ error) {
		if st == StateIdle {
			close(idle)
		}
	}})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	stopped := make(chan struct{})
	go func() { s.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("送信待ちで待っている取り込みを止められません")
	}
	if pushed := src.pushed.Load(); pushed >= int64(len(src.samples)) {
		t.Errorf("待たずに全部流しました(%d)", pushed)
	}
	close(block)
	select {
	case <-idle:
	case <-time.After(10 * time.Second):
		t.Fatal("終わりません")
	}
}

type transcriberFunc func(ctx context.Context, req asr.Request) (*asr.Result, error)

func (f transcriberFunc) Transcribe(ctx context.Context, req asr.Request) (*asr.Result, error) {
	return f(ctx, req)
}

func TestApplySpeakersAlsoLabelsLaterSegments(t *testing.T) {
	src := &fakeSource{samples: concat(tone(4), silence(1.5), tone(4), silence(1.5))}
	var calls atomic.Int32
	client := transcriberFunc(func(context.Context, asr.Request) (*asr.Result, error) {
		if calls.Add(1) == 2 {
			return nil, errors.New("一時的な失敗")
		}
		return &asr.Result{Text: "こんにちは", Words: []asr.Word{{Word: "こんにちは", Start: 0.1, End: 1}}}, nil
	})
	idle := make(chan struct{}, 4)
	var mu sync.Mutex
	var events []Segment
	cfg := Config{Model: asr.ModelTranscribe2, Language: "ja", MaxAttempts: 1}
	cfg.Segmenter.SampleRate = 16000
	cfg.Segmenter.MinSeconds, cfg.Segmenter.MaxSeconds = 3, 8
	s := New(cfg, src, client, Events{
		OnSegment: func(seg Segment) { mu.Lock(); events = append(events, seg); mu.Unlock() },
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
	failed := -1
	for i, seg := range segs {
		if seg.Status == StatusFailed {
			failed = i
		}
	}
	if len(segs) < 2 || failed < 1 || segs[0].Status != StatusDone {
		t.Fatalf("got %+v", segs)
	}
	// 2 つ目の区間からあとは話者 2
	cut := segs[1].Start
	s.ApplySpeakers([]SpeakerSpan{{Speaker: 2, Start: cut, End: 100}, {Speaker: 1, Start: 0, End: cut}})
	if got := s.Segments()[0].Utterances; len(got) != 1 || got[0].Speaker != 1 {
		t.Fatalf("付いていません: %+v", got)
	}
	if s.Speakers() != 2 {
		t.Errorf("人数 %d", s.Speakers())
	}
	if got := s.Segments()[failed].Utterances; len(got) != 0 {
		t.Fatalf("失敗した区間に付いています: %+v", got)
	}
	// 失敗した区間を再送すると、終わったときに話者が付く
	if err := s.Retry(segs[failed].Seq); err != nil {
		t.Fatal(err)
	}
	<-idle
	if got := s.Segments()[failed].Utterances; len(got) != 1 || got[0].Speaker != 2 {
		t.Fatalf("再送した区間に付いていません: %+v", s.Segments()[failed])
	}
	mu.Lock()
	defer mu.Unlock()
	last := events[len(events)-1]
	if len(last.Utterances) == 0 {
		t.Errorf("画面への知らせに話者がありません: %+v", last)
	}
}
