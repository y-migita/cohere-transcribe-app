package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

// handlerTransport は外につながず、テストのハンドラーに渡すトランスポートです。
type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func testEntry(body []byte) Entry {
	sum := sha256.Sum256(body)
	return Entry{
		ID: "t", Kind: KindTranscribe, Repo: "org/repo", Revision: "abc", File: "m.gguf",
		Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]),
	}
}

// server は Range に応える(rangeOK が false なら無視して全体を返す)ハンドラーです。
func server(t *testing.T, body []byte, rangeOK bool, seen *[]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "huggingface.co" || r.URL.Path != "/org/repo/resolve/abc/m.gguf" {
			t.Errorf("想定外の URL: %s", r.URL)
		}
		rg := r.Header.Get("Range")
		if seen != nil {
			*seen = append(*seen, rg)
		}
		if rg != "" && rangeOK {
			from, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(body[from:])
			return
		}
		_, _ = w.Write(body)
	})
}

func payload() []byte {
	b := make([]byte, 3<<20+123)
	for i := range b {
		b[i] = byte(i * 7)
	}
	return b
}

func TestDownloadAndVerify(t *testing.T) {
	body := payload()
	e := testEntry(body)
	s := &Store{Dir: t.TempDir(), Client: &http.Client{Transport: handlerTransport{server(t, body, true, nil)}}}
	var last Progress
	if err := s.Download(context.Background(), e, func(p Progress) { last = p }); err != nil {
		t.Fatal(err)
	}
	if !s.Installed(e) || last.Done != e.Size {
		t.Fatalf("入っていません(進み具合 %+v)", last)
	}
	if fi, _ := os.Stat(s.Path(e)); fi.Mode().Perm() != 0o600 {
		t.Errorf("権限が %v です", fi.Mode().Perm())
	}
	if _, err := os.Stat(s.partPath(e)); !errors.Is(err, os.ErrNotExist) {
		t.Error(".part が残っています")
	}
}

func TestDownloadResumes(t *testing.T) {
	body := payload()
	e := testEntry(body)
	dir := t.TempDir()
	var seen []string
	s := &Store{Dir: dir, Client: &http.Client{Transport: handlerTransport{server(t, body, true, &seen)}}}
	if err := os.WriteFile(s.partPath(e), body[:1000], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Download(context.Background(), e, nil); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != "bytes=1000-" {
		t.Fatalf("続きから頼んでいません: %v", seen)
	}
	got, _ := os.ReadFile(s.Path(e))
	if string(got) != string(body) {
		t.Fatal("つないだ中身が違います")
	}
}

func TestDownloadRestartsWhenRangeIgnored(t *testing.T) {
	body := payload()
	e := testEntry(body)
	s := &Store{Dir: t.TempDir(), Client: &http.Client{Transport: handlerTransport{server(t, body, false, nil)}}}
	if err := os.WriteFile(s.partPath(e), body[:1000], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Download(context.Background(), e, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(s.Path(e))
	if string(got) != string(body) {
		t.Fatal("全体を返されたときに、途中の分と二重になっています")
	}
}

func TestDownloadRejectsWrongHash(t *testing.T) {
	body := payload()
	e := testEntry(body)
	e.SHA256 = strings.Repeat("0", 64)
	s := &Store{Dir: t.TempDir(), Client: &http.Client{Transport: handlerTransport{server(t, body, true, nil)}}}
	if err := s.Download(context.Background(), e, nil); err == nil {
		t.Fatal("中身が違うのに通りました")
	}
	if s.Installed(e) || s.Partial(e) != 0 {
		t.Fatal("中身が違うファイルを残しています")
	}
}

func TestDownloadCanceledKeepsPart(t *testing.T) {
	body := payload()
	e := testEntry(body)
	ctx, cancel := context.WithCancel(context.Background())
	s := &Store{Dir: t.TempDir(), Client: &http.Client{Transport: handlerTransport{server(t, body, true, nil)}}}
	err := s.Download(ctx, e, func(p Progress) { cancel() })
	if !errors.Is(err, context.Canceled) {
		// 小さいので一度に読み切ることもある。そのときは入っていればよい
		if err != nil || !s.Installed(e) {
			t.Fatalf("止めたときに %v", err)
		}
		return
	}
	if s.Installed(e) || s.Partial(e) == 0 {
		t.Fatal("止めたあとに途中の分が残っていません")
	}
}

func TestDownloadHTTPError(t *testing.T) {
	e := testEntry([]byte("x"))
	s := &Store{Dir: t.TempDir(), Client: &http.Client{Transport: handlerTransport{http.NotFoundHandler()}}}
	if err := s.Download(context.Background(), e, nil); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("404 で %v", err)
	}
}

func TestHFClientRefusesOtherHosts(t *testing.T) {
	c := HFClient()
	for _, ok := range []string{"https://huggingface.co/x", "https://us.aws.cdn.hf.co/x", "https://cdn-lfs.huggingface.co/x"} {
		req, _ := http.NewRequest(http.MethodGet, ok, nil)
		if err := c.CheckRedirect(req, nil); err != nil {
			t.Errorf("%s を断りました: %v", ok, err)
		}
	}
	for _, ng := range []string{"https://evil.example/x", "http://huggingface.co/x", "https://huggingface.co.evil.example/x", "https://nothf.co/x"} {
		req, _ := http.NewRequest(http.MethodGet, ng, nil)
		if err := c.CheckRedirect(req, nil); err == nil {
			t.Errorf("%s につなぎました", ng)
		}
	}
}

func TestCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range Catalog {
		if seen[e.ID] || len(e.SHA256) != 64 || len(e.Revision) != 40 || e.Size <= 0 || e.License == "" {
			t.Errorf("一覧の項目がおかしい: %+v", e)
		}
		seen[e.ID] = true
		if e.Kind == KindDiarize && e.MaxSpeakers == 0 {
			t.Errorf("%s の最大人数がありません", e.ID)
		}
	}
	for _, id := range []string{DefaultTranscribe, DefaultDiarize} {
		if _, ok := Find(id); !ok {
			t.Errorf("デフォルトの %s が一覧にありません", id)
		}
	}
}
