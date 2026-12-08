package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"live-transcribe/internal/audio"
	"live-transcribe/internal/config"
)

// audioExtensions は取り込める音声ファイルです(macOS の afconvert が読めるもの)。
var audioExtensions = []string{"*.wav", "*.mp3", "*.m4a", "*.aac", "*.aif", "*.aiff", "*.caf", "*.flac", "*.mp4", "*.m4b"}

func openAudioFile(ctx context.Context) (string, error) {
	return runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{
		Title: "取り込む音声ファイル",
		Filters: []runtime.FileFilter{{
			DisplayName: "音声ファイル (" + strings.Join(audioExtensions, ", ") + ")",
			Pattern:     strings.Join(audioExtensions, ";"),
		}},
	})
}

// convertAudio は macOS に入っている afconvert で 16kHz モノラル・16bit の WAV にします。
func convertAudio(ctx context.Context, in, out string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/afconvert", "-f", "WAVE", "-d", "LEI16@16000", "-c", "1", in, out)
	if b, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(string(b))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s を読めませんでした。対応していない形式の可能性があります(%s)", filepath.Base(in), msg)
	}
	return nil
}

// convertTimeout は変換を待つ上限です(長い録音でも数十秒で終わる)。
const convertTimeout = 10 * time.Minute

// ImportAudio は音声ファイルを選んで、録音と同じように文字起こしします。選ぶのをやめたら何もしません。
// discardFailed は Start と同じ(前の録音の失敗区間のうち、破棄してよいと確かめた数)。
func (a *App) ImportAudio(discardFailed int) (Status, error) {
	a.mu.Lock()
	busy := a.busyLocked() || a.quitting
	a.mu.Unlock()
	if busy {
		return a.GetStatus(), errors.New("録音か文字起こしの途中なので、取り込めません")
	}
	path, err := a.p.openAudioFile(a.ctx)
	if err != nil || path == "" {
		return a.GetStatus(), err
	}
	return a.importFile(path, discardFailed)
}

// importFile は ImportAudio のダイアログのあとの部分です(テストから直接呼ぶ)。
func (a *App) importFile(path string, discardFailed int) (Status, error) {
	title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return a.begin(title, discardFailed, func(ctx context.Context, _ config.Settings) (input, error) {
		dir, err := os.MkdirTemp("", "livetranscribe-import-*") // 自分だけが読める 0700
		if err != nil {
			return input{}, err
		}
		cleanup := func() { _ = os.RemoveAll(dir) }
		if ctx == nil {
			ctx = context.Background()
		}
		cctx, cancel := context.WithTimeout(ctx, convertTimeout)
		defer cancel()
		wav := filepath.Join(dir, "audio.wav")
		if err := a.p.convertAudio(cctx, path, wav); err != nil {
			cleanup()
			return input{}, err
		}
		b, err := os.ReadFile(wav)
		if err != nil {
			cleanup()
			return input{}, err
		}
		pcm, rate, err := audio.DecodeWAV(b)
		if err != nil || rate != 16000 {
			cleanup()
			return input{}, fmt.Errorf("%s を変換できませんでした: %v", filepath.Base(path), err)
		}
		if len(pcm) < rate/2 {
			cleanup()
			return input{}, fmt.Errorf("%s に音声が入っていません", filepath.Base(path))
		}
		onEnd := new(func())
		src := a.p.newFileSource(wav, func() {
			if f := *onEnd; f != nil {
				f()
			}
		})
		return input{src: src, onEnd: onEnd, imported: float64(len(pcm)) / float64(rate), cleanup: cleanup}, nil
	})
}
