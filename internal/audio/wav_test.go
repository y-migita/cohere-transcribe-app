package audio

import "testing"

func TestDecodeWAVRejectsTruncatedFile(t *testing.T) {
	b := EncodeWAV(make([]int16, 16000), 16000)
	if _, _, err := DecodeWAV(b[:len(b)/2]); err == nil {
		t.Fatal("途中で切れた WAV を最後まで読めたことにした")
	}
	if _, _, err := DecodeWAV(b); err != nil {
		t.Fatal(err)
	}
}

// data のあとのチャンクの見出しの途中で切れたファイルも、読めたことにしない。
func TestDecodeWAVRejectsFileCutInsideNextChunkHeader(t *testing.T) {
	b := EncodeWAV([]int16{1, 2}, 16000)
	b = append(b, "JUNK"...) // 見出しの長さ欄より前で切れている
	if _, _, err := DecodeWAV(b); err == nil {
		t.Fatal("次のチャンクの見出しの途中で切れた WAV を読めたことにした")
	}
	odd := EncodeWAV([]int16{1, 2}, 16000)
	odd = append(odd, "JUNK\x01\x00\x00\x00x"...) // 奇数長の最後のチャンクで、埋め草だけが無い
	if _, _, err := DecodeWAV(odd); err != nil {
		t.Fatalf("埋め草の無い最後のチャンクで読めなかった: %v", err)
	}
}
