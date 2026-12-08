package mic

import (
	"os"
	"sync"
	"testing"
	"time"
)

func TestListDevices(t *testing.T) {
	devs, err := ListDevices()
	if err != nil {
		t.Skipf("オーディオデバイスを列挙できない環境です: %v", err)
	}
	for _, d := range devs {
		if d.ID == "" || d.Name == "" {
			t.Errorf("device without id or name: %+v", d)
		}
		t.Logf("%s default=%v", d.Name, d.IsDefault)
	}
}

// 実際にマイクから 2 秒録る。macOS のマイク許可ダイアログが出るので、MIC_TEST=1 のときだけ動く。
func TestCaptureTwoSeconds(t *testing.T) {
	if os.Getenv("MIC_TEST") == "" {
		t.Skip("MIC_TEST=1 で実行します")
	}
	var mu sync.Mutex
	n, nonZero := 0, 0
	src := &Source{DeviceID: os.Getenv("MIC_TEST_DEVICE")}
	onSamples := func(p []int16) {
		mu.Lock()
		defer mu.Unlock()
		n += len(p)
		for _, v := range p {
			if v != 0 {
				nonZero++
			}
		}
	}
	if err := src.Start(onSamples, func(err error) { t.Errorf("入力が止まりました: %v", err) }); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	if err := src.Stop(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Logf("captured %d samples", n)
	if n < SampleRate*18/10 || n > SampleRate*22/10 {
		t.Errorf("captured %d samples in 2s, want ≈ %d", n, SampleRate*2)
	}
	// 本物のマイクなら、静かな部屋でもわずかな雑音が入る。すべて 0 なら物理入力を読めていない
	if nonZero < n/100 {
		t.Errorf("音がほとんど 0 です(%d / %d)。マイクの許可か入力デバイスを確かめてください", nonZero, n)
	}
}

// 音声が届かなくなったら 1 回だけ ErrNoInput を知らせ、止めたあとは知らせない。
func TestWatchReportsWhenInputStops(t *testing.T) {
	s := &Source{}
	s.lastData.Store(time.Now().Add(-time.Second).UnixNano())
	got := make(chan error, 2)
	go s.watch(make(chan struct{}), 50*time.Millisecond, func(err error) { got <- err })
	select {
	case err := <-got:
		if err != ErrNoInput {
			t.Errorf("err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("途絶を知らせなかった")
	}

	// 音声が届き続けているか、止めたあとは知らせない
	s.lastData.Store(time.Now().UnixNano())
	quit := make(chan struct{})
	called := make(chan struct{}, 1)
	go s.watch(quit, 50*time.Millisecond, func(error) { called <- struct{}{} })
	for range 5 {
		s.lastData.Store(time.Now().UnixNano())
		time.Sleep(20 * time.Millisecond)
	}
	close(quit)
	time.Sleep(100 * time.Millisecond)
	select {
	case <-called:
		t.Error("音声が届いているのに途絶と判定した")
	default:
	}
}
