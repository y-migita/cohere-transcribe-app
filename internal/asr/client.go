// Package asr は文字起こしの要求と結果の型と、OpenAI 互換の /v1/audio/transcriptions を呼ぶ
// HTTP クライアントです。アプリはエンジン(internal/engine)で文字起こしするので、
// クライアントは E2E で偽サーバーに送るときだけ使います(mlx-audio の mlx_audio.server とも話せます)。
package asr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultBaseURL = "http://127.0.0.1:8000"
	// 重みは Hugging Face のもの。初回のリクエストでサーバーがダウンロードする
	ModelTranscribe2     = "CohereLabs/cohere-transcribe-2.0"
	ModelTranscribe2Nano = "CohereLabs/cohere-transcribe-2.0-nano"
)

// Request は 1 回の文字起こしの入力です。
type Request struct {
	FileName string
	Audio    []byte // 16kHz モノラルの WAV
	Model    string // Hugging Face の ID かパス。空なら ModelTranscribe2
	Language string // ISO-639-1 か "auto"。空なら "auto"
}

// Word は単語ごとのタイムスタンプ(秒)です。
type Word struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// Result は 1 区間の文字起こしです。
type Result struct {
	Text     string
	Duration float64
	Language string
	Words    []Word
}

// APIError はサーバーが 2xx 以外を返したときのエラーです。
type APIError struct {
	Status  int
	Message string
}

// Retryable は待てば直る可能性があるエラーかどうかを返します。
func (e *APIError) Retryable() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	return fmt.Sprintf("文字起こしサーバーのエラー (%d): %s", e.Status, msg)
}

type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

func New(baseURL string) *Client {
	return &Client{
		BaseURL: baseURL,
		HTTPClient: &http.Client{
			// 初回はモデルのダウンロードと読み込みを待つので長めにする
			Timeout: 10 * time.Minute,
			// 会議の音声をこの Mac の外へ転送させない
			CheckRedirect: func(*http.Request, []*http.Request) error { return errRedirect },
			Transport:     loopbackTransport(),
		},
	}
}

// lookupIP は名前の解決です(テストで、localhost が外の IP を指す場合を作るために差し替える)。
var lookupIP = net.DefaultResolver.LookupIPAddr

// loopbackTransport は、つなぐ直前に接続先の IP を確かめ、この Mac の中(ループバック)にしかつながない
// トランスポートです。localhost の名前解決が外の IP を指していても、そこへは送りません。プロキシも使いません。
func loopbackTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		var ips []net.IP
		if ip := net.ParseIP(host); ip != nil {
			ips = []net.IP{ip}
		} else {
			found, err := lookupIP(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, a := range found {
				ips = append(ips, a.IP)
			}
		}
		var last error
		for _, ip := range ips {
			if !ip.IsLoopback() {
				continue // この Mac の外の IP にはつながない
			}
			c, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return c, nil
			}
			last = err
		}
		if last != nil {
			return nil, last
		}
		return nil, refused("文字起こしサーバー(%s)の名前がこの Mac の外の IP を指しているので、送りません", host)
	}
	return t
}

// ErrRefused は送り先の URL やリダイレクトを受け付けなかったときのエラーです。
// 送り直しても結果は変わらないので、再送の対象にしません。
var ErrRefused = errors.New("送り先を受け付けませんでした")

type refusedError struct{ msg string }

func (e *refusedError) Error() string        { return e.msg }
func (e *refusedError) Is(target error) bool { return target == ErrRefused }

func refused(format string, args ...any) error {
	return &refusedError{msg: fmt.Sprintf(format, args...)}
}

var errRedirect = refused("文字起こしサーバーがリダイレクトを返しました。音声を別の場所へ送らないよう、従いません")

// CheckBaseURL は送り先がこの Mac の中(127.0.0.1・::1・localhost)で、
// http://127.0.0.1:8000 のようにパスやクエリのない形かを確かめます。
func CheckBaseURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if strings.ContainsAny(raw, "?#") {
		return refused("文字起こしサーバーの URL にはパスやクエリを付けず、http://127.0.0.1:8000 のように書いてください")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return refused("文字起こしサーバーの URL は http://127.0.0.1:8000 のように書いてください")
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return refused("文字起こしサーバーの URL にはパスやクエリを付けず、http://127.0.0.1:8000 のように書いてください")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return refused("文字起こしサーバーのポート番号は 1〜65535 で書いてください(%s)", port)
		}
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return refused("文字起こしサーバーはこの Mac の中(127.0.0.1 か localhost)だけに置けます。%s には送りません", host)
	}
	return nil
}

