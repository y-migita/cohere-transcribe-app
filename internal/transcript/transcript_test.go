package transcript

import (
	"strings"
	"testing"
	"time"

	"live-transcribe/internal/asr"
	"live-transcribe/internal/live"
)

func TestFormats(t *testing.T) {
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	segs := []live.Segment{
		{Seq: 0, Start: 0, End: 9.5, WallTime: start, Status: live.StatusDone, Text: "おはようございます。",
			Words: []asr.Word{{Word: "おはよう", Start: 0.4, End: 1.0}, {Word: "ございます", Start: 1.0, End: 2.25}}},
		{Seq: 2, Start: 3725.1, End: 3730, WallTime: start.Add(3725 * time.Second), Status: live.StatusFailed, Error: "429"},
	}
	md := Markdown("定例", start, segs)
	if !strings.Contains(md, "**[10:00:00]** おはようございます。") || !strings.Contains(md, "**[11:02:05]** (文字起こしに失敗: 429)") {
		t.Errorf("markdown:\n%s", md)
	}
	if txt := Text(segs); txt != "[00:00:00] おはようございます。\n[01:02:05] (文字起こしに失敗: 429)\n" {
		t.Errorf("text:\n%q", txt)
	}
	srt := SRT(segs)
	if srt != "1\n00:00:00,400 --> 00:00:02,250\nおはようございます。\n\n" {
		t.Errorf("srt:\n%q", srt)
	}
}

func TestSRTIgnoresMissingWordTimesAndBlankLines(t *testing.T) {
	segs := []live.Segment{{Seq: 0, Start: 10, End: 18, Status: live.StatusDone, Text: "一行目\n\n二行目",
		Words: []asr.Word{{Word: "一"}}}} // 時刻のない単語
	got := SRT(segs)
	want := "1\n00:00:10,000 --> 00:00:18,000\n一行目\n二行目\n\n"
	if got != want {
		t.Errorf("srt = %q, want %q", got, want)
	}
}

func TestSRTUsesWordTimesInsideSegment(t *testing.T) {
	segs := []live.Segment{{Seq: 0, Start: 10, End: 18, Status: live.StatusDone, Text: "はい",
		Words: []asr.Word{{Word: "は", Start: 10, End: 10}, {Word: "い", Start: 10, End: 11.25}}}}
	want := "1\n00:00:10,000 --> 00:00:11,250\nはい\n\n"
	if got := SRT(segs); got != want {
		t.Errorf("srt = %q, want %q", got, want)
	}
}

// 本文に改行や空行があっても、Markdown では時刻つきの 1 段落、テキストでは 1 行にする。
func TestMarkdownAndTextKeepOneParagraphPerSegment(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.Local)
	segs := []live.Segment{{Seq: 0, Start: 1, End: 3, WallTime: at, Status: live.StatusDone, Text: "一行目\r\r二行目\r\n"}}
	if md := Markdown("会議", at, segs); md != "# 会議\n\n開始: 2026-01-02 10:00:00\n\n**[10:00:00]** 一行目 二行目\n\n" {
		t.Errorf("markdown = %q", md)
	}
	if txt := Text(segs); txt != "[00:00:01] 一行目 二行目\n" {
		t.Errorf("text = %q", txt)
	}
}

func TestFormatsWithSpeakers(t *testing.T) {
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	segs := []live.Segment{{
		Seq: 0, Start: 60, End: 70, WallTime: start.Add(time.Minute), Status: live.StatusDone,
		Text: "はい、山田です。ありがとう\nございます。",
		Utterances: []live.Utterance{
			{Speaker: 2, Start: 60.5, End: 62, Text: "はい、山田です。"},
			{Speaker: 1, Start: 63.25, End: 65, Text: "ありがとう\nございます。"},
		},
	}}
	md := Markdown("定例", start, segs)
	if !strings.Contains(md, "**[10:01:00] 話者2:** はい、山田です。\n\n**[10:01:03] 話者1:** ありがとう ございます。\n\n") {
		t.Errorf("markdown:\n%s", md)
	}
	if txt := Text(segs); txt != "[00:01:00] 話者2: はい、山田です。\n[00:01:03] 話者1: ありがとう ございます。\n" {
		t.Errorf("text:\n%q", txt)
	}
	want := "1\n00:01:00,500 --> 00:01:02,000\n話者2: はい、山田です。\n\n2\n00:01:03,250 --> 00:01:05,000\n話者1: ありがとう\nございます。\n\n"
	if srt := SRT(segs); srt != want {
		t.Errorf("srt:\n%q", srt)
	}
}
