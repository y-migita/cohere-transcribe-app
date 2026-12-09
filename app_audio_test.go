package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"live-transcribe/internal/audio"
	"live-transcribe/internal/live"
)

// 録音の音声は、議事録と同じ名前の .m4a として隣に保存し、画面には audioPath から渡す
func TestRecordingAudioIsSavedNextToTranscript(t *testing.T) {
	for _, diarize := range []bool{true, false} {
		t.Run("話者分離="+strconv.FormatBool(diarize), func(t *testing.T) {
			before := len(leftoverTaps(t))
			h := newHarness(t)
			h.app.settings.Diarize = diarize
			h.src.samples = tone(3)
			st, err := h.app.Start("音声", 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(st.File, 0o600); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "音声を流し終える", h.src.played.Load)
			h.app.Stop()
			h.waitState(t, live.StateIdle)
			waitFor(t, "音声を保存", func() bool { return h.app.GetStatus().Audio != "" })

			status := h.app.GetStatus()
			want := strings.TrimSuffix(st.File, ".md") + ".m4a"
			if status.Audio != want {
				t.Fatalf("audio = %q, want %q", status.Audio, want)
			}
			fi, err := os.Stat(want)
			if err != nil {
				t.Fatal(err)
			}
			if fi.Mode().Perm() != 0o600 {
				t.Errorf("音声の権限 %v(議事録と同じ 0600 にする)", fi.Mode().Perm())
			}
			b, _ := os.ReadFile(want)
			pcm, rate, err := audio.DecodeWAV(b)
			if err != nil || rate != 16000 || len(pcm) < len(h.src.samples) {
				t.Fatalf("音声 %d サンプル(%d Hz, %v)、録音 %d サンプル", len(pcm), rate, err, len(h.src.samples))
			}

			// 画面の録音の音声だけを返す
			w := httptest.NewRecorder()
			audioServer{h.app}.ServeHTTP(w, httptest.NewRequest(http.MethodGet, audioPath+"?rec="+strconv.Itoa(status.Rec), nil))
			if w.Code != http.StatusOK || w.Body.Len() != len(b) || w.Header().Get("Content-Type") != "audio/mp4" {
				t.Errorf("音声を返せません: %d, %d バイト, %q", w.Code, w.Body.Len(), w.Header().Get("Content-Type"))
			}
			for _, u := range []string{audioPath + "?rec=" + strconv.Itoa(status.Rec+1), "/other?rec=" + strconv.Itoa(status.Rec)} {
				w := httptest.NewRecorder()
				audioServer{h.app}.ServeHTTP(w, httptest.NewRequest(http.MethodGet, u, nil))
				if w.Code != http.StatusNotFound {
					t.Errorf("%s を返しました(%d)", u, w.Code)
				}
			}
			if !status.Editable {
				t.Error("終わった録音を直せません")
			}
			if n := len(leftoverTaps(t)); n > before {
				t.Errorf("録音の一時ファイルが残っています(%d)", n-before)
			}
			tmps, _ := filepath.Glob(filepath.Join(filepath.Dir(st.File), ".*.tmp"))
			if len(tmps) > 0 {
				t.Errorf("変換の一時ファイルが残っています: %v", tmps)
			}
		})
	}
}

// 同じ名前の音声があれば上書きしない
func TestRecordingAudioDoesNotOverwrite(t *testing.T) {
	h := newHarness(t)
	h.src.samples = tone(2)
	st, err := h.app.Start("上書き", 0)
	if err != nil {
		t.Fatal(err)
	}
	mine := strings.TrimSuffix(st.File, ".md") + ".m4a"
	if err := os.WriteFile(mine, []byte("利用者のファイル"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "音声を流し終える", h.src.played.Load)
	h.app.Stop()
	waitFor(t, "音声を保存", func() bool { return h.app.GetStatus().Audio != "" })
	if got := h.app.GetStatus().Audio; got != strings.TrimSuffix(st.File, ".md")+"_2.m4a" {
		t.Errorf("audio = %q", got)
	}
	if b, _ := os.ReadFile(mine); string(b) != "利用者のファイル" {
		t.Error("同じ名前のファイルを上書きしました")
	}
}

// すぐ止めた録音の音声は残さない
func TestRecordingAudioSkipsTinyRecording(t *testing.T) {
	h := newHarness(t)
	st, err := h.app.Start("短い", 0)
	if err != nil {
		t.Fatal(err)
	}
	h.app.Stop()
	h.waitState(t, live.StateIdle)
	waitFor(t, "後始末を終える", func() bool { return h.app.GetStatus().Editable })
	if a := h.app.GetStatus().Audio; a != "" {
		t.Errorf("audio = %q", a)
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(st.File), "*.m4a")); len(m) > 0 {
		t.Errorf("音声を残しました: %v", m)
	}
}

// 保存する m4a は、取り込みと同じ変換で 16kHz の音声として読み戻せる
func TestEncodeAudioRoundTrip(t *testing.T) {
	if _, err := os.Stat("/usr/bin/afconvert"); err != nil {
		t.Skip("afconvert がありません")
	}
	dir := t.TempDir()
	in, m4a, back := filepath.Join(dir, "in.wav"), filepath.Join(dir, "out.m4a.tmp"), filepath.Join(dir, "back.wav")
	if err := os.WriteFile(in, audio.EncodeWAV(tone(2), 16000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := encodeAudio(context.Background(), in, m4a); err != nil {
		t.Fatal(err)
	}
	if err := convertAudio(context.Background(), m4a, back); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(back)
	pcm, rate, err := audio.DecodeWAV(b)
	if err != nil || rate != 16000 || len(pcm) < 16000*19/10 || len(pcm) > 16000*22/10 {
		t.Fatalf("%d サンプル(%d Hz, %v)", len(pcm), rate, err)
	}
}

// 直せるのは録音・文字起こし・話者分離を終えたあと。直した区間は自動保存と書き出しに反映する
func TestEditSegmentAfterRecording(t *testing.T) {
	h := newHarness(t)
	h.app.settings.Diarize = false
	h.src.samples = tone(3)
	st, err := h.app.Start("編集", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.app.EditSegment(0, live.SegmentEdit{Start: 0, End: 1, Text: "x"}); err == nil || !strings.Contains(err.Error(), "途中は直せません") {
		t.Errorf("録音中に直せました: %v", err)
	}
	waitFor(t, "音声を流し終える", h.src.played.Load)
	h.app.Stop()
	waitFor(t, "後始末を終える", func() bool { return h.app.GetStatus().Editable })
	segs := h.app.GetStatus().Segments
	if len(segs) == 0 {
		t.Fatal("区間がありません")
	}
	seg, err := h.app.EditSegment(segs[0].Seq, live.SegmentEdit{Start: 0.25, End: 2.5, Text: "直した文です"})
	if err != nil {
		t.Fatal(err)
	}
	if seg.Text != "直した文です" {
		t.Fatalf("seg = %+v", seg)
	}
	waitFor(t, "直した文を保存", func() bool {
		b, _ := os.ReadFile(st.File)
		return strings.Contains(string(b), "直した文です")
	})
	out := filepath.Join(t.TempDir(), "out.srt")
	if err := h.app.exportTo(h.app.cur, out, "srt"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if !strings.Contains(string(b), "00:00:00,250 --> 00:00:02,500\n直した文です") {
		t.Errorf("字幕に直した時刻と文がありません:\n%s", b)
	}
}
