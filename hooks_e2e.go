//go:build e2e

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"

	"live-transcribe/internal/asr"
	"live-transcribe/internal/config"
	"live-transcribe/internal/filesource"
	"live-transcribe/internal/live"
	"live-transcribe/internal/models"
)

// E2E 用の差し替え。`-tags e2e` でビルドしたときだけ入る。
//
//	LIVE_TRANSCRIBE_CONFIG_DIR     設定ファイルの置き場所
//	LIVE_TRANSCRIBE_MODELS_DIR     モデルの置き場所(手元のモデルを消さないように、E2E 用のフォルダにする)
//	LIVE_TRANSCRIBE_ASR_URL        文字起こしをこの HTTP サーバー(偽サーバー)に送る。このときモデルはすべてあるものとする
//	LIVE_TRANSCRIBE_FAKE_DIARIZE   秒数を入れると、話者分離の代わりにその秒数ごとに話者 1・2 を交互に割り当てる
//	LIVE_TRANSCRIBE_IMPORT_FILE    「取り込む」でファイルを選ぶダイアログの代わりに、このファイルを選ぶ
//	LIVE_TRANSCRIBE_AUDIO_FILE     マイクの代わりに流す 16kHz の WAV
//	LIVE_TRANSCRIBE_AUDIO_SPEED    流す速さ(倍)
//	LIVE_TRANSCRIBE_AUDIO_DONE     WAV を流し終えたときに作るファイル(E2E が待つ目印)
func init() {
	platformHooks = append(platformHooks, func(p *platform) {
		if dir := os.Getenv("LIVE_TRANSCRIBE_CONFIG_DIR"); dir != "" {
			p.newStore = func() (*config.Store, error) {
				return &config.Store{Path: filepath.Join(dir, "settings.json")}, nil
			}
		}
		if dir := os.Getenv("LIVE_TRANSCRIBE_MODELS_DIR"); dir != "" {
			p.newModels = func() (*models.Store, error) {
				return &models.Store{Dir: dir, Client: models.HFClient()}, nil
			}
		}
		if url := os.Getenv("LIVE_TRANSCRIBE_ASR_URL"); url != "" {
			client := asr.New(url)
			p.newTranscriber = func(string) (live.Transcriber, error) { return client, nil }
			p.installed = func(*models.Store, models.Entry) bool { return true }
		}
		if sec, _ := strconv.ParseFloat(os.Getenv("LIVE_TRANSCRIBE_FAKE_DIARIZE"), 64); sec > 0 {
			p.diarize = func(_ context.Context, _ string, pcm []float32) ([]live.SpeakerSpan, error) {
				return alternatingSpeakers(float64(len(pcm))/16000, sec), nil
			}
		}
		if path := os.Getenv("LIVE_TRANSCRIBE_IMPORT_FILE"); path != "" {
			p.openAudioFile = func(context.Context) (string, error) { return path, nil }
		}
		if path := os.Getenv("LIVE_TRANSCRIBE_AUDIO_FILE"); path != "" {
			speed, _ := strconv.ParseFloat(os.Getenv("LIVE_TRANSCRIBE_AUDIO_SPEED"), 64)
			done := os.Getenv("LIVE_TRANSCRIBE_AUDIO_DONE")
			p.newSource = func(string) live.Source {
				src := &filesource.Source{Path: path, Speed: speed}
				if done != "" {
					src.OnEnd = func() { _ = os.WriteFile(done, nil, 0o644) }
				}
				return src
			}
		}
	})
}

// alternatingSpeakers は total 秒を every 秒ずつに区切り、話者 1・2 を交互に割り当てます。
func alternatingSpeakers(total, every float64) []live.SpeakerSpan {
	var spans []live.SpeakerSpan
	for i, t := 0, 0.0; t < total; i, t = i+1, t+every {
		spans = append(spans, live.SpeakerSpan{Speaker: i%2 + 1, Start: t, End: min(total, t+every)})
	}
	return spans
}
