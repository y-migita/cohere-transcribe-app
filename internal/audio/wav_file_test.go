package audio

import (
	"os"
	"testing"
)

func readPCM16(t *testing.T, path string) []int16 {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pcm, r, err := DecodeWAV(b)
	if err != nil {
		t.Fatal(err)
	}
	if r != rate {
		t.Skipf("16kHz ではありません(%dHz)", r)
	}
	return pcm
}

// 実際の音声を区切りにかける。TRANSCRIBE_TEST_AUDIO に 16kHz モノラルの WAV を渡すと動く。
func TestSegmenterOnRealSpeech(t *testing.T) {
	path := os.Getenv("TRANSCRIBE_TEST_AUDIO")
	if path == "" {
		t.Skip("TRANSCRIBE_TEST_AUDIO を設定すると実行します")
	}
	pcm := readPCM16(t, path)
	if len(pcm) < rate {
		t.Fatalf("音声が短すぎます(%d サンプル)", len(pcm))
	}
	s := NewSegmenter(DefaultSegmenterConfig())
	lead := int64(len(silence(1)))
	chunks := feed(s, silence(1), pcm, silence(1.5))
	chunks = append(chunks, s.Flush()...)
	// 前後に足した無音は数えず、元の音声のうち送る区間に入った長さを測る
	var covered int64
	for _, c := range chunks {
		t.Logf("#%d %.2f-%.2fs speech=%v", c.Seq, c.StartSeconds(rate), c.EndSeconds(rate), c.HasSpeech)
		if c.HasSpeech {
			from := max(c.StartSample, lead)
			to := min(c.StartSample+int64(len(c.Samples)), lead+int64(len(pcm)))
			covered += max(to-from, 0)
		}
	}
	if ratio := float64(covered) / float64(len(pcm)); ratio < 0.9 {
		t.Errorf("元の音声の %.0f%% しか送られない", ratio*100)
	}
}
