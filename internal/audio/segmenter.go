package audio

import "math"

// SegmenterConfig は区切りのパラメーターです。
type SegmenterConfig struct {
	SampleRate int
	// MinSeconds を超えたら、次の無音で区切る
	MinSeconds float64
	// MaxSeconds を超えたら、直近の一番静かな位置で強制的に区切る
	MaxSeconds float64
	// SilenceSeconds だけ無音が続いたら「間」とみなす
	SilenceSeconds float64
	// MinSpeechSeconds より発話が短いチャンクは送らない。迷う長さなら送る側に倒すため短めにする
	MinSpeechSeconds float64
	// MinRMS はノイズフロアに関係なく「発話」とみなす最小の音量
	MinRMS float64
}

func DefaultSegmenterConfig() SegmenterConfig {
	return SegmenterConfig{
		SampleRate:       16000,
		MinSeconds:       8,
		MaxSeconds:       25,
		SilenceSeconds:   0.6,
		MinSpeechSeconds: 0.25,
		MinRMS:           150,
	}
}

// Chunk は API に送る 1 区間です。
type Chunk struct {
	Seq         int
	StartSample int64 // セッション開始からのサンプル位置
	Samples     []int16
	// HasSpeech は送る価値がある(小さめの声かもしれない音を含む)区間。これが false の区間は送らない
	HasSpeech bool
	// Confident ははっきりした発話を含む区間。文字が返らなければ失敗として音声を残す
	Confident bool
}

// weakRatio はノイズフロアの何倍で「声かもしれない」とみなすか。送るかどうかの判定だけに使う
const weakRatio = 1.5

func (c Chunk) StartSeconds(rate int) float64 { return float64(c.StartSample) / float64(rate) }
func (c Chunk) EndSeconds(rate int) float64 {
	return float64(c.StartSample+int64(len(c.Samples))) / float64(rate)
}

// Level は直近フレームの音量です。
type Level struct {
	RMS      float64
	DBFS     float64
	Speaking bool
}

const frameMillis = 30

// floorSeconds の間で一番静かなフレームの音量を、ノイズフロアの上限にする。
// 話し続けていても言葉の切れ目は入るので、会議が長くなってもフロアが発話の音量まで上がらない
const floorSeconds = 10

// Segmenter は音声を受け取り、発話の切れ目でチャンクに分けます。
type Segmenter struct {
	cfg        SegmenterConfig
	frameSize  int
	pending    []int16 // フレームに満たない端数
	buf        []int16 // 現在のチャンク
	frameRMS   []float64
	frameVoice []bool
	frameWeak  []bool
	bufStart   int64
	silentRun  int
	noiseFloor float64
	recent     []float64 // 直近 floorSeconds 秒のフレーム音量(リングバッファ)
	recentPos  int
	seq        int
	last       Level
}

func NewSegmenter(cfg SegmenterConfig) *Segmenter {
	if cfg.SampleRate == 0 {
		cfg = DefaultSegmenterConfig()
	}
	s := &Segmenter{
		cfg:        cfg,
		frameSize:  cfg.SampleRate * frameMillis / 1000,
		noiseFloor: cfg.MinRMS,
	}
	s.recent = make([]float64, 0, s.secondsToFrames(floorSeconds))
	return s
}

func (s *Segmenter) secondsToFrames(sec float64) int {
	return int(math.Ceil(sec * 1000 / frameMillis))
}

// LastLevel は最後に処理したフレームの音量です。
func (s *Segmenter) LastLevel() Level { return s.last }

// Write はサンプルを追加し、区切れたチャンクを返します。
func (s *Segmenter) Write(samples []int16) []Chunk {
	s.pending = append(s.pending, samples...)
	var out []Chunk
	for len(s.pending) >= s.frameSize {
		frame := s.pending[:s.frameSize]
		if c, ok := s.processFrame(frame); ok {
			out = append(out, c)
		}
		s.pending = s.pending[s.frameSize:]
	}
	// 端数を先頭に詰め直して、元の配列を持ち続けないようにする
	s.pending = append([]int16(nil), s.pending...)
	return out
}

func rms(frame []int16) float64 {
	var sum float64
	for _, v := range frame {
		f := float64(v)
		sum += f * f
	}
	return math.Sqrt(sum / float64(len(frame)))
}

