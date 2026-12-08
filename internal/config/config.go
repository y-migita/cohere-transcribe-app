// Package config はアプリの設定を保存します。
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"live-transcribe/internal/models"
)

const (
	DefaultModel    = models.DefaultTranscribe
	DefaultDiarizer = models.DefaultDiarize
)

type Settings struct {
	// Model は文字起こしのモデル(models.Catalog の ID)
	Model string `json:"model"`
	// Diarize は録音のあとに話者を分けるか、Diarizer はそのモデル(models.Catalog の ID)
	Diarize  bool   `json:"diarize"`
	Diarizer string `json:"diarizer"`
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
		Model:      DefaultModel,
		Diarize:    true,
		Diarizer:   DefaultDiarizer,
		Language:   "ja",
		SaveDir:    filepath.Join(home, "Documents", "LiveTranscribe"),
		MinSeconds: 8,
		MaxSeconds: 25,
	}
}

// ValidModel は id が kind の役割のモデルとして一覧にあるかを返します。
func ValidModel(id string, kind models.Kind) bool {
	e, ok := models.Find(id)
	return ok && e.Kind == kind
}

// migrateModel は mlx-audio のサーバーを使っていた頃のモデル名(Hugging Face の ID)を、今の一覧の ID に直します。
func migrateModel(old string) string {
	if strings.Contains(strings.ToLower(old), "nano") {
		return models.Transcribe2Nano
	}
	return DefaultModel
}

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

// legacy は以前の設定ファイルの項目です(diarize がない頃は、話者分離をデフォルトの「使う」にする)。
type legacy struct {
	Diarize *bool `json:"diarize"`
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
	if old.Diarize == nil {
		out.Diarize = d.Diarize
	}
	out.Model = strings.TrimSpace(out.Model)
	if !ValidModel(out.Model, models.KindTranscribe) {
		// mlx-audio の頃の Hugging Face の ID や、知らない値は一覧のモデルに直す
		out.Model = migrateModel(out.Model)
	}
	if !ValidModel(out.Diarizer, models.KindDiarize) {
		out.Diarizer = d.Diarizer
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
