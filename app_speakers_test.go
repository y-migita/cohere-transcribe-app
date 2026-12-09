package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"live-transcribe/internal/audio"
	"live-transcribe/internal/live"
	"live-transcribe/internal/models"
)

// leftoverTaps は録音全体の一時ファイルが残っていないかを見ます。
func leftoverTaps(t *testing.T) []string {
	t.Helper()
	got, _ := filepath.Glob(filepath.Join(os.TempDir(), "livetranscribe-rec-*.pcm"))
	return got
}

func TestDiarizeAfterRecordingLabelsTranscript(t *testing.T) {
	before := len(leftoverTaps(t))
	h := newHarness(t)
	h.client.words = true
	h.spans = []live.SpeakerSpan{{Speaker: 1, Start: 0, End: 9.6}, {Speaker: 2, Start: 9.6, End: 60}}
	h.src.samples = append(append(tone(9), make([]int16, 16000)...), tone(3)...)
	st, err := h.app.Start("話者", 0)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "音声を流し終える", h.src.played.Load)
	h.app.Stop()
	h.waitState(t, live.StateIdle)

	h.mu.Lock()
	diarized := h.diarized
	h.mu.Unlock()
	if diarized < len(h.src.samples) {
		t.Fatalf("話者分離に渡した音声 %d サンプル、録音 %d サンプル", diarized, len(h.src.samples))
	}
	if got := h.states(); !contains(got, string(stateSpeakers)) {
		t.Errorf("「話者を分けています」を出していません: %v", got)
	}
	status := h.app.GetStatus()
	if status.Speakers != 2 {
		t.Errorf("人数 %d", status.Speakers)
	}
	segs := status.Segments
	if len(segs) != 2 || len(segs[0].Utterances) == 0 || segs[0].Utterances[0].Speaker != 1 || segs[1].Utterances[0].Speaker != 2 {
		t.Fatalf("segments = %+v", segs)
	}
	waitFor(t, "話者付きで保存", func() bool {
		b, _ := os.ReadFile(st.File)
		return strings.Contains(string(b), "話者1:") && strings.Contains(string(b), "話者2:")
	})
	if n := len(leftoverTaps(t)); n > before {
		t.Errorf("録音の一時ファイルが残っています(%d)", n-before)
	}
}

func TestDiarizeFailureKeepsTranscript(t *testing.T) {
	h := newHarness(t)
	h.diarErr = errors.New("壊れたモデル")
	h.src.samples = tone(9)
	st, err := h.app.Start("失敗", 0)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "音声を流し終える", h.src.played.Load)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	if e := h.app.GetStatus().Error; !strings.Contains(e, "話者を分けられませんでした") || !strings.Contains(e, "壊れたモデル") {
		t.Errorf("error = %q", e)
	}
	b, _ := os.ReadFile(st.File)
	if !strings.Contains(string(b), "発話") || strings.Contains(string(b), "話者1") {
		t.Errorf("文字起こしが残っていないか、話者が付いています:\n%s", b)
	}
}

func TestNoDiarizerModelRecordsWithoutSpeakers(t *testing.T) {
	h := newHarness(t)
	h.app.p.installed = func(_ *models.Store, e models.Entry) bool { return e.Kind == models.KindTranscribe }
	h.src.samples = tone(9)
	if _, err := h.app.Start("モデルなし", 0); err != nil {
		t.Fatal(err)
	}
	if e := h.app.GetStatus().Error; !strings.Contains(e, "話者分離のモデル") {
		t.Errorf("知らせていません: %q", e)
	}
	waitFor(t, "音声を流し終える", h.src.played.Load)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.diarized != 0 {
		t.Error("モデルがないのに話者分離を呼びました")
	}
}

func TestDiarizeOffSkipsIt(t *testing.T) {
	h := newHarness(t)
	h.app.settings.Diarize = false
	h.src.samples = tone(9)
	if _, err := h.app.Start("切る", 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "音声を流し終える", h.src.played.Load)
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.diarized != 0 {
		t.Error("切っているのに話者分離を呼びました")
	}
}

func TestStartFailsWhenModelMissing(t *testing.T) {
	h := newHarness(t)
	h.app.p.newTranscriber = func(string) (live.Transcriber, error) { return nil, &errModelMissing{name: "テスト"} }
	_, err := h.app.Start("なし", 0)
	if err == nil || !strings.Contains(err.Error(), "ダウンロード") {
		t.Fatalf("err = %v", err)
	}
	if st := h.app.GetStatus(); st.State != live.StateIdle || st.File != "" {
		t.Errorf("status = %+v", st)
	}
	if files, _ := filepath.Glob(filepath.Join(h.app.settings.SaveDir, "*.md")); len(files) != 0 {
		t.Errorf("ファイルを作りました: %v", files)
	}
}

