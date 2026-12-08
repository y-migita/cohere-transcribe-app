package asr

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mlx-audio の verbose_json(Cohere Transcribe 2、word_timestamps=true)の形
const verboseJSON = `{
  "text": "それでは定例を始めます",
  "segments": [{"start": 0.0, "end": 9.2, "text": "それでは定例を始めます",
    "words": [{"word": "それでは", "start": 0.12, "end": 0.6}, {"word": " 定例を", "start": 0.7, "end": 1.3}, {"word": "始めます", "start": 1.4, "end": 2.0}]}],
  "language": "ja",
  "prompt_tokens": 6, "generation_tokens": 9, "total_tokens": 15, "total_time": 0.8
}`

func TestTranscribeSendsOpenAICompatibleForm(t *testing.T) {
	var fields map[string]string
	var fileName, fileType string
	var fileBytes int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" || r.Method != http.MethodPost {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("API キーのようなものは送らないこと")
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		fields = map[string]string{}
		for k, v := range r.MultipartForm.Value {
			fields[k] = v[0]
		}
		fh := r.MultipartForm.File["file"][0]
		fileName, fileType = fh.Filename, fh.Header.Get("Content-Type")
		f, _ := fh.Open()
		b, _ := io.ReadAll(f)
		fileBytes = len(b)
		_, _ = io.WriteString(w, verboseJSON)
	}))
	defer srv.Close()

	res, err := New(srv.URL+"/").Transcribe(context.Background(), Request{
		FileName: "chunk-00003.wav", Audio: []byte("RIFF....WAVE"), Model: ModelTranscribe2Nano, Language: "ja",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"model": ModelTranscribe2Nano, "language": "ja", "response_format": "verbose_json", "word_timestamps": "true",
	}
	if len(fields) != len(want) {
		t.Errorf("fields = %v(transcript_mode は mlx-audio が受け付けないので送らない)", fields)
	}
	for k, v := range want {
		if fields[k] != v {
			t.Errorf("%s = %q, want %q", k, fields[k], v)
		}
	}
	if fileName != "chunk-00003.wav" || fileType != "audio/wav" || fileBytes != 12 {
		t.Errorf("file = %s %s %d", fileName, fileType, fileBytes)
	}
	if res.Text != "それでは定例を始めます" || res.Language != "ja" || res.Duration != 9.2 {
		t.Errorf("result = %+v", res)
	}
	if len(res.Words) != 3 || res.Words[1] != (Word{Word: "定例を", Start: 0.7, End: 1.3}) {
		t.Errorf("words = %+v(segments[].words を平らにして前後の空白を落とす)", res.Words)
	}
}

func TestTranscribeDefaultsLanguageToAuto(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		if got := r.FormValue("language"); got != "auto" {
			t.Errorf("language = %q(送らないとモデルが英語として扱う)", got)
		}
		if got := r.FormValue("model"); got != ModelTranscribe2 {
			t.Errorf("model = %q", got)
		}
		_, _ = io.WriteString(w, `{"text": "hi", "segments": []}`)
	}))
	defer srv.Close()
	if _, err := New(srv.URL).Transcribe(context.Background(), Request{FileName: "a.wav", Audio: []byte{1}}); err != nil {
		t.Fatal(err)
	}
}

func TestTranscribeErrors(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		wantMsg   string
		retryable bool
	}{
		{"FastAPI の detail", 422, `{"detail": [{"loc": ["body", "file"], "msg": "Field required"}]}`, "Field required", false},
		{"モデルの読み込み失敗", 500, `{"detail": "This checkpoint does not contain word timestamp heads"}`, "word timestamp heads", true},
		{"テキストの本文", 503, "busy", "busy", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			_, err := New(srv.URL).Transcribe(context.Background(), Request{FileName: "a.wav", Audio: []byte{1}})
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Status != tc.status || apiErr.Retryable() != tc.retryable {
				t.Fatalf("err = %#v", err)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) || !strings.HasPrefix(err.Error(), "文字起こしサーバーのエラー") {
				t.Errorf("message = %q", err.Error())
			}
		})
	}
}

