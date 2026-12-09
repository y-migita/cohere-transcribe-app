package audio

import (
	"encoding/binary"
	"testing"
)

func TestDecodeWAVRejectsTruncatedFile(t *testing.T) {
	b := EncodeWAV(make([]int16, 16000), 16000)
	if _, _, err := DecodeWAV(b[:len(b)/2]); err == nil {
		t.Fatal("途中で切れた WAV を最後まで読めたことにした")
	}
	if _, _, err := DecodeWAV(b); err != nil {
		t.Fatal(err)
	}
}

// extensibleWAV は fmt チャンクを WAVE_FORMAT_EXTENSIBLE(40 バイト)にした 16bit モノラルの WAV を作ります。
func extensibleWAV(samples []int16, subFormat uint16) []byte {
	pcm := EncodeWAV(samples, 16000)
	fmtBody := make([]byte, 40)
	copy(fmtBody, pcm[20:36])
	binary.LittleEndian.PutUint16(fmtBody[0:], 0xFFFE)
	binary.LittleEndian.PutUint16(fmtBody[16:], 22) // cbSize
	binary.LittleEndian.PutUint16(fmtBody[18:], 16) // 有効ビット数
	binary.LittleEndian.PutUint16(fmtBody[24:], subFormat)
	copy(fmtBody[26:], "\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71")
	data := pcm[36:]
	var b []byte
	b = append(b, "RIFF\x00\x00\x00\x00WAVEfmt \x28\x00\x00\x00"...)
	b = append(b, fmtBody...)
	b = append(b, data...)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

func TestDecodeWAVReadsExtensiblePCM(t *testing.T) {
	got, rate, err := DecodeWAV(extensibleWAV([]int16{1, -2, 3}, 1))
	if err != nil || rate != 16000 || len(got) != 3 || got[1] != -2 {
		t.Fatalf("got=%v rate=%d err=%v", got, rate, err)
	}
	if _, _, err := DecodeWAV(extensibleWAV([]int16{1, 2}, 3)); err == nil {
		t.Fatal("SubFormat が float の WAV を読めたことにした")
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