// blockingDiarize は ctx が終わるまで戻らない話者分離です。
func TestCloseDuringDiarizeWaitsThenCancelsAtDeadline(t *testing.T) {
	h := newHarness(t)
	h.app.p.quitAfter = 100 * time.Millisecond
	h.app.p.cancelGrace = 10 * time.Millisecond
	started := make(chan struct{})
	h.app.p.diarize = func(ctx context.Context, _ string, _ []float32) ([]live.SpeakerSpan, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	h.src.samples = tone(9)
	st, err := h.app.Start("閉じる", 0)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "音声を流し終える", h.src.played.Load)
	h.app.Stop()
	<-started
	if !h.app.beforeClose(context.Background()) {
		t.Fatal("話者を分けている途中で閉じさせました")
	}
	waitFor(t, "期限で打ち切って終了", func() bool { return h.quitCount() == 1 })
	b, _ := os.ReadFile(st.File)
	if !strings.Contains(string(b), "発話") {
		t.Errorf("文字起こしが保存されていません:\n%s", b)
	}
}

func writeWAV(t *testing.T, path string, samples []int16) {
	t.Helper()
	if err := os.WriteFile(path, audio.EncodeWAV(samples, 16000), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestImportTranscribesWholeFileAndStops(t *testing.T) {
	h := newHarness(t)
	var parts []int16
	for range 12 {
		parts = append(parts, tone(5)...)
		parts = append(parts, make([]int16, 20000)...)
	}
	in := filepath.Join(h.dir, "録音 データ.m4a")
	writeWAV(t, in, parts)
	h.client.words = true
	h.spans = []live.SpeakerSpan{{Speaker: 1, Start: 0, End: 1000}}

	st, err := h.app.importFile(in, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st.Title != "録音 データ" || st.Imported < 74 || st.Imported > 76 {
		t.Errorf("status = %+v", st)
	}
	h.waitState(t, live.StateIdle) // 流し終えたら自分で止まる
	status := h.app.GetStatus()
	if len(status.Segments) < 6 {
		t.Fatalf("区間が少ない: %d", len(status.Segments))
	}
	for _, seg := range status.Segments {
		if seg.Status != live.StatusDone {
			t.Fatalf("終わっていない区間: %+v", seg)
		}
	}
	h.mu.Lock()
	diarized := h.diarized
	h.mu.Unlock()
	if diarized != len(parts) {
		t.Errorf("話者分離に渡した音声 %d、ファイル %d", diarized, len(parts))
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "livetranscribe-import-*")); len(left) > 0 {
		for _, l := range left {
			if fi, err := os.Stat(l); err == nil && time.Since(fi.ModTime()) < time.Minute {
				t.Errorf("変換した一時ファイルが残っています: %s", l)
			}
		}
	}
}

func TestImportRejectsEmptyAndBrokenFiles(t *testing.T) {
	h := newHarness(t)
	empty := filepath.Join(h.dir, "empty.wav")
	writeWAV(t, empty, make([]int16, 100))
	if _, err := h.app.importFile(empty, 0); err == nil || !strings.Contains(err.Error(), "音声が入っていません") {
		t.Errorf("空のファイルで %v", err)
	}
	h.app.p.convertAudio = func(context.Context, string, string) error { return errors.New("対応していない形式") }
	if _, err := h.app.importFile(filepath.Join(h.dir, "x.mp3"), 0); err == nil || !strings.Contains(err.Error(), "対応していない形式") {
		t.Errorf("変換できないファイルで %v", err)
	}
	if st := h.app.GetStatus(); st.State != live.StateIdle {
		t.Errorf("state = %s", st.State)
	}
}

func TestConvertAudioWithAfconvert(t *testing.T) {
	if _, err := os.Stat("/usr/bin/afconvert"); err != nil {
		t.Skip("afconvert がありません")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "in.wav")
	// 44.1kHz・ステレオの WAV を作る
	src := make([]int16, 44100*2)
	for i := range src {
		src[i] = int16((i % 200) * 50)
	}
	b := audio.EncodeWAV(src, 44100)
	b[22] = 2                // チャンネル数
	putLE32(b[28:], 44100*4) // バイト毎秒
	b[32] = 4                // ブロックの大きさ
	if err := os.WriteFile(in, b, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.wav")
	if err := convertAudio(context.Background(), in, out); err != nil {
		t.Fatal(err)
	}
	ob, _ := os.ReadFile(out)
	pcm, rate, err := audio.DecodeWAV(ob)
	if err != nil || rate != 16000 {
		t.Fatalf("rate=%d err=%v", rate, err)
	}
	if sec := float64(len(pcm)) / 16000; sec < 0.95 || sec > 1.05 {
		t.Errorf("長さ %.2f 秒(1 秒のはず)", sec)
	}
	if err := convertAudio(context.Background(), filepath.Join(dir, "none.mp3"), out); err == nil {
		t.Error("ないファイルで通りました")
	}
}

// m4a(AAC)からの変換では afconvert が WAVE_FORMAT_EXTENSIBLE の WAV を書くので、それも読めること。
func TestConvertAudioFromM4A(t *testing.T) {
	if _, err := os.Stat("/usr/bin/afconvert"); err != nil {
		t.Skip("afconvert がありません")
	}
	dir := t.TempDir()
	wav := filepath.Join(dir, "in.wav")
	src := make([]int16, 48000*2)
	for i := range src {
		src[i] = int16((i % 120) * 200)
	}
	if err := os.WriteFile(wav, audio.EncodeWAV(src, 48000), 0o600); err != nil {
		t.Fatal(err)
	}
	m4a := filepath.Join(dir, "in.m4a")
	if b, err := exec.Command("/usr/bin/afconvert", "-f", "m4af", "-d", "aac", wav, m4a).CombinedOutput(); err != nil {
		t.Fatalf("m4a を作れませんでした: %v %s", err, b)
	}
	out := filepath.Join(dir, "out.wav")
	if err := convertAudio(context.Background(), m4a, out); err != nil {
		t.Fatal(err)
	}
	ob, _ := os.ReadFile(out)
	pcm, rate, err := audio.DecodeWAV(ob)
	if err != nil || rate != 16000 {
		t.Fatalf("rate=%d err=%v", rate, err)
	}
	if sec := float64(len(pcm)) / 16000; sec < 1.9 || sec > 2.1 {
		t.Errorf("長さ %.2f 秒(2 秒のはず)", sec)
	}
}

func putLE32(b []byte, v uint32) {
	b[0], b[1], b[2], b[3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestDownloadModelReportsProgressAndInstalls(t *testing.T) {
	h := newHarness(t)
	h.app.p.installed = func(s *models.Store, e models.Entry) bool { return s.Installed(e) }
	e, _ := models.Find(models.Sortformer4)
	served := 0
	h.app.models.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		served++
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusOK)
		_, _ = rec.Write([]byte("short"))
		return rec.Result(), nil
	})}
	if err := h.app.DownloadModel(e.ID); err != nil {
		t.Fatal(err)
	}
	var last ModelStatus
	waitFor(t, "ダウンロードの終わり", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		for i := len(h.events) - 1; i >= 0; i-- {
			if h.events[i].name == EventModel {
				last = h.events[i].data.(ModelStatus)
				return !last.Downloading
			}
		}
		return false
	})
	// 中身が足りないので失敗として知らせ、入れない
	if last.Installed || last.Error == "" || served != 1 {
		t.Errorf("last = %+v served=%d", last, served)
	}
	for _, m := range h.app.ListModels() {
		if m.ID == e.ID && (m.Installed || m.Downloading) {
			t.Errorf("list = %+v", m)
		}
	}
	if err := h.app.DownloadModel("none"); err == nil {
		t.Error("一覧にないモデルを受け付けました")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRemoveStaleTempKeepsFreshAndOtherFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	write := func(name string, age time.Duration) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	stale := write("livetranscribe-rec-1.pcm", 2*time.Hour)
	fresh := write("livetranscribe-rec-2.pcm", time.Minute) // 録音中
	other := write("other-rec.pcm", 3*time.Hour)
	importDir := filepath.Join(dir, "livetranscribe-import-1")
	if err := os.Mkdir(importDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(importDir, now.Add(-2*time.Hour), now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}

	removeStaleTemp(dir, now)
	for path, want := range map[string]bool{stale: false, importDir: false, fresh: true, other: true} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s: 残っている=%v, 期待=%v", filepath.Base(path), err == nil, want)
		}
	}
}