func (s *Segmenter) processFrame(frame []int16) (Chunk, bool) {
	r := rms(frame)
	// ノイズフロアは最小値を追う: 下がるときは速く、上がるときはごくゆっくり。
	// ただし直近 floorSeconds 秒の最小値は超えない(長い会議でフロアが発話の音量まで上がり続けない)
	if r < s.noiseFloor {
		s.noiseFloor = 0.9*s.noiseFloor + 0.1*r
	} else {
		s.noiseFloor *= 1.0005
	}
	if len(s.recent) < cap(s.recent) {
		s.recent = append(s.recent, r)
	} else {
		s.recent[s.recentPos] = r
		s.recentPos = (s.recentPos + 1) % len(s.recent)
	}
	if len(s.recent) == cap(s.recent) {
		floor := math.Inf(1)
		for _, v := range s.recent {
			floor = min(floor, v)
		}
		s.noiseFloor = min(s.noiseFloor, floor)
	}
	s.noiseFloor = max(s.noiseFloor, 1) // デジタル無音で 0 に張り付かないように
	speaking := r > math.Max(s.cfg.MinRMS, s.noiseFloor*2.5)
	weak := r > math.Max(s.cfg.MinRMS, s.noiseFloor*weakRatio)
	db := -120.0
	if r > 0 {
		db = 20 * math.Log10(r/32768)
	}
	s.last = Level{RMS: r, DBFS: db, Speaking: speaking}

	s.buf = append(s.buf, frame...)
	s.frameRMS = append(s.frameRMS, r)
	s.frameVoice = append(s.frameVoice, speaking)
	s.frameWeak = append(s.frameWeak, weak)
	if speaking {
		s.silentRun = 0
	} else {
		s.silentRun++
	}

	frames := len(s.frameRMS)
	if frames >= s.secondsToFrames(s.cfg.MinSeconds) && s.silentRun >= s.secondsToFrames(s.cfg.SilenceSeconds) {
		return s.cut(frames), true
	}
	if frames >= s.secondsToFrames(s.cfg.MaxSeconds) {
		return s.cut(s.quietestCut()), true
	}
	return Chunk{}, false
}

// quietestCut は直近 2 秒のうち一番静かなフレームの直後を区切り位置にします。
func (s *Segmenter) quietestCut() int {
	frames := len(s.frameRMS)
	look := s.secondsToFrames(2)
	from := frames - look
	if from < 1 {
		from = 1
	}
	best, bestRMS := frames, math.Inf(1)
	for i := from; i < frames; i++ {
		if s.frameRMS[i] < bestRMS {
			best, bestRMS = i+1, s.frameRMS[i]
		}
	}
	return best
}

// cut は先頭から n フレームをチャンクとして切り出し、残りを次のチャンクに回します。
func (s *Segmenter) cut(n int) Chunk {
	nSamples := n * s.frameSize
	speech, weak := 0, 0
	for i, v := range s.frameVoice[:n] {
		if v {
			speech++
		}
		if s.frameWeak[i] {
			weak++
		}
	}
	need := s.secondsToFrames(s.cfg.MinSpeechSeconds)
	c := Chunk{
		Seq:         s.seq,
		StartSample: s.bufStart,
		Samples:     append([]int16(nil), s.buf[:nSamples]...),
		HasSpeech:   weak >= need,
		Confident:   speech >= need,
	}
	s.seq++
	s.bufStart += int64(nSamples)
	s.buf = append([]int16(nil), s.buf[nSamples:]...)
	s.frameRMS = append([]float64(nil), s.frameRMS[n:]...)
	s.frameVoice = append([]bool(nil), s.frameVoice[n:]...)
	s.frameWeak = append([]bool(nil), s.frameWeak[n:]...)
	// 残ったフレームの末尾の無音の長さを数え直す
	s.silentRun = 0
	for i := len(s.frameVoice) - 1; i >= 0 && !s.frameVoice[i]; i-- {
		s.silentRun++
	}
	return c
}

// Flush は残りをすべてチャンクとして返します(録音停止時に呼ぶ)。
func (s *Segmenter) Flush() []Chunk {
	var out []Chunk
	if len(s.pending) > 0 {
		frame := append(s.pending, make([]int16, s.frameSize-len(s.pending))...)
		s.pending = nil
		if c, ok := s.processFrame(frame); ok {
			out = append(out, c)
		}
	}
	if len(s.frameRMS) > 0 {
		out = append(out, s.cut(len(s.frameRMS)))
	}
	return out
}
