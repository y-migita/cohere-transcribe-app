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
