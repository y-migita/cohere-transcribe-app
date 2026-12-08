package audio

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

const rate = 16000

func tone(sec float64) []int16 {
	n := int(sec * rate)
	out := make([]int16, n)
	for i := range out {
		out[i] = int16(5000 * math.Sin(2*math.Pi*220*float64(i)/rate))
	}
	return out
}

func silence(sec float64) []int16 {
	out := make([]int16, int(sec*rate))
	for i := range out {
		out[i] = int16((i*7919)%41 - 20) // 小さなノイズ
	}
	return out
}

func feed(s *Segmenter, parts ...[]int16) []Chunk {
	var all []int16
	for _, p := range parts {
		all = append(all, p...)
	}
	var out []Chunk
	// コールバックの単位を模して 10ms ずつ流す
	for i := 0; i < len(all); i += 160 {
		end := min(i+160, len(all))
		out = append(out, s.Write(all[i:end])...)
	}
	return out
}

func TestCutsAtPauseAfterMinLength(t *testing.T) {
	s := NewSegmenter(DefaultSegmenterConfig())
	// 5 秒話して短い間(0.3s)、さらに 5 秒話して 1 秒の間
	chunks := feed(s, tone(5), silence(0.3), tone(5), silence(1), tone(2))
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want 1", len(chunks))
	}
	c := chunks[0]
	end := c.EndSeconds(rate)
	// 10.3 秒 + 0.6 秒の無音で区切られるはず
	if end < 10.8 || end > 11.1 || c.StartSample != 0 || !c.HasSpeech {
		t.Errorf("chunk end=%.2f start=%d speech=%v", end, c.StartSample, c.HasSpeech)
	}
	rest := s.Flush()
	if len(rest) != 1 || rest[0].Seq != 1 || rest[0].StartSample != int64(len(c.Samples)) || !rest[0].HasSpeech {
		t.Fatalf("flush = %+v", rest)
	}
	total := len(c.Samples) + len(rest[0].Samples)
	if want := int(13.3 * rate); total < want || total > want+480 {
		t.Errorf("total samples = %d, want ≈ %d (音声を落としていないこと)", total, want)
	}
}

func TestForcedCutAtQuietestPoint(t *testing.T) {
	s := NewSegmenter(DefaultSegmenterConfig())
	// 間のない 24 秒の発話のあと、0.2 秒の短い谷、さらに発話が続く
	chunks := feed(s, tone(24), silence(0.2), tone(10))
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want 1", len(chunks))
	}
	end := chunks[0].EndSeconds(rate)
	if end < 24 || end > 24.25 {
		t.Errorf("forced cut at %.2fs, want inside the quiet dip (24.0〜24.2)", end)
	}
}

func TestSilentChunksAreMarked(t *testing.T) {
	s := NewSegmenter(DefaultSegmenterConfig())
	chunks := feed(s, silence(30))
	if len(chunks) == 0 {
		t.Fatal("expected a chunk after MaxSeconds of silence")
	}
	for _, c := range chunks {
		if c.HasSpeech {
			t.Errorf("silent chunk %d marked as speech", c.Seq)
		}
	}
}

func TestEncodeWAVHeader(t *testing.T) {
	b := EncodeWAV([]int16{1, -1, 300}, rate)
	if len(b) != 44+6 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" || string(b[36:40]) != "data" {
		t.Fatalf("bad header: % x", b[:44])
	}
	if sr := binary.LittleEndian.Uint32(b[24:]); sr != rate {
		t.Errorf("sample rate = %d", sr)
	}
	if got := BytesToInt16(b[44:]); !bytes.Equal(b[44:], EncodeWAV(got, rate)[44:]) {
		t.Error("round trip mismatch")
	}
}

