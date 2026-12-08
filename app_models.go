package main

import (
	"context"
	"errors"
	"fmt"

	"live-transcribe/internal/models"
)

// download はダウンロード中のモデルです(a.mu で守る)。
type download struct {
	cancel context.CancelFunc
	done   int64
}

// ModelStatus は画面に出すモデルの状態です。
type ModelStatus struct {
	models.Entry
	Installed   bool   `json:"installed"`
	Downloading bool   `json:"downloading"`
	Done        int64  `json:"done"` // ダウンロードした大きさ(途中の分を含む)
	Error       string `json:"error,omitempty"`
}

func (a *App) modelStatusLocked(e models.Entry) ModelStatus {
	st := ModelStatus{Entry: e}
	if a.models == nil {
		return st
	}
	st.Installed = a.p.installed(a.models, e)
	if d, ok := a.downloads[e.ID]; ok {
		st.Downloading, st.Done = true, d.done
	} else if st.Installed {
		st.Done = e.Size
	} else {
		st.Done = a.models.Partial(e)
	}
	return st
}

// ListModels は選べるモデルと、ダウンロードの状態を返します。
func (a *App) ListModels() []ModelStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]ModelStatus, 0, len(models.Catalog))
	for _, e := range models.Catalog {
		out = append(out, a.modelStatusLocked(e))
	}
	return out
}

func (a *App) emitModel(st ModelStatus) { a.p.emit(a.ctx, EventModel, st) }

// DownloadModel はモデルのダウンロードを裏で始めます。途中まであれば続きから再開します。
// 進み具合と終わりは EventModel で知らせます。
func (a *App) DownloadModel(id string) error {
	e, ok := models.Find(id)
	if !ok {
		return fmt.Errorf("モデル %q は一覧にありません", id)
	}
	a.mu.Lock()
	if a.models == nil {
		a.mu.Unlock()
		return errors.New("モデルの置き場所がありません")
	}
	if _, busy := a.downloads[id]; busy || a.p.installed(a.models, e) {
		a.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &download{cancel: cancel, done: a.models.Partial(e)}
	a.downloads[id] = d
	st := a.modelStatusLocked(e)
	store := a.models
	a.mu.Unlock()
	a.emitModel(st)

	go func() {
		defer cancel()
		err := store.Download(ctx, e, func(p models.Progress) {
			a.mu.Lock()
			d.done = p.Done
			st := a.modelStatusLocked(e)
			a.mu.Unlock()
			a.emitModel(st)
		})
		a.mu.Lock()
		delete(a.downloads, id)
		st := a.modelStatusLocked(e)
		a.mu.Unlock()
		if err != nil && !errors.Is(err, context.Canceled) {
			a.p.logf(a.ctx, "モデル %s をダウンロードできませんでした: %v", id, err)
			st.Error = err.Error()
		}
		a.emitModel(st)
	}()
	return nil
}

// CancelDownload はダウンロードを止めます(途中の分は残すので、次は続きから)。
func (a *App) CancelDownload(id string) {
	a.mu.Lock()
	d := a.downloads[id]
	a.mu.Unlock()
	if d != nil {
		d.cancel()
	}
}

// DeleteModel はダウンロードしたモデルを消します。録音や文字起こしの途中は消しません。
func (a *App) DeleteModel(id string) error {
	e, ok := models.Find(id)
	if !ok {
		return fmt.Errorf("モデル %q は一覧にありません", id)
	}
	a.mu.Lock()
	if a.busyLocked() {
		a.mu.Unlock()
		return errors.New("録音か文字起こしの途中なので、モデルは消せません")
	}
	if _, busy := a.downloads[id]; busy {
		a.mu.Unlock()
		return errors.New("ダウンロード中です。先に止めてください")
	}
	store := a.models
	a.mu.Unlock()
	if store == nil {
		return nil
	}
	if err := store.Remove(e); err != nil {
		return err
	}
	a.mu.Lock()
	st := a.modelStatusLocked(e)
	a.mu.Unlock()
	a.emitModel(st)
	return nil
}
