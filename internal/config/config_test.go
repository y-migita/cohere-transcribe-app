package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
}

func TestSaveIsPrivateAndRoundTrips(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "LiveTranscribe", "settings.json")}
	want := Defaults()
	want.Model = "mlx-community/cohere-transcribe-2.0-8bit"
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
	_ = os.WriteFile(s.Path, []byte(`{"model":"./nano-4bit","minSeconds":-1,"maxSeconds":0,"saveDir":""}`), 0o600)
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	d := Defaults()
	if got.Model != "./nano-4bit" || got.MinSeconds != d.MinSeconds || got.MaxSeconds != d.MaxSeconds || got.SaveDir != d.SaveDir {
		t.Errorf("got %+v", got)
	}

	// 使えない区切りの長さ(短すぎて発話が区間にならないものも)は、両方デフォルトに戻す
	for _, body := range []string{`{"minSeconds":30,"maxSeconds":10}`, `{"minSeconds":0.01,"maxSeconds":0.02}`, `{"minSeconds":8,"maxSeconds":500}`} {
		_ = os.WriteFile(s.Path, []byte(body), 0o600)
		got, _ = s.Load()
		if got.MinSeconds != d.MinSeconds || got.MaxSeconds != d.MaxSeconds {
			t.Errorf("%s → %+v", body, got)
		}
	}
	_ = os.WriteFile(s.Path, []byte(`{"minSeconds":5,"maxSeconds":40,"language":" en "}`), 0o600)
	if got, _ = s.Load(); got.MinSeconds != 5 || got.MaxSeconds != 40 || got.Language != "en" {
		t.Errorf("valid values must be kept: %+v", got)
	}

	// 壊れた URL・この Mac の外の URL・空のモデルはデフォルトに戻す
	for _, body := range []string{`{"serverUrl":"127.0.0.1:8000","model":"  "}`, `{"serverUrl":"http://192.168.1.10:8000","model":""}`} {
		_ = os.WriteFile(s.Path, []byte(body), 0o600)
		got, _ = s.Load()
		if got.ServerURL != d.ServerURL || got.Model != d.Model {
			t.Errorf("server not repaired: %s → %+v", body, got)
		}
	}

	_ = os.WriteFile(s.Path, []byte(`{broken`), 0o600)
	if got, err := s.Load(); err == nil || got != Defaults() {
		t.Errorf("broken json should return defaults and an error: %+v %v", got, err)
	}
}

// Cohere API にも送れた頃の設定ファイルは、ローカルの接続先とモデルを引き継ぐ。
func TestLoadMigratesOldSettings(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "settings.json")}
	_ = os.WriteFile(s.Path, []byte(`{"apiKey":"k","backend":"local","localUrl":"http://127.0.0.1:9000","localModel":"./nano-4bit",
		"model":"cohere-transcribe-2.0","mode":"clean","language":"en"}`), 0o600)
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.ServerURL != "http://127.0.0.1:9000" || got.Model != "./nano-4bit" || got.Language != "en" {
		t.Errorf("got %+v", got)
	}

	// ローカルを使っていなかったファイル(model が Cohere API のモデル名)はデフォルトのモデルにする
	_ = os.WriteFile(s.Path, []byte(`{"apiKey":"k","backend":"cohere","model":"cohere-transcribe-2.0-nano"}`), 0o600)
	got, _ = s.Load()
	if got.ServerURL != DefaultServerURL || got.Model != DefaultModel {
		t.Errorf("got %+v", got)
	}

	// 保存し直すと古い項目(API キーを含む)は消える
	if err := s.Save(got); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(s.Path)
	for _, k := range []string{`"apiKey"`, `"backend"`, `"localUrl"`, `"mode"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("%s is still saved: %s", k, b)
		}
	}
}

// 今の形式のファイルなら、スラッシュのないモデル名(手元のフォルダ名など)もそのまま使う。
func TestLoadKeepsModelWithoutSlashInNewFormat(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "settings.json")}
	_ = os.WriteFile(s.Path, []byte(`{"serverUrl":"http://127.0.0.1:8000","model":"nano-4bit"}`), 0o600)
	if got, _ := s.Load(); got.Model != "nano-4bit" {
		t.Errorf("model = %q", got.Model)
	}
}

func TestValidServerURL(t *testing.T) {
	for in, want := range map[string]bool{
		"http://127.0.0.1:8000": true, " http://localhost:9000/ ": true, "http://[::1]:8000": true, "https://127.0.0.2": true,
		"127.0.0.1:8000": false, "ftp://x": false, "http://": false, "": false,
		// この Mac の外や、パス・クエリ付きは送り先にしない
		"https://asr.local": false, "http://192.168.1.10:8000": false, "http://example.com": false,
		"http://127.0.0.1:8000/v1": false, "http://127.0.0.1:8000?x=1": false, "http://u:p@127.0.0.1:8000": false,
		"http://127.0.0.1:8000?": false, "http://127.0.0.1:8000#": false, "http://127.0.0.1:65536": false, "http://127.0.0.1:0": false,
	} {
		if ValidServerURL(in) != want {
			t.Errorf("ValidServerURL(%q) != %v", in, want)
		}
	}
}
