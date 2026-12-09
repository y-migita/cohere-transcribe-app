package live

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// maxSpeaker は手で付けられる話者の番号の上限です(画面の色も 8 人分)。
const maxSpeaker = 8

// SegmentEdit は利用者が直した区間です。話者を分けた区間なら Utterances を、分けていなければ Text を使います。
// 時刻はセッション開始からの秒です。
type SegmentEdit struct {
	Start      float64     `json:"start"`
	End        float64     `json:"end"`
	Text       string      `json:"text"`
	Utterances []Utterance `json:"utterances"`
}

// validSpan は [start, end) が時刻として正しいかを確かめます。
func validSpan(start, end float64) error {
	if math.IsNaN(start) || math.IsNaN(end) || math.IsInf(start, 0) || math.IsInf(end, 0) {
		return errors.New("時刻が数ではありません")
	}
	if start < 0 {
		return errors.New("開始は 0 秒より前にできません")
	}
	if end <= start {
		return errors.New("終了は開始より後にしてください")
	}
	return nil
}

// Edit は文字起こしの終わった区間を、利用者が直した内容に置き換えます。
// 単語の時刻は直した文と合わなくなるので捨てます(字幕は区間・発言の時刻を使う)。
// 開始を動かしたら、画面と Markdown の時刻(WallTime)も同じだけ動かします。
func (s *Session) Edit(seq int, e SegmentEdit) (Segment, error) {
	if err := validSpan(e.Start, e.End); err != nil {
		return Segment{}, err
	}
	s.mu.Lock()
	seg, ok := s.segments[seq]
	if !ok || seg.Status != StatusDone {
		s.mu.Unlock()
		return Segment{}, fmt.Errorf("区間 %d は直せません(文字起こしが終わっていません)", seq)
	}
	if len(seg.Utterances) > 0 {
		if len(e.Utterances) != len(seg.Utterances) {
			s.mu.Unlock()
			return Segment{}, fmt.Errorf("発言の数が合いません(%d 件のところ %d 件)", len(seg.Utterances), len(e.Utterances))
		}
		us := make([]Utterance, len(e.Utterances))
		var text string
		for i, u := range e.Utterances {
			if err := validSpan(u.Start, u.End); err != nil {
				s.mu.Unlock()
				return Segment{}, fmt.Errorf("%d 件目の発言: %w", i+1, err)
			}
			if u.Speaker < 1 || u.Speaker > maxSpeaker {
				s.mu.Unlock()
				return Segment{}, fmt.Errorf("%d 件目の発言: 話者は 1〜%d から選んでください", i+1, maxSpeaker)
			}
			u.Text = strings.TrimSpace(u.Text)
			us[i] = u
			text = joinText(text, u.Text)
		}
		seg.Utterances = us
		seg.Text = text
	} else {
		seg.Text = strings.TrimSpace(e.Text)
	}
	if !seg.WallTime.IsZero() {
		seg.WallTime = seg.WallTime.Add(time.Duration((e.Start - seg.Start) * float64(time.Second)))
	}
	seg.Start, seg.End = e.Start, e.End
	seg.Words = nil
	seg.Rev++
	snap := *seg
	s.mu.Unlock()
	s.emitSegment(snap)
	return snap, nil
}

// joinText は発言の文をつなぎます。日本語など空白で区切らない文字どうしは詰め、ほかは空白を挟みます。
func joinText(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	last, _ := utf8.DecodeLastRuneInString(a)
	first, _ := utf8.DecodeRuneInString(b)
	if unspaced(last) || unspaced(first) {
		return a + b
	}
	return a + " " + b
}

func unspaced(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF)
}
