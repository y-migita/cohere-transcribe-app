// Package config はアプリの設定を保存します。
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"live-transcribe/internal/asr"
)

const (
	DefaultServerURL = "http://127.0.0.1:8000"
	DefaultModel     = "CohereLabs/cohere-transcribe-2.0"
)

type Settings struct {
	// ServerURL は文字起こしサーバー(mlx-audio の mlx_audio.server)の URL
	ServerURL string `json:"serverUrl"`
	// Model は Hugging Face の ID か、変換したモデルのフォルダのパス
	Model    string `json:"model"`
	Language string `json:"language"`
	DeviceID string `json:"deviceId"`
	SaveDir  string `json:"saveDir"`
	// MinSeconds / MaxSeconds は 1 区間の長さ
	MinSeconds float64 `json:"minSeconds"`
	MaxSeconds float64 `json:"maxSeconds"`
}

func Defaults() Settings {
	home, _ := os.UserHomeDir()
	return Settings{
		ServerURL:  DefaultServerURL,
		Model:      DefaultModel,
		Language:   "ja",
		SaveDir:    filepath.Join(home, "Documents", "LiveTranscribe"),
		MinSeconds: 8,
		MaxSeconds: 25,
	}
}

// ValidServerURL は送り先がこの Mac の中の http(s)://host:port になっているかを返します。
func ValidServerURL(s string) bool { return asr.CheckBaseURL(s) == nil }

// ValidSegment は区切りの長さが使える範囲(最短 3 秒以上、最長 120 秒以下、差は 2 秒以上)かを返します。
func ValidSegment(minSec, maxSec float64) bool {
	return minSec >= 3 && maxSec <= 120 && maxSec >= minSec+2
}

type Store struct {
	Path string
}

func DefaultStore() (*Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return &Store{Path: filepath.Join(dir, "LiveTranscribe", "settings.json")}, nil
}

// legacy は Cohere API にも送れた頃の設定ファイルの項目です。
type legacy struct {
	ServerURL  *string `json:"serverUrl"`
	Backend    *string `json:"backend"`
	LocalURL   string  `json:"localUrl"`
	LocalModel string  `json:"localModel"`
}

func (s *Store) Load() (Settings, error) {
	out := Defaults()
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return Defaults(), err
	}
	var old legacy
	_ = json.Unmarshal(b, &old)
	d := Defaults()
	if old.ServerURL == nil && old.LocalURL != "" {
		out.ServerURL = old.LocalURL
	}
	out.ServerURL = strings.TrimSpace(out.ServerURL)
	if !ValidServerURL(out.ServerURL) {
		out.ServerURL = d.ServerURL
	}
	// 古いファイル(backend がある)では、model に Cohere API のモデル名("cohere-transcribe-2.0" など)が入っている
	if old.Backend != nil && !strings.Contains(out.Model, "/") {
		out.Model = old.LocalModel
	}
	out.Model = strings.TrimSpace(out.Model)
	if out.Model == "" {
		out.Model = d.Model
	}
	if !ValidSegment(out.MinSeconds, out.MaxSeconds) {
		// 極端に短いと発話が一度も区間にならず、すべて捨てられるので両方デフォルトに戻す
		out.MinSeconds, out.MaxSeconds = d.MinSeconds, d.MaxSeconds
	}
	if out.SaveDir == "" {
		out.SaveDir = d.SaveDir
	}
	out.Language = strings.TrimSpace(out.Language)
	if out.Language == "" {
		out.Language = d.Language
	}
	return out, nil
}

// Save は自分だけが読める 0600 で書き込みます。
func (s *Store) Save(v Settings) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	// 新しく作った一時ファイルに書いて置き換える(同時に保存しても、互いの一時ファイルを奪わない)
	f, err := os.CreateTemp(filepath.Dir(s.Path), ".settings-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, s.Path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
