// Package filesource は WAV ファイルをマイクの代わりに流す入力です(E2E とデバッグ用)。
package filesource

import (
	"fmt"
	"os"
	"sync"
	"time"

	"live-transcribe/internal/audio"
)

// Source は WAV を 10ms ずつ、実時間の Speed 倍の速さで流します。
// ファイルを流し終えたあとは、止められるまで無音を流し続けます(静かな部屋と同じ扱い)。
type Source struct {
	Path       string
	Speed      float64
	SampleRate int    // 期待するサンプルレート。0 なら 16000
	OnEnd      func() // ファイルの最後のサンプルを流したときに 1 度呼ぶ(nil なら呼ばない)

	mu   sync.Mutex
	stop chan struct{}
	done chan struct{}
}

func (s *Source) Start(onSamples func([]int16), _ func(error)) error {
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return err
	}
	pcm, rate, err := audio.DecodeWAV(b)
	if err != nil {
		return err
	}
	want := s.SampleRate
	if want == 0 {
		want = 16000
	}
	if rate != want {
		return fmt.Errorf("%s は %dHz です。%dHz の WAV を使ってください", s.Path, rate, want)
	}
	speed := s.Speed
	if speed <= 0 {
		speed = 1
	}
	frame := want / 100
	// 速くしすぎても 1 フレーム 0.1ms までにする(0 にすると Ticker が panic する)
	interval := max(time.Duration(float64(10*time.Millisecond)/speed), 100*time.Microsecond)

	s.mu.Lock()
	s.stop, s.done = make(chan struct{}), make(chan struct{})
	stop, done := s.stop, s.done
	s.mu.Unlock()

	go func() {
		defer close(done)
		tick := time.NewTicker(interval)
		defer tick.Stop()
		silence := make([]int16, frame)
		for pos := 0; ; pos += frame {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			if pos < len(pcm) {
				onSamples(append([]int16(nil), pcm[pos:min(pos+frame, len(pcm))]...))
				if pos+frame >= len(pcm) && s.OnEnd != nil {
					s.OnEnd()
				}
			} else {
				onSamples(append([]int16(nil), silence...))
			}
		}
	}()
	return nil
}

func (s *Source) Stop() error {
	s.mu.Lock()
	stop, done := s.stop, s.done
	s.stop = nil
	s.mu.Unlock()
	if stop == nil {
		return nil
	}
	close(stop)
	<-done
	return nil
}

// Paced は WAV を、受け手(文字起こし)が追いつくのを待ちながら流す入力です(音声ファイルの取り込み)。
// 流し終えたら OnEnd を 1 度呼び、そのあとは何も流しません。
type Paced struct {
	Path  string
	OnEnd func()

	mu   sync.Mutex
	stop chan struct{}
	done chan struct{}
}

// pacedChunk は 1 回に渡す長さ(100ms)です。
const pacedChunk = 1600

func (p *Paced) Start(func([]int16), func(error)) error {
	return fmt.Errorf("%s は StartPaced で流してください", p.Path)
}

// StartPaced はファイルを読み込んでから戻ります(戻ったあとはファイルを消してもかまいません)。
func (p *Paced) StartPaced(push func([]int16) bool, _ func(error)) error {
	b, err := os.ReadFile(p.Path)
	if err != nil {
		return err
	}
	pcm, rate, err := audio.DecodeWAV(b)
	if err != nil {
		return err
	}
	if rate != 16000 {
		return fmt.Errorf("%s は %dHz です。16000Hz の WAV を使ってください", p.Path, rate)
	}
	if len(pcm) == 0 {
		return fmt.Errorf("音声が入っていません")
	}
	p.mu.Lock()
	p.stop, p.done = make(chan struct{}), make(chan struct{})
	stop, done := p.stop, p.done
	p.mu.Unlock()
	go func() {
		defer close(done)
		for pos := 0; pos < len(pcm); pos += pacedChunk {
			select {
			case <-stop:
				return
			default:
			}
			if !push(pcm[pos:min(pos+pacedChunk, len(pcm))]) {
				return
			}
		}
		if p.OnEnd != nil {
			p.OnEnd()
		}
	}()
	return nil
}

func (p *Paced) Stop() error {
	p.mu.Lock()
	stop, done := p.stop, p.done
	p.stop = nil
	p.mu.Unlock()
	if stop == nil {
		return nil
	}
	close(stop)
	<-done
	return nil
}