func TestTranscribeConnectionAndBodyErrors(t *testing.T) {
	_, err := New("http://127.0.0.1:1").Transcribe(context.Background(), Request{FileName: "a.wav", Audio: []byte{1}})
	if err == nil || !strings.Contains(err.Error(), "mise run local-server") {
		t.Errorf("err = %v", err)
	}
	if _, err := New("").Transcribe(context.Background(), Request{FileName: "a.wav"}); err == nil {
		t.Error("空の音声は送らないこと")
	}
	for _, body := range []string{`{}`, `{"text": null}`, `not json`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
		if _, err := New(srv.URL).Transcribe(context.Background(), Request{FileName: "a.wav", Audio: []byte{1}}); err == nil {
			t.Errorf("%s は失敗にすること(空の結果で音声を捨てない)", body)
		}
		srv.Close()
	}
}

func TestTranscribeDoesNotFollowRedirects(t *testing.T) {
	var hits int
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	_, err := New(srv.URL).Transcribe(context.Background(), Request{Audio: []byte("RIFF")})
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "リダイレクト") {
		t.Fatalf("err = %v", err)
	}
	if hits != 0 {
		t.Errorf("リダイレクト先に %d 回送った", hits)
	}
}

func TestTranscribeRefusesHostsOutsideThisMac(t *testing.T) {
	for _, base := range []string{"http://192.168.1.10:8000", "https://asr.example.com", "http://127.0.0.1:8000/v1"} {
		_, err := New(base).Transcribe(context.Background(), Request{Audio: []byte("RIFF")})
		if !errors.Is(err, ErrRefused) {
			t.Errorf("%s: err = %v", base, err)
		}
	}
}

func TestTranscribeDoesNotResendOnBrokenRedirect(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Location", "http://[::1")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	_, err := New(srv.URL).Transcribe(context.Background(), Request{Audio: []byte("RIFF")})
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v", err)
	}
	if hits != 1 {
		t.Errorf("hits = %d", hits)
	}
}

func TestParseDropsWordTimesWhenAnyIsMissing(t *testing.T) {
	cases := map[string]string{
		"start が欠けている": `{"text":"a b","segments":[{"start":0,"end":2,"words":[{"word":"a","end":0.5},{"word":"b","start":0.6,"end":1.2}]}]}`,
		"end が欠けている":   `{"text":"a b","words":[{"word":"a","start":0.1,"end":0.5},{"word":"b","start":0.6}]}`,
		"前後が逆":         `{"text":"a","words":[{"word":"a","start":0.9,"end":0.5}]}`,
	}
	for name, raw := range cases {
		r, err := parse([]byte(raw))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.Words != nil {
			t.Errorf("%s: 欠けた時刻を 0 秒として使った: %+v", name, r.Words)
		}
	}
	r, err := parse([]byte(`{"text":"a","segments":[{"start":0,"end":2,"words":[{"word":" a ","start":0,"end":0.5}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Words) != 1 || r.Words[0] != (Word{Word: "a", Start: 0, End: 0.5}) {
		t.Errorf("0 秒から始まる単語は使うこと: %+v", r.Words)
	}
}

// localhost の名前解決が外の IP を指していたら送らない。ループバックを指していれば送る。
func TestLocalhostIsOnlyDialedOnLoopback(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"text":"はい"}`))
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	orig := lookupIP
	defer func() { lookupIP = orig }()

	lookupIP = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.10")}}, nil // 外の IP
	}
	_, err := New("http://localhost:"+port).Transcribe(context.Background(), Request{FileName: "a.wav", Audio: []byte{1}})
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("外の IP を指す localhost に送ろうとした: %v", err)
	}

	lookupIP = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.10")}, {IP: net.ParseIP("127.0.0.1")}}, nil
	}
	if _, err := New("http://localhost:"+port).Transcribe(context.Background(), Request{FileName: "a.wav", Audio: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Errorf("hits = %d", hits)
	}
}
