package live

import (
	"strings"
	"testing"
	"time"

	"live-transcribe/internal/asr"
)

func editSession(segs ...*Segment) (*Session, *[]Segment) {
	var got []Segment
	s := &Session{segments: map[int]*Segment{}, ev: Events{OnSegment: func(seg Segment) { got = append(got, seg) }}}
	for _, seg := range segs {
		s.segments[seg.Seq] = seg
	}
	return s, &got
}

func TestEditReplacesTextAndTimes(t *testing.T) {
	wall := time.Date(2026, 12, 9, 10, 0, 10, 0, time.Local)
	s, got := editSession(&Segment{Seq: 1, Start: 10, End: 20, WallTime: wall, Status: StatusDone, Text: "まちがい", Words: []asr.Word{{Word: "まちがい", Start: 11, End: 12}}, Rev: 3})
	seg, err := s.Edit(1, SegmentEdit{Start: 12.5, End: 18, Text: "  正しい文  "})
	if err != nil {
		t.Fatal(err)
	}
	if seg.Text != "正しい文" || seg.Start != 12.5 || seg.End != 18 || seg.Words != nil || seg.Rev != 4 {
		t.Fatalf("seg = %+v", seg)
	}
	if !seg.WallTime.Equal(wall.Add(2500 * time.Millisecond)) {
		t.Errorf("WallTime = %v(開始を動かした分だけ動かす)", seg.WallTime)
	}
	if len(*got) != 1 || (*got)[0].Rev != 4 {
		t.Errorf("知らせ = %+v", *got)
	}
}

func TestEditUtterancesUpdatesSpeakersAndText(t *testing.T) {
	s, _ := editSession(&Segment{Seq: 0, Start: 0, End: 10, Status: StatusDone, Text: "あいうえお", Utterances: []Utterance{
		{Speaker: 1, Start: 0, End: 4, Text: "あい"}, {Speaker: 2, Start: 4, End: 10, Text: "うえお"},
	}})
	seg, err := s.Edit(0, SegmentEdit{Start: 0, End: 10, Utterances: []Utterance{
		{Speaker: 3, Start: 0, End: 5, Text: "こんにちは。"}, {Speaker: 2, Start: 5, End: 10, Text: "Hello"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if seg.Utterances[0].Speaker != 3 || seg.Utterances[0].End != 5 || seg.Text != "こんにちは。Hello" {
		t.Fatalf("seg = %+v", seg)
	}
	if n := s.Speakers(); n != 2 {
		t.Errorf("話者の人数 %d(付け替えた話者も数える)", n)
	}
}

func TestEditRejectsBadInput(t *testing.T) {
	s, got := editSession(
		&Segment{Seq: 0, Start: 0, End: 10, Status: StatusDone, Text: "a", Utterances: []Utterance{{Speaker: 1, Start: 0, End: 10, Text: "a"}}},
		&Segment{Seq: 1, Start: 10, End: 20, Status: StatusFailed},
	)
	cases := []struct {
		seq  int
		e    SegmentEdit
		want string
	}{
		{0, SegmentEdit{Start: 5, End: 5, Utterances: []Utterance{{Speaker: 1, Start: 0, End: 10}}}, "終了は開始より後"},
		{0, SegmentEdit{Start: -1, End: 5}, "0 秒より前"},
		{0, SegmentEdit{Start: 0, End: 10}, "発言の数"},
		{0, SegmentEdit{Start: 0, End: 10, Utterances: []Utterance{{Speaker: 9, Start: 0, End: 10}}}, "話者は 1〜8"},
		{0, SegmentEdit{Start: 0, End: 10, Utterances: []Utterance{{Speaker: 1, Start: 6, End: 3}}}, "1 件目の発言"},
		{1, SegmentEdit{Start: 10, End: 20, Text: "x"}, "直せません"},
		{7, SegmentEdit{Start: 10, End: 20, Text: "x"}, "直せません"},
	}
	for _, c := range cases {
		if _, err := s.Edit(c.seq, c.e); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Edit(%d, %+v) = %v, want %q", c.seq, c.e, err, c.want)
		}
	}
	if len(*got) != 0 {
		t.Errorf("断った編集で知らせを出しました: %+v", *got)
	}
}
