// Package transcript は文字起こし結果をテキスト・Markdown・SRT に書き出します。
package transcript

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"live-transcribe/internal/live"
)

var blankLines = regexp.MustCompile(`\n\s*\n+`)

func clock(sec float64) string {
	d := time.Duration(sec * float64(time.Second))
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func srtTime(sec float64) string {
	ms := int64(sec*1000 + 0.5)
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// oneLine は区間の本文を 1 行にまとめます。改行や空行が入っていても、Markdown で
// 時刻のない段落や、テキストで時刻のない行にならないようにします。
func oneLine(t string) string {
	var parts []string
	// CR だけ・CRLF・LF・Unicode の行区切りも、Markdown では行の終わりになり得るので全部まとめる
	for _, l := range strings.FieldsFunc(t, func(r rune) bool { return r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029' }) {
		if l = strings.TrimSpace(l); l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, " ")
}

func lineText(s live.Segment) string {
	switch s.Status {
	case live.StatusDone:
		return oneLine(s.Text)
	case live.StatusFailed:
		return "(文字起こしに失敗: " + oneLine(s.Error) + ")"
	default:
		return "(処理中)"
	}
}

// SpeakerLabel は話者の番号の表示です。
func SpeakerLabel(n int) string { return fmt.Sprintf("話者%d", n) }

// Markdown は自動保存と書き出しに使う形式です。話者が分かっていれば、発言ごとに話者を付けます。
func Markdown(title string, started time.Time, segs []live.Segment) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", title)
	fmt.Fprintf(&b, "開始: %s\n\n", started.Format("2006-01-02 15:04:05"))
	for _, s := range segs {
		t := lineText(s)
		if s.Status == live.StatusDone && t == "" {
			continue
		}
		if s.Status == live.StatusDone && len(s.Utterances) > 0 {
			for _, u := range s.Utterances {
				at := s.WallTime.Add(time.Duration((u.Start - s.Start) * float64(time.Second)))
				fmt.Fprintf(&b, "**[%s] %s:** %s\n\n", at.Format("15:04:05"), SpeakerLabel(u.Speaker), oneLine(u.Text))
			}
			continue
		}
		fmt.Fprintf(&b, "**[%s]** %s\n\n", s.WallTime.Format("15:04:05"), t)
	}
	return b.String()
}

func Text(segs []live.Segment) string {
	var b strings.Builder
	for _, s := range segs {
		t := lineText(s)
		if s.Status == live.StatusDone && t == "" {
			continue
		}
		if s.Status == live.StatusDone && len(s.Utterances) > 0 {
			for _, u := range s.Utterances {
				fmt.Fprintf(&b, "[%s] %s: %s\n", clock(u.Start), SpeakerLabel(u.Speaker), oneLine(u.Text))
			}
			continue
		}
		fmt.Fprintf(&b, "[%s] %s\n", clock(s.Start), t)
	}
	return b.String()
}

func SRT(segs []live.Segment) string {
	var b strings.Builder
	n := 1
	for _, s := range segs {
		t := strings.TrimSpace(s.Text)
		if s.Status != live.StatusDone || t == "" {
			continue
		}
		if len(s.Utterances) > 0 {
			for _, u := range s.Utterances {
				ut := blankLines.ReplaceAllString(strings.TrimSpace(u.Text), "\n")
				fmt.Fprintf(&b, "%d\n%s --> %s\n%s: %s\n\n", n, srtTime(u.Start), srtTime(max(u.End, u.Start+0.5)), SpeakerLabel(u.Speaker), ut)
				n++
			}
			continue
		}
		start, end := s.Start, s.End
		// 単語の時刻があり、区間の中に収まっていれば、発話の前後の無音を詰める
		if len(s.Words) > 0 {
			ws, we := s.Words[0].Start, s.Words[len(s.Words)-1].End
			if ws >= s.Start && we > ws && we <= s.End+0.5 {
				start, end = ws, we
			}
		}
		// 空行は字幕の区切りになるので、本文の中の空行は詰める
		t = blankLines.ReplaceAllString(t, "\n")
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", n, srtTime(start), srtTime(end), t)
		n++
	}
	return b.String()
}
