package asr

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"live-transcribe/internal/audio"
)

// 手元で起動した mlx_audio.server に音声ファイルを送るテスト。URL とファイルがあるときだけ動く。
//
//	LOCAL_ASR_URL=http://127.0.0.1:8000 TRANSCRIBE_TEST_AUDIO="$PWD/sample.wav" mise run test-local
//
// モデルは LOCAL_ASR_MODEL(デフォルトは Nano)。初回はダウンロードを待つ。
func TestRealLocalServer(t *testing.T) {
	url := os.Getenv("LOCAL_ASR_URL")
	path := os.Getenv("TRANSCRIBE_TEST_AUDIO")
	if url == "" || path == "" {
		t.Skip("LOCAL_ASR_URL と TRANSCRIBE_TEST_AUDIO を設定すると実行します")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	model := os.Getenv("LOCAL_ASR_MODEL")
	if model == "" {
		model = ModelTranscribe2Nano
	}
	lang := os.Getenv("TRANSCRIBE_TEST_LANG")
	if lang == "" {
		lang = "ja"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	// E2E の偽サーバーではなく mlx_audio.server につながっていることを確かめる
	pre, cancelPre := context.WithTimeout(ctx, 10*time.Second) // 接続だけ受けて応答しないサーバーで止まらない
	defer cancelPre()
	req, err := http.NewRequestWithContext(pre, http.MethodGet, strings.TrimRight(url, "/")+"/v1/models", nil)
	if err != nil {
		t.Fatalf("LOCAL_ASR_URL が不正です: %v", err)
	}
	// 確かめの GET も、音声と同じくこの Mac の中にしか送らない
	resp, err := New(url).HTTPClient.Do(req)
	if err != nil {
		t.Fatalf("GET /v1/models: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/models が %d(mlx_audio.server ではない?)", resp.StatusCode)
	}
	started := time.Now()
	res, err := New(url).Transcribe(ctx, Request{
		FileName: filepath.Base(path), Audio: raw, Model: model, Language: lang,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s で %.1f 秒 words=%d\n%s", model, time.Since(started).Seconds(), len(res.Words), res.Text)
	if res.Text == "" {
		t.Error("text is empty")
	}
	if strings.HasPrefix(res.Text, "E2E 発話") {
		t.Fatal("E2E の偽サーバーの返事が返ってきた")
	}
	if len(res.Words) == 0 {
		t.Error("単語の時刻が返ってこない(word_timestamps が効いていない)")
	}
	// 単語の時刻は秒で、音声の長さに収まる(ミリ秒を秒として返すような単位の誤りを見逃さない)
	samples, rate, err := audio.DecodeWAV(raw)
	if err != nil {
		t.Fatal(err)
	}
	length := float64(len(samples)) / float64(rate)
	for i, w := range res.Words {
		if w.Start < 0 || w.End > length+0.5 {
			t.Errorf("単語 %d の時刻 %+v が音声の長さ %.2f 秒を超えている", i, w, length)
			break
		}
		if w.End <= w.Start || (i > 0 && w.Start < res.Words[i-1].Start) {
			t.Errorf("単語 %d の時刻がおかしい: %+v", i, w)
			break
		}
	}
}
