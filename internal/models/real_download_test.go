package models

import (
	"context"
	"errors"
	"os"
	"testing"
)

// 本物の Hugging Face から、いちばん小さいモデルを途中で止めて続きからダウンロードするテスト。
// ネットにつなぐので、MODELS_REAL_DOWNLOAD=1 のときだけ動く。
//
//	MODELS_REAL_DOWNLOAD=1 go test -count=1 -run TestRealDownload -v ./internal/models
func TestRealDownload(t *testing.T) {
	if os.Getenv("MODELS_REAL_DOWNLOAD") != "1" {
		t.Skip("MODELS_REAL_DOWNLOAD=1 で実行します(Hugging Face から約 110 MB をダウンロード)")
	}
	e, _ := Find(Nemotron3Diar)
	s := &Store{Dir: t.TempDir(), Client: HFClient()}

	// 30 MB を超えたところで止める。途中の分は .part に残る
	ctx, cancel := context.WithCancel(context.Background())
	err := s.Download(ctx, e, func(p Progress) {
		if p.Done > 30<<20 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("止めたのに %v", err)
	}
	part := s.Partial(e)
	if part <= 30<<20 || part >= e.Size {
		t.Fatalf("途中の分 = %d", part)
	}
	t.Logf("%d バイトで止めた", part)

	// 続きから(Range で)ダウンロードし、SHA-256 を確かめて置く
	first := int64(-1)
	if err := s.Download(context.Background(), e, func(p Progress) {
		if first < 0 {
			first = p.Done
		}
	}); err != nil {
		t.Fatal(err)
	}
	if first < part {
		t.Fatalf("続きからではなく最初から始めた(最初の進み具合 %d、途中の分 %d)", first, part)
	}
	if !s.Installed(e) {
		t.Fatal("ダウンロードしたのに使えない")
	}
}