// Transcribe は 1 区間を送ります。mlx-audio のサーバーは整形のモードを受け付けないので、常に話したとおりになります。
func (c *Client) Transcribe(ctx context.Context, req Request) (*Result, error) {
	if len(req.Audio) == 0 {
		return nil, errors.New("音声データが空です")
	}
	model := req.Model
	if model == "" {
		model = ModelTranscribe2
	}
	lang := req.Language
	if lang == "" {
		lang = "auto" // 送らないとモデルのデフォルト(英語)になる
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, f := range [][2]string{
		{"model", model},
		{"language", lang},
		{"response_format", "verbose_json"},
		{"word_timestamps", "true"},
	} {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			return nil, err
		}
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filepath.Base(req.FileName)))
	h.Set("Content-Type", "audio/wav")
	fw, err := mw.CreatePart(h)
	if err != nil {
		return nil, err
	}
	if _, err := fw.Write(req.Audio); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	if err := CheckBaseURL(base); err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/audio/transcriptions", &body)
	if err != nil {
		return nil, fmt.Errorf("文字起こしサーバーの URL が不正です(%s): %w", base, err)
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	httpReq.Header.Set("Accept", "application/json")

	hc := c.HTTPClient
	if hc == nil {
		hc = New(base).HTTPClient // ループバックだけにつなぎ、リダイレクトにも従わない
	}
	resp, err := hc.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errRedirect) {
			return nil, errRedirect
		}
		if strings.Contains(err.Error(), "Location") {
			// 壊れたリダイレクト(Location が読めない)も、従わず送り直さない
			return nil, errRedirect
		}
		return nil, fmt.Errorf("文字起こしサーバー(%s)に接続できませんでした。mise run local-server で起動しているか確かめてください: %w", base, err)
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Status: resp.StatusCode, Message: errorMessage(raw)}
	}
	if readErr != nil {
		return nil, readErr
	}
	return parse(raw)
}

// errorMessage は FastAPI の {"detail": ...} などからメッセージを取り出します。
func errorMessage(raw []byte) string {
	var e struct {
		Detail  any    `json:"detail"`
		Error   any    `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &e) == nil {
		for _, v := range []any{e.Detail, e.Error, e.Message} {
			switch t := v.(type) {
			case string:
				if t != "" {
					return t
				}
			case nil:
			default:
				if b, err := json.Marshal(t); err == nil {
					return string(b)
				}
			}
		}
	}
	return strings.TrimSpace(string(raw))
}

// response は mlx-audio の verbose_json(モデルの出力そのまま)です。
// 単語の時刻は segments[].words に入り、音声の先頭からの秒です。
type response struct {
	Text     *string    `json:"text"`
	Language string     `json:"language"`
	Words    []wireWord `json:"words"`
	Segments []struct {
		Start float64    `json:"start"`
		End   float64    `json:"end"`
		Text  string     `json:"text"`
		Words []wireWord `json:"words"`
	} `json:"segments"`
}

// wireWord は時刻が欠けているか(0 秒と区別する)を見るための形です。
type wireWord struct {
	Word  string   `json:"word"`
	Start *float64 `json:"start"`
	End   *float64 `json:"end"`
}

func parse(raw []byte) (*Result, error) {
	var r response
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("文字起こしサーバーのレスポンスを読めませんでした: %w", err)
	}
	if r.Text == nil {
		return nil, errors.New("文字起こしサーバーのレスポンスに text がありません")
	}
	out := &Result{Text: strings.TrimSpace(*r.Text), Language: r.Language}
	words := r.Words
	for _, s := range r.Segments {
		if len(r.Words) == 0 { // 上に words があればそちらを使う(二重にしない)
			words = append(words, s.Words...)
		}
		out.Duration = max(out.Duration, s.End)
	}
	out.Words = wordTimes(words)
	return out, nil
}

// wordTimes は単語の時刻を返します。1 語でも時刻が欠けているか前後が逆なら、
// 字幕の時刻を誤らないように単語の時刻はすべて使いません。
func wordTimes(in []wireWord) []Word {
	out := make([]Word, 0, len(in))
	for _, w := range in {
		if w.Start == nil || w.End == nil || *w.End < *w.Start {
			return nil
		}
		out = append(out, Word{Word: strings.TrimSpace(w.Word), Start: *w.Start, End: *w.End})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
