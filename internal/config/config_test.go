package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"live-transcribe/internal/models"
)

func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "none", "settings.json")}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got != Defaults() {
		t.Errorf("got %+v", got)
	}
	if !got.Diarize || got.Model != models.DefaultTranscribe || got.Diarizer != models.DefaultDiarize {
		t.Errorf("defaults = %+v", got)
	}
}

func TestSaveIsPrivateAndRoundTrips(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "LiveTranscribe", "settings.json")}
	want := Defaults()
	want.Model = models.Transcribe2Nano
	want.Diarize = false
	want.Diarizer = models.Sortformer4
	want.Language = "en"
	want.DeviceID = "abcd"
	if err := s.Save(want); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("settings.json perm = %o, want 600", perm)
	}
	if dir, _ := os.Stat(filepath.Dir(s.Path)); dir.Mode().Perm() != 0o700 {
		t.Errorf("dir perm = %o, want 700", dir.Mode().Perm())
	}
	got, err := s.Load()
	if err != nil || got != want {
		t.Errorf("round trip = %+v, %v", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(s.Path), ".settings-*.tmp")); len(left) > 0 {
		t.Errorf("temporary file left behind: %v", left)
	}
}

func TestLoadRepairsBadValues(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "settings.json")}
	d := Defaults()

	// 使えない区切りの長さ(短すぎて発話が区間にならないものも)は、両方デフォルトに戻す
	for _, body := range []string{`{"minSeconds":30,"maxSeconds":10}`, `{"minSeconds":0.01,"maxSeconds":0.02}`, `{"minSeconds":8,"maxSeconds":500}`, `{"minSeconds":-1,"maxSeconds":0}`} {
		_ = os.WriteFile(s.Path, []byte(body), 0o600)
		got, _ := s.Load()
		if got.MinSeconds != d.MinSeconds || got.MaxSeconds != d.MaxSeconds || got.SaveDir != d.SaveDir {
			t.Errorf("%s → %+v", body, got)
		}
	}
	_ = os.WriteFile(s.Path, []byte(`{"minSeconds":5,"maxSeconds":40,"language":" en "}`), 0o600)
	if got, _ := s.Load(); got.MinSeconds != 5 || got.MaxSeconds != 40 || got.Language != "en" {
		t.Errorf("valid values must be kept: %+v", got)
	}

	// 知らないモデル・役割の違うモデルは一覧のモデルに直す
	for _, body := range []string{
		`{"model":"  ","diarizer":""}`,
		`{"model":"` + models.Nemotron3Diar + `","diarizer":"` + models.Transcribe2 + `"}`,
		`{"model":"./nano-4bit-folder-x","diarizer":"what"}`,
	} {
		_ = os.WriteFile(s.Path, []byte(body), 0o600)
		got, _ := s.Load()
		if !ValidModel(got.Model, models.KindTranscribe) || got.Diarizer != d.Diarizer {
			t.Errorf("not repaired: %s → %+v", body, got)
		}
	}

	_ = os.WriteFile(s.Path, []byte(`{broken`), 0o600)
	if got, err := s.Load(); err == nil || got != Defaults() {
		t.Errorf("broken json should return defaults and an error: %+v %v", got, err)
	}
}

// mlx-audio のサーバーを使っていた頃の設定ファイルは、モデルを一覧の ID に直し、話者分離を使う設定にする。
func TestLoadMigratesServerSettings(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "settings.json")}
	for old, want := range map[string]string{
		"CohereLabs/cohere-transcribe-2.0":              models.Transcribe2,
		"mlx-community/cohere-transcribe-2.0-8bit":      models.Transcribe2,
		"CohereLabs/cohere-transcribe-2.0-nano":         models.Transcribe2Nano,
		"mlx-community/cohere-transcribe-2.0-nano-8bit": models.Transcribe2Nano,
	} {
		_ = os.WriteFile(s.Path, []byte(`{"serverUrl":"http://127.0.0.1:8000","model":"`+old+`","language":"en"}`), 0o600)
		got, err := s.Load()
		if err != nil {
			t.Fatal(err)
		}
		if got.Model != want || !got.Diarize || got.Diarizer != DefaultDiarizer || got.Language != "en" {
			t.Errorf("%s → %+v", old, got)
		}
	}
	// 保存し直すと古い項目は消える
	got, _ := s.Load()
	if err := s.Save(got); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(s.Path)
	if strings.Contains(string(b), `"serverUrl"`) {
		t.Errorf("serverUrl is still saved: %s", b)
	}
	// 話者分離を切った設定はそのまま
	_ = os.WriteFile(s.Path, []byte(`{"model":"`+models.Transcribe2+`","diarize":false}`), 0o600)
	if got, _ := s.Load(); got.Diarize {
		t.Errorf("diarize=false が戻りました")
	}
}
