// Package mic は miniaudio(malgo)でマイクを 16kHz モノラルで録ります。
package mic

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/gen2brain/malgo"

	"live-transcribe/internal/audio"
)

const SampleRate = 16000

type Device struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsDefault bool   `json:"isDefault"`
}

// ListDevices は入力デバイスの一覧です。
func ListDevices() ([]Device, error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = ctx.Uninit()
		ctx.Free()
	}()
	infos, err := ctx.Devices(malgo.Capture)
	if err != nil {
		return nil, err
	}
	out := make([]Device, 0, len(infos))
	for _, d := range infos {
		out = append(out, Device{ID: d.ID.String(), Name: d.Name(), IsDefault: d.IsDefault != 0})
	}
	return out, nil
}

// Source は live.Source の実装です。
type Source struct {
	DeviceID string // 空ならシステムのデフォルト

	mu       sync.Mutex
	ctx      *malgo.AllocatedContext
	device   *malgo.Device
	stopping atomic.Bool // Stop で止めているところ(デバイスの停止通知を失敗扱いしない)
	// deviceStopped はデバイスが自分で止まった(外れた)こと。そのあと明示的に止めると固まることがある
	deviceStopped atomic.Bool
	lastData      atomic.Int64 // 最後に音声が届いた時刻(UnixNano)
	quitWatch     chan struct{}
}

// 入力が途絶えたとみなすまでの時間と、止めるのを待つ上限
const (
	silenceTimeout = 5 * time.Second
	stopTimeout    = 2 * time.Second
)

// ErrDisconnected は録音中に入力デバイスが止まったときのエラーです。
var ErrDisconnected = errors.New("入力デバイスが止まりました。マイクが外れたか、別のアプリに取られた可能性があります")

// ErrNoInput は録音中に音声がまったく届かなくなったときのエラーです。
var ErrNoInput = errors.New("入力デバイスから音声が届かなくなりました。マイクが外れた可能性があります")

// ErrStopTimeout はデバイスを止めようとして応答がなかったときのエラーです。
var ErrStopTimeout = errors.New("入力デバイスの停止が応答しないので、待たずに進めます")

func (s *Source) Start(onSamples func([]int16), onFail func(error)) error {
	// 権限がないと macOS は無音を渡してくるだけなので、録音前に確かめる
	if err := checkPermission(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopping.Store(false)
	s.deviceStopped.Store(false)
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return fmt.Errorf("オーディオを初期化できませんでした: %w", err)
	}
	cfg := malgo.DefaultDeviceConfig(malgo.Capture)
	cfg.Capture.Format = malgo.FormatS16
	cfg.Capture.Channels = 1
	cfg.SampleRate = SampleRate // miniaudio がリサンプルする
	if s.DeviceID != "" {
		id, err := malgo.ParseDeviceID(s.DeviceID)
		if err != nil {
			_ = ctx.Uninit()
			ctx.Free()
			return fmt.Errorf("入力デバイスの ID が不正です: %w", err)
		}
		// InitDevice は Go 側で中身をコピーするので、C のメモリを確保しない(id.Pointer() は解放されずに残る)
		cfg.Capture.DeviceID = unsafe.Pointer(&id)
	}
	var failed atomic.Bool
	fail := func(err error) {
		if s.stopping.Load() || onFail == nil || failed.Swap(true) {
			return
		}
		go onFail(err)
	}
	s.lastData.Store(time.Now().UnixNano())
	dev, err := malgo.InitDevice(ctx.Context, cfg, malgo.DeviceCallbacks{
		Data: func(_, input []byte, _ uint32) {
			s.lastData.Store(time.Now().UnixNano())
			// input は C 側のメモリなのでコピーしてから渡す
			onSamples(audio.BytesToInt16(input))
		},
		// 音声スレッドから呼ばれるので、ここではデバイスを触らずに知らせるだけ
		Stop: func() {
			if !s.stopping.Load() {
				s.deviceStopped.Store(true)
			}
			fail(ErrDisconnected)
		},
	})
	if err != nil {
		_ = ctx.Uninit()
		ctx.Free()
		return fmt.Errorf("マイクを開けませんでした: %w", err)
	}
	if err := dev.Start(); err != nil {
		dev.Uninit()
		_ = ctx.Uninit()
		ctx.Free()
		return fmt.Errorf("録音を開始できませんでした: %w", err)
	}
	s.ctx, s.device = ctx, dev
	s.quitWatch = make(chan struct{})
	go s.watch(s.quitWatch, silenceTimeout, fail)
	return nil
}

// watch は音声が届かなくなったら知らせます。デフォルトのマイクが外れて
// 代わりの入力に切り替えられなかったとき、miniaudio は停止を知らせてこないため。
func (s *Source) watch(quit chan struct{}, timeout time.Duration, fail func(error)) {
	t := time.NewTicker(timeout / 5)
	defer t.Stop()
	for {
		select {
		case <-quit:
			return
		case <-t.C:
			if time.Since(time.Unix(0, s.lastData.Load())) > timeout {
				fail(ErrNoInput)
				return
			}
		}
	}
}

func (s *Source) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.device == nil {
		return nil
	}
	s.stopping.Store(true)
	close(s.quitWatch)
	dev, ctx := s.device, s.ctx
	s.device, s.ctx = nil, nil
	// デバイスが自分で止まったあとに Stop を重ねると固まることがあるので、そのときは解放だけする
	if !s.deviceStopped.Load() {
		done := make(chan error, 1)
		go func() {
			err := dev.Stop()
			done <- err
			// 止まったとき(上限を過ぎてからも含む)も、停止がエラーで戻ったときも、ここで解放する
			// (参照はもう外してあるので、ほかに解放できるところはない。Uninit は動いていても止めてから片付ける)
			release(dev, ctx)
		}()
		select {
		case err := <-done:
			return err
		case <-time.After(stopTimeout):
			// 止まらないデバイスは解放せずに手放す(止まったら上の goroutine が解放する)
			return ErrStopTimeout
		}
	}
	release(dev, ctx)
	return nil
}

func release(dev *malgo.Device, ctx *malgo.AllocatedContext) {
	dev.Uninit()
	_ = ctx.Uninit()
	ctx.Free()
}
