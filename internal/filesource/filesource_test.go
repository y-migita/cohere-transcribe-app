package filesource

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"live-transcribe/internal/audio"
)

func TestStreamsFileThenSilenceAtSpeed(t *testing.T) {
	pcm := make([]int16, 16000) // 1 秒
	for i := range pcm {
		pcm[i] = int16(i%100 + 1)
	}
	path := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(path, audio.EncodeWAV(pcm, 16000), 0o644); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []int16
	s := &Source{Path: path, Speed: 10}
	if err := s.Start(func(p []int16) { mu.Lock(); got = append(got, p...); mu.Unlock() }, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // 10 倍速なので 3 秒分ほど流れる
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(); err != nil { // 2 回目は何もしない
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) < 16000+1600 {
		t.Fatalf("got %d samples, want the whole file plus trailing silence", len(got))
	}
	for i := range pcm {
		if got[i] != pcm[i] {
			t.Fatalf("sample %d = %d, want %d", i, got[i], pcm[i])
		}
	}
	for _, v := range got[16000:] {
		if v != 0 {
			t.Fatal("expected silence after the file ends")
		}
	}
}

func TestRejectsWrongSampleRate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	_ = os.WriteFile(path, audio.EncodeWAV(make([]int16, 10), 44100), 0o644)
	if err := (&Source{Path: path}).Start(func([]int16) {}, nil); err == nil {
		t.Error("44.1kHz should be rejected")
	}
}