// 小さめの声(RMS 150〜600)と、それなりの環境音(RMS 80〜100)の組み合わせで、発話を捨てないこと。
func TestQuietSpeechOverRoomNoiseIsKept(t *testing.T) {
	rng := uint32(1)
	noise := func() float64 { // 一様乱数で RMS ≈ 90
		rng = rng*1664525 + 1013904223
		return (float64(rng>>8)/float64(1<<24) - 0.5) * 2 * 156
	}
	var all []int16
	addNoise := func(sec float64) {
		for range int(sec * rate) {
			all = append(all, int16(noise()))
		}
	}
	addSpeech := func(sec float64) {
		n := int(sec * rate)
		for i := range n {
			// 音節ごとに 200〜850 の振幅でゆらぐ(RMS ≈ 150〜600)
			env := 525 + 325*math.Sin(2*math.Pi*4*float64(i)/rate)
			all = append(all, int16(env*math.Sin(2*math.Pi*180*float64(i)/rate)+noise()))
		}
	}
	addNoise(2)
	for range 5 {
		addSpeech(6)
		addNoise(0.8)
	}
	addNoise(2)

	s := NewSegmenter(DefaultSegmenterConfig())
	chunks := feed(s, all)
	chunks = append(chunks, s.Flush()...)
	var speech, total int
	for _, c := range chunks {
		total += len(c.Samples)
		if c.HasSpeech {
			speech += len(c.Samples)
		}
	}
	if total < len(all) {
		t.Fatalf("lost samples: %d < %d", total, len(all))
	}
	// 発話は 30 秒あるので、送るチャンクがそれ以上をカバーしていること
	if float64(speech)/rate < 30 {
		t.Errorf("only %.1fs of %d chunks marked as speech: %+v", float64(speech)/rate, len(chunks), summary(chunks))
	}
}

func summary(cs []Chunk) []string {
	var out []string
	for _, c := range cs {
		out = append(out, fmt.Sprintf("#%d %.1f-%.1f speech=%v", c.Seq, c.StartSeconds(rate), c.EndSeconds(rate), c.HasSpeech))
	}
	return out
}

func TestDecodeWAV(t *testing.T) {
	mono := EncodeWAV([]int16{100, -200, 300}, rate)
	got, r, err := DecodeWAV(mono)
	if err != nil || r != rate || len(got) != 3 || got[1] != -200 {
		t.Fatalf("mono: %v %d %v", got, r, err)
	}

	// JUNK チャンク入り(macOS の say が出す形)のステレオ 44.1kHz
	var b bytes.Buffer
	w := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	pcm := []int16{100, 300, -100, -300}
	b.WriteString("RIFF")
	w(uint32(4 + 8 + 4 + 8 + 16 + 8 + len(pcm)*2))
	b.WriteString("WAVE")
	b.WriteString("JUNK")
	w(uint32(4))
	b.Write([]byte{0, 0, 0, 0})
	b.WriteString("fmt ")
	w(uint32(16))
	w(uint16(1))
	w(uint16(2))
	w(uint32(44100))
	w(uint32(44100 * 4))
	w(uint16(4))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(len(pcm) * 2))
	w(pcm)
	got, r, err = DecodeWAV(b.Bytes())
	if err != nil || r != 44100 || len(got) != 2 || got[0] != 200 || got[1] != -200 {
		t.Fatalf("stereo: %v %d %v", got, r, err)
	}

	if _, _, err := DecodeWAV([]byte("not a wav file")); err == nil {
		t.Error("garbage should fail")
	}
}

// 騒がしい部屋(環境音 RMS 300)で小さめの声(RMS 650)が続く長い会議でも、
// ノイズフロアが時間とともに上がって後半の発話を捨てないこと。
func TestLongMeetingKeepsDetectingSpeech(t *testing.T) {
	level := func(amp float64, sec float64) []int16 {
		out := make([]int16, int(sec*rate))
		for i := range out {
			out[i] = int16(amp * math.Sqrt2 * math.Sin(2*math.Pi*180*float64(i)/rate))
		}
		return out
	}
	var all []int16
	for range 130 { // 約 4 分
		all = append(all, level(300, 0.9)...) // 環境音 RMS 300
		all = append(all, level(650, 0.9)...) // 発話 RMS 650
	}
	s := NewSegmenter(DefaultSegmenterConfig())
	chunks := append(feed(s, all), s.Flush()...)
	for _, c := range chunks {
		if !c.HasSpeech {
			t.Errorf("発話のある区間が無音として捨てられる: %v", summary([]Chunk{c}))
		}
	}
}
