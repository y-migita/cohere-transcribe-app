// Package audio はマイク入力の区切りと WAV エンコードを扱います。
package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// EncodeWAV は 16bit モノラル PCM を WAV(RIFF)にします。
func EncodeWAV(samples []int16, sampleRate int) []byte {
	dataLen := len(samples) * 2
	var b bytes.Buffer
	b.Grow(44 + dataLen)
	w := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	w(uint32(36 + dataLen))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	w(uint32(16))             // fmt チャンクのサイズ
	w(uint16(1))              // PCM
	w(uint16(1))              // モノラル
	w(uint32(sampleRate))     // サンプルレート
	w(uint32(sampleRate * 2)) // バイトレート
	w(uint16(2))              // ブロックサイズ
	w(uint16(16))             // ビット深度
	b.WriteString("data")
	w(uint32(dataLen))
	w(samples)
	return b.Bytes()
}

// BytesToInt16 はリトルエンディアンの S16 バイト列をサンプル列にコピーします。
func BytesToInt16(p []byte) []int16 {
	out := make([]int16, len(p)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(p[i*2:]))
	}
	return out
}

// DecodeWAV は 16bit PCM の WAV を読み、モノラルのサンプル列とサンプルレートを返します。
// ステレオ以上は左右を平均してモノラルにします。
func DecodeWAV(b []byte) ([]int16, int, error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, errors.New("WAV ファイルではありません")
	}
	var channels, bits uint16
	var rate uint32
	var data []byte
	off := 12
	for off+8 <= len(b) {
		id := string(b[off : off+4])
		size := int(binary.LittleEndian.Uint32(b[off+4:]))
		if off+8+size > len(b) {
			// 途中で切れたファイル。短い音声を最後まで読めたことにしない
			return nil, 0, fmt.Errorf("%q チャンクが途中で切れています(%d バイトのはずが %d バイト)", id, size, len(b)-off-8)
		}
		body := b[off+8 : off+8+size]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, 0, errors.New("fmt チャンクが短すぎます")
			}
			if format := binary.LittleEndian.Uint16(body); format != 1 {
				return nil, 0, fmt.Errorf("PCM 以外の形式です(%d)", format)
			}
			channels = binary.LittleEndian.Uint16(body[2:])
			rate = binary.LittleEndian.Uint32(body[4:])
			bits = binary.LittleEndian.Uint16(body[14:])
		case "data":
			data = body
		}
		off += 8 + size + size%2
	}
	// 次のチャンクの見出しの途中で切れていれば、切れたファイルとして扱う
	// (最後のチャンクの埋め草 1 バイトが無いだけのファイルは読む)
	if off < len(b) {
		return nil, 0, fmt.Errorf("ファイルの末尾がチャンクの途中で切れています(%d バイト余り)", len(b)-off)
	}
	if channels == 0 || data == nil {
		return nil, 0, errors.New("fmt か data チャンクがありません")
	}
	if bits != 16 {
		return nil, 0, fmt.Errorf("16bit 以外は読めません(%dbit)", bits)
	}
	all := BytesToInt16(data)
	if channels == 1 {
		return all, int(rate), nil
	}
	out := make([]int16, len(all)/int(channels))
	for i := range out {
		var sum int
		for c := range int(channels) {
			sum += int(all[i*int(channels)+c])
		}
		out[i] = int16(sum / int(channels))
	}
	return out, int(rate), nil
}

// ToFloat32 は S16 の音声を -1〜1 の float32 に直します(文字起こしエンジンの入力の形)。
func ToFloat32(samples []int16) []float32 {
	out := make([]float32, len(samples))
	for i, s := range samples {
		out[i] = float32(s) / 32768
	}
	return out
}
