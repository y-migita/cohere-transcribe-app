package main

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"live-transcribe/internal/asr"
	"live-transcribe/internal/audio"
	"live-transcribe/internal/engine"
	"live-transcribe/internal/live"
	"live-transcribe/internal/models"
)

// nativeEngines はアプリの中で動かす文字起こし(transcribe.cpp)です。
// 文字起こしのモデルは 1 つだけ読み込んでおき、別のモデルに替えるときは使い終わるのを待ってから閉じます。
type nativeEngines struct {
	mu    sync.Mutex
	cond  *sync.Cond
	st    *models.Store
	stErr error
	id    string
	model *engine.Model
	users int // いま model で文字起こししている数
}

var native = newNativeEngines()

func newNativeEngines() *nativeEngines {
	n := &nativeEngines{}
	n.cond = sync.NewCond(&n.mu)
	n.st, n.stErr = models.DefaultStore()
	return n
}

func (n *nativeEngines) store() (*models.Store, error) { return n.st, n.stErr }

// errModelMissing はモデルがまだダウンロードされていないときのエラーです。送り直しても変わらない。
type errModelMissing struct{ name string }

func (e *errModelMissing) Error() string {
	return fmt.Sprintf("モデル「%s」がまだダウンロードされていません。設定からダウンロードしてください", e.name)
}
func (e *errModelMissing) Retryable() bool { return false }

func (n *nativeEngines) entry(id string, kind models.Kind) (models.Entry, error) {
	if n.stErr != nil {
		return models.Entry{}, n.stErr
	}
	e, ok := models.Find(id)
	if !ok || e.Kind != kind {
		return models.Entry{}, fmt.Errorf("モデル %q は一覧にありません", id)
	}
	if !n.st.Installed(e) {
		return models.Entry{}, &errModelMissing{name: e.Name}
	}
	return e, nil
}

// transcriber はモデルがあるかを確かめてから、そのモデルで文字起こしする live.Transcriber を返します。
func (n *nativeEngines) transcriber(id string) (live.Transcriber, error) {
	if _, err := n.entry(id, models.KindTranscribe); err != nil {
		return nil, err
	}
	return nativeTranscriber{n: n}, nil
}

// acquire は id のモデルを読み込んで(別のモデルなら、使い終わるのを待って閉じてから)返します。
func (n *nativeEngines) acquire(id string) (*engine.Model, error) {
	e, err := n.entry(id, models.KindTranscribe)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for n.id != id && n.users > 0 {
		n.cond.Wait()
	}
	if n.id != id || n.model == nil {
		if n.model != nil {
			n.model.Close()
			n.model, n.id = nil, ""
		}
		m, err := engine.Open(n.st.Path(e))
		if err != nil {
			return nil, err
		}
		n.model, n.id = m, id
	}
	n.users++
	return n.model, nil
}

func (n *nativeEngines) release() {
	n.mu.Lock()
	n.users--
	n.mu.Unlock()
	n.cond.Broadcast()
}

// close はモデルを閉じます(アプリの終了時)。使っている途中なら終わるのを待ちます。
func (n *nativeEngines) close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for n.users > 0 {
		n.cond.Wait()
	}
	if n.model != nil {
		n.model.Close()
		n.model, n.id = nil, ""
	}
}

type nativeTranscriber struct{ n *nativeEngines }

func (t nativeTranscriber) Transcribe(ctx context.Context, req asr.Request) (*asr.Result, error) {
	pcm, rate, err := audio.DecodeWAV(req.Audio)
	if err != nil {
		return nil, err
	}
	if rate != 16000 {
		return nil, fmt.Errorf("16kHz の音声だけを受け付けます(%dHz)", rate)
	}
	if len(pcm) == 0 {
		return nil, errors.New("音声データが空です")
	}
	m, err := t.n.acquire(req.Model)
	if err != nil {
		return nil, err
	}
	defer t.n.release()
	r, err := m.Transcribe(ctx, audio.ToFloat32(pcm), req.Language)
	if err != nil {
		return nil, err
	}
	out := &asr.Result{Text: r.Text, Duration: float64(len(pcm)) / float64(rate), Language: req.Language}
	for _, w := range r.Words {
		out.Words = append(out.Words, asr.Word{Word: w.Text, Start: w.Start, End: w.End})
	}
	return out, nil
}

// diarize は話者分離のモデルを読み込み、録音全体を分けてから閉じます(小さいので毎回読み込む)。
func (n *nativeEngines) diarize(ctx context.Context, id string, pcm []float32) ([]live.SpeakerSpan, error) {
	e, err := n.entry(id, models.KindDiarize)
	if err != nil {
		return nil, err
	}
	d, err := engine.OpenDiarizer(n.st.Path(e))
	if err != nil {
		return nil, err
	}
	defer d.Close()
	turns, err := d.Diarize(ctx, pcm)
	if err != nil {
		return nil, err
	}
	out := make([]live.SpeakerSpan, len(turns))
	for i, t := range turns {
		out[i] = live.SpeakerSpan{Speaker: t.Speaker, Start: t.Start, End: t.End}
	}
	return out, nil
}
