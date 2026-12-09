package live

import (
	"sort"
	"strings"
)

// SpeakerSpan は話者分離の 1 区間です(セッション開始からの秒)。Speaker は 1 から、話し始めた順の番号です。
type SpeakerSpan struct {
	Speaker int
	Start   float64
	End     float64
}

// Utterance は 1 つの区間の中で、同じ話者が続けて話した部分です。
type Utterance struct {
	Speaker int     `json:"speaker"`
	Start   float64 `json:"start"` // セッション開始からの秒
	End     float64 `json:"end"`
	Text    string  `json:"text"`
}

// minRun はこれより短い話者の切り替わりを、前の話者のものとして扱う長さ(秒)です。
// 相づちや、話者分離の境目の揺れで文が細切れにならないようにします。
const minRun = 0.6

// speakerAt は [start, end] と最も長く重なる話者を返します。重ならなければ、近い区間(1 秒以内)の話者、なければ 0。
func speakerAt(spans []SpeakerSpan, start, end float64) int {
	best, bestOverlap := 0, 0.0
	for _, sp := range spans {
		if o := min(end, sp.End) - max(start, sp.Start); o > bestOverlap {
			best, bestOverlap = sp.Speaker, o
		}
	}
	if best != 0 {
		return best
	}
	mid := (start + end) / 2
	nearest := 1.0
	for _, sp := range spans {
		d := 0.0
		if mid < sp.Start {
			d = sp.Start - mid
		} else if mid > sp.End {
			d = mid - sp.End
		}
		if d < nearest {
			best, nearest = sp.Speaker, d
		}
	}
	return best
}

// utterances は区間を話者ごとの発言に分けます。単語の時刻があればそれで分け、本文の句読点はそのまま残します。
// 単語を本文の中で見つけられないときは、区間全体を最も長く話した 1 人のものにします。
func utterances(seg Segment, spans []SpeakerSpan) []Utterance {
	text := strings.TrimSpace(seg.Text)
	if seg.Status != StatusDone || text == "" || len(spans) == 0 {
		return nil
	}
	whole := func() []Utterance {
		sp := speakerAt(spans, seg.Start, seg.End)
		if sp == 0 {
			return nil
		}
		return []Utterance{{Speaker: sp, Start: seg.Start, End: seg.End, Text: text}}
	}
	if len(seg.Words) == 0 {
		return whole()
	}

	// 単語ごとに、本文の中の位置と話者を決める
	type wordPos struct {
		at      int // 本文の中の始まり(バイト)
		speaker int
		start   float64
		end     float64
	}
	pos := make([]wordPos, 0, len(seg.Words))
	cursor := 0
	prev := 0
	for _, w := range seg.Words {
		ww := strings.TrimSpace(w.Word)
		if ww == "" {
			continue
		}
		i := strings.Index(text[cursor:], ww)
		if i < 0 {
			return whole()
		}
		sp := speakerAt(spans, w.Start, w.End)
		if sp == 0 {
			sp = prev // 誰とも重ならない単語は、直前の話者のものにする
		}
		pos = append(pos, wordPos{at: cursor + i, speaker: sp, start: w.Start, end: w.End})
		cursor += i + len(ww)
		if sp != 0 {
			prev = sp
		}
	}
	if len(pos) == 0 {
		return whole()
	}
	// 先頭が誰とも重ならなかったら、最初に分かった話者にそろえる
	first := 0
	for _, p := range pos {
		if p.speaker != 0 {
			first = p.speaker
			break
		}
	}
	if first == 0 {
		return whole()
	}
	for i := range pos {
		if pos[i].speaker == 0 {
			pos[i].speaker = first
		} else {
			break
		}
	}

	// 同じ話者が続く単語をまとめる
	type run struct {
		speaker    int
		from, to   int // pos の範囲 [from, to)
		start, end float64
	}
	var runs []run
	for i, p := range pos {
		if len(runs) > 0 && runs[len(runs)-1].speaker == p.speaker {
			runs[len(runs)-1].to = i + 1
			runs[len(runs)-1].end = p.end
			continue
		}
		runs = append(runs, run{speaker: p.speaker, from: i, to: i + 1, start: p.start, end: p.end})
	}
	// 短い切り替わりは前(先頭なら次)の話者にまとめる
	for changed := true; changed && len(runs) > 1; {
		changed = false
		for i := range runs {
			if runs[i].end-runs[i].start >= minRun {
				continue
			}
			j := i - 1
			if j < 0 {
				j = 1
			}
			if j > i {
				runs[j].from, runs[j].start = runs[i].from, runs[i].start
			} else {
				runs[j].to, runs[j].end = runs[i].to, runs[i].end
			}
			runs = append(runs[:i], runs[i+1:]...)
			// 同じ話者が並んだらつなぐ
			for k := 0; k+1 < len(runs); k++ {
				if runs[k].speaker == runs[k+1].speaker {
					runs[k].to, runs[k].end = runs[k+1].to, runs[k+1].end
					runs = append(runs[:k+1], runs[k+2:]...)
					k--
				}
			}
			changed = true
			break
		}
	}

	out := make([]Utterance, 0, len(runs))
	for i, r := range runs {
		from := pos[r.from].at
		if i == 0 {
			from = 0 // 最初の単語より前の文字(かっこなど)も含める
		}
		to := len(text)
		if i+1 < len(runs) {
			to = pos[runs[i+1].from].at // 次の話者の最初の単語の手前まで(句読点はこちらに付く)
		}
		t := strings.TrimSpace(text[from:to])
		if t == "" {
			continue
		}
		out = append(out, Utterance{Speaker: r.speaker, Start: r.start, End: r.end, Text: t})
	}
	return out
}

// ApplySpeakers は録音全体の話者分離の結果を、文字起こしの終わった区間に付けます。
// このあと文字起こしが終わった区間(再送したものなど)にも付けます。
func (s *Session) ApplySpeakers(spans []SpeakerSpan) {
	sorted := append([]SpeakerSpan(nil), spans...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start < sorted[j].Start })
	s.mu.Lock()
	s.speakers = sorted
	var changed []Segment
	for _, seg := range s.segments {
		if seg.Status != StatusDone {
			continue
		}
		seg.Utterances = utterances(*seg, sorted)
		seg.Rev++
		changed = append(changed, *seg)
	}
	s.mu.Unlock()
	sort.Slice(changed, func(i, j int) bool { return changed[i].Seq < changed[j].Seq })
	for _, seg := range changed {
		s.emitSegment(seg)
	}
}

// Speakers は話者の人数です(話者分離の結果と、手で付け替えた話者を合わせる。まだなら 0)。
func (s *Session) Speakers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[int]bool{}
	for _, sp := range s.speakers {
		seen[sp.Speaker] = true
	}
	for _, seg := range s.segments {
		for _, u := range seg.Utterances {
			seen[u.Speaker] = true
		}
	}
	return len(seen)
}
