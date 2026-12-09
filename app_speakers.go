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
		if !(strings.HasPrefix(name, "livetranscribe-rec-") && (strings.HasSuffix(name, ".pcm") || strings.HasSuffix(name, ".wav"))) &&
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
// 議事録の隣に音声として保存し、話者分離に読み込んでから消します。セッションの区切りと同じ音声を
// 同じ順で受け取るので、区間の時刻と、音声・話者の時刻が一致します。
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

// rewind は書きためた分を書き出して、先頭から読めるようにします。t.mu を持って呼びます。
func (t *pcmTap) rewind() error {
	if t.closed {
		return errors.New("録音の一時ファイルはもう消しました")
	}
	if t.err != nil {
		return fmt.Errorf("録音を一時ファイルに書けませんでした: %w", t.err)
	}
	if err := t.w.Flush(); err != nil {
		return err
	}
	_, err := t.f.Seek(0, io.SeekStart)
	return err
}

// read は全体を -1〜1 の float32 で返します(一時ファイルは残す)。
func (t *pcmTap) read() ([]float32, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.rewind(); err != nil {
		return nil, err
	}
	defer t.f.Seek(0, io.SeekEnd)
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

// writeWAV は全体を 16kHz モノラル S16 の WAV にして path に書きます(一時ファイルは残す)。
func (t *pcmTap) writeWAV(path string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.rewind(); err != nil {
		return err
	}
	defer t.f.Seek(0, io.SeekEnd)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	size := uint32(t.n * 2)
	hdr := []any{
		[4]byte{'R', 'I', 'F', 'F'}, 36 + size, [4]byte{'W', 'A', 'V', 'E'},
		[4]byte{'f', 'm', 't', ' '}, uint32(16), uint16(1), uint16(1), uint32(16000), uint32(32000), uint16(2), uint16(16),
		[4]byte{'d', 'a', 't', 'a'}, size,
	}
	for _, v := range hdr {
		if err == nil {
			err = binary.Write(w, binary.LittleEndian, v)
		}
	}
	if err == nil {
		_, err = io.CopyN(w, t.f, int64(size))
	}
	if err == nil {
		err = w.Flush()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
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

// startDiarize は文字起こしを終えた録音の後始末(音声の保存と話者分離)を、まだなら裏で始めます。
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
	defer rec.tap.discard() // 録音全体の一時ファイルは残さない
	// 先に音声を議事録の隣に保存して、すぐ聞けるようにする
	if err := a.saveAudio(rec); err != nil {
		a.p.logf(a.ctx, "録音の音声を保存できませんでした: %v", err)
		a.showError(rec, fmt.Sprintf("録音の音声を保存できませんでした(文字起こしは残っています): %v", err))
	} else {
		a.emitStateIfCur(rec)
	}
	err := func() error {
		if rec.diarizer == "" || float64(rec.tap.samples())/16000 < minDiarizeSeconds {
			return nil
		}
		pcm, err := rec.tap.read()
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
