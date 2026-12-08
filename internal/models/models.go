// Package models はアプリが使うモデル(GGUF)の一覧と、その置き場所・ダウンロードを扱います。
//
// モデルは Hugging Face から、コミットを固定した URL で取ってきて、SHA256 を確かめてから使います。
// この Mac の外へつなぐのはここだけで、つなぎ先も Hugging Face に限ります(音声は送りません)。
package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Kind はモデルの役割です。
type Kind string

const (
	KindTranscribe Kind = "transcribe"
	KindDiarize    Kind = "diarize"
)

// Entry はダウンロードできるモデルの 1 つです。
type Entry struct {
	ID          string `json:"id"`
	Kind        Kind   `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Repo        string `json:"repo"`
	Revision    string `json:"-"`
	File        string `json:"file"`
	Size        int64  `json:"size"`
	SHA256      string `json:"-"`
	License     string `json:"license"`
	LicenseURL  string `json:"licenseUrl"`
	// MaxSpeakers は話者分離で分けられる最大の人数です(文字起こしのモデルでは 0)。
	MaxSpeakers int `json:"maxSpeakers,omitempty"`
}

// URL は固定したコミットのファイルの URL です。
func (e Entry) URL() string {
	return fmt.Sprintf("https://huggingface.co/%s/resolve/%s/%s", e.Repo, e.Revision, e.File)
}

const (
	Transcribe2     = "cohere-transcribe-2.0-q8"
	Transcribe2Nano = "cohere-transcribe-2.0-nano-q8"
	Nemotron3Diar   = "nemotron-3-diarization-q8"
	Sortformer4     = "sortformer-4spk-v2.1-q8"

	DefaultTranscribe = Transcribe2
	DefaultDiarize    = Nemotron3Diar
)

// Catalog はアプリで選べるモデルです。transcribe.cpp v0.6.0 で動くことを確かめたものだけを載せます。
var Catalog = []Entry{
	{
		ID: Transcribe2, Kind: KindTranscribe,
		Name:        "Cohere Transcribe 2",
		Description: "精度を優先。日本語を含む 14 言語",
		Repo:        "handy-computer/cohere-transcribe-2.0-gguf",
		Revision:    "c5ee570b152bafdede71a08da15a10526d889209",
		File:        "cohere-transcribe-2.0-Q8_0.gguf",
		Size:        2352361856,
		SHA256:      "5541edf296d1c2eac72aa299d653ad750dc1161c8986e1a3df560c3f1507d9ca",
		License:     "Apache-2.0",
		LicenseURL:  "https://huggingface.co/CohereLabs/cohere-transcribe-2.0",
	},
	{
		ID: Transcribe2Nano, Kind: KindTranscribe,
		Name:        "Cohere Transcribe 2 nano",
		Description: "軽くて速い。メモリの少ない Mac 向け",
		Repo:        "handy-computer/cohere-transcribe-2.0-nano-gguf",
		Revision:    "e964315c3683c5c767418452ccce0819f455ac11",
		File:        "cohere-transcribe-2.0-nano-Q8_0.gguf",
		Size:        527797280,
		SHA256:      "2afb16bce03e75f2c25aefc3dbc0eaba8734a98a6ddb3bba50147d6b6fcbcd89",
		License:     "Apache-2.0",
		LicenseURL:  "https://huggingface.co/CohereLabs/cohere-transcribe-2.0-nano",
	},
	{
		ID: Nemotron3Diar, Kind: KindDiarize,
		Name:        "Nemotron 3 Diarization",
		Description: "最大 8 人まで分けられる",
		Repo:        "handy-computer/Nemotron-3-Diarization-gguf",
		Revision:    "dfb4385f5adcd8a108821404b787dbf3835b4590",
		File:        "Nemotron-3-Diarization-Q8_0.gguf",
		Size:        108664384,
		SHA256:      "8bb6dbb3de10c94f2b413e83e0219f6a7c4a86e3a9be3074e2b46e17b9770028",
		License:     "OpenMDW-1.1",
		LicenseURL:  "https://huggingface.co/nvidia/Nemotron-3-Diarization",
		MaxSpeakers: 8,
	},
	{
		ID: Sortformer4, Kind: KindDiarize,
		Name:        "Streaming Sortformer v2.1",
		Description: "最大 4 人まで。少人数の会議向け",
		Repo:        "handy-computer/diar_streaming_sortformer_4spk-v2.1-gguf",
		Revision:    "60ebab3ef7cae9869be0abcde13360347e96ba03",
		File:        "diar_streaming_sortformer_4spk-v2.1-Q8_0.gguf",
		Size:        139310336,
		SHA256:      "a5dacdc650790266c7a362e54e6bf51952015487edaa606c4e11632bc32442a9",
		License:     "NVIDIA Open Model License",
		LicenseURL:  "https://huggingface.co/nvidia/diar_streaming_sortformer_4spk-v2.1",
		MaxSpeakers: 4,
	},
}

// Find は ID のモデルを返します。
func Find(id string) (Entry, bool) {
	for _, e := range Catalog {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// Store はモデルを置くフォルダです。
type Store struct {
	Dir string
	// Client はダウンロードに使う HTTP クライアントです(nil なら Hugging Face だけにつなぐもの)。
	Client *http.Client
}

// DefaultStore は ~/Library/Application Support/LiveTranscribe/models です。
func DefaultStore() (*Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return &Store{Dir: filepath.Join(dir, "LiveTranscribe", "models")}, nil
}

// Path はモデルのファイルの置き場所です。
func (s *Store) Path(e Entry) string { return filepath.Join(s.Dir, e.File) }

func (s *Store) partPath(e Entry) string { return s.Path(e) + ".part" }

// Installed はダウンロードを終えて、使える状態かを返します(中身はダウンロード時に確かめてある)。
func (s *Store) Installed(e Entry) bool {
	fi, err := os.Stat(s.Path(e))
	return err == nil && fi.Mode().IsRegular() && fi.Size() == e.Size
}

// Partial は途中までダウンロードした大きさです(続きから再開できる)。
func (s *Store) Partial(e Entry) int64 {
	fi, err := os.Stat(s.partPath(e))
	if err != nil {
		return 0
	}
	return fi.Size()
}

// Remove はモデルと途中のファイルを消します。
func (s *Store) Remove(e Entry) error {
	err := os.Remove(s.Path(e))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if perr := os.Remove(s.partPath(e)); perr != nil && !errors.Is(perr, os.ErrNotExist) && err == nil {
		err = perr
	}
	return err
}

// allowedHost は Hugging Face と、その配信用のホスト(*.hf.co)だけです。
func allowedHost(host string) bool {
	host = strings.ToLower(host)
	for _, suffix := range []string{"huggingface.co", "hf.co"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

var errHost = errors.New("Hugging Face 以外のホストへはつなぎません")

// HFClient は https で Hugging Face(リダイレクト先の配信ホストを含む)だけにつなぐクライアントです。
func HFClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("リダイレクトが多すぎます")
			}
			if req.URL.Scheme != "https" || !allowedHost(req.URL.Hostname()) {
				return fmt.Errorf("%w(%s)", errHost, req.URL.Host)
			}
			return nil
		},
	}
}

// Progress はダウンロードの進み具合です。
type Progress struct {
	Done  int64
	Total int64
}

// Download はモデルを .part に続きから書き、SHA256 を確かめてから置き換えます。
// 止めた(ctx を終えた)ときは .part を残すので、次は続きから始まります。
func (s *Store) Download(ctx context.Context, e Entry, progress func(Progress)) error {
	if s.Installed(e) {
		return nil
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	u, err := url.Parse(e.URL())
	if err != nil {
		return err
	}
	if u.Scheme != "https" || !allowedHost(u.Hostname()) {
		return errHost
	}
	client := s.Client
	if client == nil {
		client = HFClient()
	}

	part := s.partPath(e)
	f, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	have := fi.Size()
	if have > e.Size {
		have = 0 // 想定より大きいのは壊れている。最初から取り直す
	}
	if err := f.Truncate(have); err != nil {
		return err
	}

	// 途中までの分も含めて SHA256 を計算する(続きから再開しても全体を確かめる)
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, have)); err != nil {
		return err
	}
	if _, err := f.Seek(have, io.SeekStart); err != nil {
		return err
	}

	if have < e.Size {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return err
		}
		if have > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("モデルをダウンロードできませんでした: %w", err)
		}
		defer resp.Body.Close()
		switch {
		case have > 0 && resp.StatusCode == http.StatusPartialContent:
		case resp.StatusCode == http.StatusOK:
			// 続きからを受け付けなかった。最初から書き直す
			if have > 0 {
				have = 0
				h.Reset()
				if err := f.Truncate(0); err != nil {
					return err
				}
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("モデルをダウンロードできませんでした(HTTP %d)", resp.StatusCode)
		}

		w := io.MultiWriter(f, h)
		buf := make([]byte, 1<<20)
		done := have
		last := time.Time{}
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if done+int64(n) > e.Size {
					return errors.New("モデルのファイルが想定より大きいので止めました")
				}
				if _, err := w.Write(buf[:n]); err != nil {
					return err
				}
				done += int64(n)
				if progress != nil && (time.Since(last) > 200*time.Millisecond || done == e.Size) {
					last = time.Now()
					progress(Progress{Done: done, Total: e.Size})
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("ダウンロードが途中で切れました(続きから再開できます): %w", rerr)
			}
		}
		if done != e.Size {
			return fmt.Errorf("ダウンロードが途中で切れました(%d / %d バイト、続きから再開できます)", done, e.Size)
		}
	}

	if got := hex.EncodeToString(h.Sum(nil)); got != e.SHA256 {
		_ = f.Close()
		_ = os.Remove(part)
		return fmt.Errorf("ダウンロードしたモデルの中身が想定と違うので捨てました(SHA256 %s)", got)
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(part, s.Path(e))
}
