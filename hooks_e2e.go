//go:build e2e

package main

import (
	"os"
	"path/filepath"
	"strconv"

	"live-transcribe/internal/config"
	"live-transcribe/internal/filesource"
	"live-transcribe/internal/live"
)

// E2E 用の差し替え。`-tags e2e` でビルドしたときだけ入る。
// 文字起こしサーバーは、E2E が先に書いておく設定ファイルの serverUrl で偽サーバーに向ける。
//
//	LIVE_TRANSCRIBE_CONFIG_DIR   設定ファイルの置き場所
//	LIVE_TRANSCRIBE_AUDIO_FILE   マイクの代わりに流す 16kHz の WAV
//	LIVE_TRANSCRIBE_AUDIO_SPEED  流す速さ(倍)
//	LIVE_TRANSCRIBE_AUDIO_DONE   WAV を流し終えたときに作るファイル(E2E が待つ目印)
func init() {
	platformHooks = append(platformHooks, func(p *platform) {
		if dir := os.Getenv("LIVE_TRANSCRIBE_CONFIG_DIR"); dir != "" {
			p.newStore = func() (*config.Store, error) {
				return &config.Store{Path: filepath.Join(dir, "settings.json")}, nil
			}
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
