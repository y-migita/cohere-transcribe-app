package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"live-transcribe/internal/live"
)

// staleTempAge を過ぎて更新のない一時ファイルは、落ちたり強制終了したりして残ったものとみなします。
// 録音中の一時ファイルは書き続けるので、いつも新しい
const staleTempAge = time.Hour

// removeStaleTemp は、前に落ちたときなどに残った録音の一時ファイルと取り込みの作業フォルダを消します
// (会議の音声がそのまま残らないように)。起動のときに呼びます。
func removeStaleTemp(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !(strings.HasPrefix(name, "livetranscribe-rec-") && strings.HasSuffix(name, ".pcm")) &&
			!strings.HasPrefix(name, "livetranscribe-import-") {
			continue
		}
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) < staleTempAge {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, name))
	}
}

// pcmTap は録音全体を一時ファイル(自分だけが読める 0600)に書きためます。録音が終わったら
// 話者分離に読み込んで、すぐ消します。セッションの区切りと同じ音声を同じ順で受け取るので、
// 区間の時刻と話者の時刻が一致します。
type pcmTap struct {
	mu     sync.Mutex
	f      *os.File
	w      *bufio.Writer
	n      int64 // 書いたサンプル数
	err    error
	closed bool
}

func newPCMTap() (*pcmTap, error) {
	f, err := os.CreateTemp("", "livetranscribe-rec-*.pcm") // CreateTemp は 0600 で作る
	if err != nil {
		return nil, err
	}
	return &pcmTap{f: f, w: bufio.NewWriterSize(f, 1<<20)}, nil
}

// write はセッションの区切りの goroutine から呼ばれます。
func (t *pcmTap) write(p []int16) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.err != nil {
		return
	}
	if err := binary.Write(t.w, binary.LittleEndian, p); err != nil {
		t.err = err
		return
	}
	t.n += int64(len(p))
}

// samples は書いたサンプル数です。
func (t *pcmTap) samples() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.n
}

// finish は書き終えて、全体を -1〜1 の float32 で返し、一時ファイルを消します。
func (t *pcmTap) finish() ([]float32, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, errors.New("録音の一時ファイルはもう消しました")
	}
	t.closed = true
	defer os.Remove(t.f.Name())
	defer t.f.Close()
	if t.err != nil {
		return nil, fmt.Errorf("録音を一時ファイルに書けませんでした: %w", t.err)
	}
	if err := t.w.Flush(); err != nil {
		return nil, err
	}
	if _, err := t.f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	out := make([]float32, t.n)
	r := bufio.NewReaderSize(t.f, 1<<20)
	var buf [2]byte
	for i := range out {
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return nil, err
		}
		out[i] = float32(int16(binary.LittleEndian.Uint16(buf[:]))) / 32768
	}
	return out, nil
}

// discard は読まずに消します(何度呼んでもよい)。
func (t *pcmTap) discard() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	t.closed = true
	_ = t.f.Close()
	_ = os.Remove(t.f.Name())
}

// minDiarizeSeconds より短い録音は話者を分けません(分けても意味がない)。
const minDiarizeSeconds = 1.0

func (a *App) diarizing(rec *recording) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return rec.diarizing
}

// startDiarize は文字起こしを終えた録音の話者分離を、まだなら裏で始めます。
func (a *App) startDiarize(rec *recording) {
	a.mu.Lock()
	if rec.tap == nil || rec.diarizeDone || rec.diarizing || rec.discarded || a.quitting {
		a.mu.Unlock()
		return
	}
	rec.diarizing = true
	ctx, cancel := context.WithCancel(context.Background())
	rec.cancelDiar = cancel
	a.mu.Unlock()
	go a.runDiarize(ctx, rec)
}

func (a *App) cancelDiarize(rec *recording) {
	a.mu.Lock()
	cancel := rec.cancelDiar
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) runDiarize(ctx context.Context, rec *recording) {
	err := func() error {
		if float64(rec.tap.samples())/16000 < minDiarizeSeconds {
			rec.tap.discard()
			return nil
		}
		pcm, err := rec.tap.finish()
		if err != nil {
			return err
		}
		spans, err := a.p.diarize(ctx, rec.diarizer, pcm)
		if err != nil {
			return err
		}
		rec.session.ApplySpeakers(spans) // 区間の知らせが出て、自動保存される
		return nil
	}()
	a.mu.Lock()
	rec.diarizing = false
	rec.diarizeDone = true
	cancel := rec.cancelDiar
	rec.cancelDiar = nil
	if err != nil && !errors.Is(err, context.Canceled) && a.cur == rec {
		a.setErrLocked(fmt.Sprintf("話者を分けられませんでした(文字起こしは残っています): %v", err))
	}
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if err != nil {
		a.p.logf(a.ctx, "話者分離に失敗しました: %v", err)
	}
	a.onState(rec, live.StateIdle, 0, nil)
}
