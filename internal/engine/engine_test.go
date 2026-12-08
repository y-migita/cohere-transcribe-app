package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"live-transcribe/internal/audio"
)

// 本物のモデルで試すテストです。モデルと音声がなければ飛ばします。
//
//	ENGINE_TEST_MODEL     文字起こしの GGUF
//	ENGINE_TEST_DIARIZER  話者分離の GGUF
//	ENGINE_TEST_AUDIO     16kHz モノラルの WAV
func loadPCM(t *testing.T) []float32 {
	t.Helper()
	path := os.Getenv("ENGINE_TEST_AUDIO")
	if path == "" {
		t.Skip("ENGINE_TEST_AUDIO がないので飛ばします")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pcm, rate, err := audio.DecodeWAV(b)
	if err != nil {
		t.Fatal(err)
	}
	if rate != 16000 {
		t.Fatalf("16kHz の WAV を使ってください(%dHz)", rate)
	}
	return audio.ToFloat32(pcm)
}

func TestTranscribeRealModel(t *testing.T) {
	path := os.Getenv("ENGINE_TEST_MODEL")
	if path == "" {
		t.Skip("ENGINE_TEST_MODEL がないので飛ばします")
	}
	pcm := loadPCM(t)
	m, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	start := time.Now()
	r, err := m.Transcribe(context.Background(), pcm, "ja")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%.2f 秒の音声を %v で: %s", float64(len(pcm))/16000, time.Since(start), r.Text)
	if r.Text == "" || len(r.Words) == 0 {
		t.Fatalf("文字か単語の時刻が空です: %+v", r)
	}
	dur := float64(len(pcm)) / 16000
	prev := 0.0
	var joined strings.Builder
	for _, w := range r.Words {
		if w.Start < prev-0.01 || w.End < w.Start || w.End > dur+0.5 {
			t.Fatalf("単語の時刻がおかしい: %+v(前の単語の始まり %.2f、音声 %.2f 秒)", w, prev, dur)
		}
		prev = w.Start
		joined.WriteString(w.Text)
	}
	// 単語をつなぐと本文になる(句読点や空白の扱いの違いは許す)
	strip := strings.NewReplacer("、", "", "。", "", " ", "", "?", "", "?", "", ",", "", ".", "")
	if strip.Replace(joined.String()) != strip.Replace(r.Text) {
		t.Errorf("単語をつないだものが本文と違います\n単語: %s\n本文: %s", joined.String(), r.Text)
	}
}

func TestTranscribeCanceled(t *testing.T) {
	path := os.Getenv("ENGINE_TEST_MODEL")
	if path == "" {
		t.Skip("ENGINE_TEST_MODEL がないので飛ばします")
	}
	pcm := loadPCM(t)
	m, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Transcribe(ctx, pcm, "ja"); !errors.Is(err, context.Canceled) {
		t.Fatalf("止めた ctx でも動きました: %v", err)
	}
	// 実行の途中で止める
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := m.Transcribe(ctx, pcm, "ja"); !errors.Is(err, context.DeadlineExceeded) {
		t.Logf("途中では止まりませんでした(短い音声なら先に終わることがあります): %v", err)
	}
	// 止めたあとも普通に使える
	if r, err := m.Transcribe(context.Background(), pcm, "ja"); err != nil || r.Text == "" {
		t.Fatalf("中止のあとに使えません: %v", err)
	}
}

func TestDiarizeRealModel(t *testing.T) {
	path := os.Getenv("ENGINE_TEST_DIARIZER")
	if path == "" {
		t.Skip("ENGINE_TEST_DIARIZER がないので飛ばします")
	}
	pcm := loadPCM(t)
	d, err := OpenDiarizer(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	turns, err := d.Diarize(context.Background(), pcm)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: 最大 %d 人、%d 区間", filepath.Base(path), d.MaxSpeakers, len(turns))
	if len(turns) == 0 {
		t.Fatal("区間が 1 つもありません")
	}
	for _, tr := range turns {
		if tr.Speaker < 1 || tr.Speaker > d.MaxSpeakers || tr.End <= tr.Start {
			t.Fatalf("区間がおかしい: %+v", tr)
		}
	}
}

func TestOpenMissing(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "none.gguf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ないファイルで %v", err)
	}
	broken := filepath.Join(t.TempDir(), "broken.gguf")
	if err := os.WriteFile(broken, []byte("not a gguf"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(broken)
	var e *Error
	if !errors.As(err, &e) || e.Retryable() {
		t.Fatalf("壊れたファイルで %v", err)
	}
}
