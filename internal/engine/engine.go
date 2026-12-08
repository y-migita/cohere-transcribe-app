// Package engine は transcribe.cpp(ggml・Metal)をアプリの中で直接呼ぶ文字起こしと話者分離です。
// サーバーも Python も使わず、音声はこの Mac のプロセスの外に出ません。
//
// transcribe.cpp は scripts/build-native.sh で .native/ に静的ライブラリとしてビルドしてからリンクします。
// cgo を使うのはこのパッケージだけで、main からだけ読み込みます(ほかのパッケージのテストは純粋な Go のまま)。
package engine

/*
#cgo CFLAGS: -I${SRCDIR}/../../.native/include -mmacosx-version-min=14.0
#cgo LDFLAGS: -L${SRCDIR}/../../.native/lib -ltranscribe -lggml -lggml-cpu -lggml-metal -lggml-base -lc++ -lm
#cgo LDFLAGS: -framework Accelerate -framework Foundation -framework Metal -framework MetalKit -mmacosx-version-min=14.0
#include <stdlib.h>
#include "transcribe.h"
#include "transcribe/diarize.h"

// 中止の合図。Go 側が別のスレッドから 1 を書き、実行中のスレッドが読む
static bool lt_should_abort(void * p) { return __atomic_load_n((int *) p, __ATOMIC_RELAXED) != 0; }
static void lt_set_abort(struct transcribe_session * s, int * flag) {
	transcribe_set_abort_callback(s, lt_should_abort, flag);
}
static void lt_set_diarize_abort(struct transcribe_diarize_session * s, int * flag) {
	transcribe_diarize_set_abort_callback(s, lt_should_abort, flag);
}
static void lt_flag(int * flag, int v) { __atomic_store_n(flag, v, __ATOMIC_RELAXED); }
static void lt_quiet(transcribe_log_level level, const char * msg, void * ud) { (void) level; (void) msg; (void) ud; }
static void lt_silence_logs(void) { transcribe_log_set(lt_quiet, NULL); }
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"unsafe"
)

func init() {
	// ライブラリのログ(Metal のカーネルの読み込みなど)は標準エラーに大量に出るので止める
	C.lt_silence_logs()
}

// Version は組み込んだ transcribe.cpp のバージョンです。
func Version() string { return C.GoString(C.transcribe_version()) }

// Error は transcribe.cpp が返した失敗です。
type Error struct {
	Op     string
	Status int
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s に失敗しました: %s", e.Op, C.GoString(C.transcribe_status_string(C.int(e.Status))))
}

// Retryable は同じ入力で試し直せば通る見込みがあるかを返します。
// モデルの不備や入力の誤りは何度送っても同じなので試し直しません。
func (e *Error) Retryable() bool {
	switch e.Status {
	case C.TRANSCRIBE_ERR_OOM, C.TRANSCRIBE_ERR_BACKEND:
		return true
	}
	return false
}

func statusErr(op string, st C.transcribe_status) error {
	if st == C.TRANSCRIBE_OK {
		return nil
	}
	return &Error{Op: op, Status: int(st)}
}

// Word は単語ごとの時刻(音声の先頭からの秒)です。
type Word struct {
	Text  string
	Start float64
	End   float64
}

// Result は 1 回の文字起こしの結果です。
type Result struct {
	Text  string
	Words []Word
	// Partial は出力が上限で切れたか、同じ言葉の繰り返しで止めたかです(Text はそこまでの分)。
	Partial bool
}

// abortFlag は C のメモリに置いた中止の合図です(Go のポインタを C に渡したままにしない)。
type abortFlag struct{ p *C.int }

func newAbortFlag() abortFlag {
	p := (*C.int)(C.calloc(1, C.size_t(unsafe.Sizeof(C.int(0)))))
	return abortFlag{p: p}
}

func (f abortFlag) free() { C.free(unsafe.Pointer(f.p)) }

// watch は ctx が終わったら中止の合図を立てます。戻り値の関数で見張りを止め、合図を下ろします。
func (f abortFlag) watch(ctx context.Context) func() {
	C.lt_flag(f.p, 0)
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		select {
		case <-ctx.Done():
			C.lt_flag(f.p, 1)
		case <-done:
		}
	}()
	return func() {
		close(done)
		<-finished
		C.lt_flag(f.p, 0)
	}
}

// Model は読み込んだ文字起こしモデルです。同時に 1 つの実行だけを受け付けます(中で順番を待ちます)。
type Model struct {
	mu     sync.Mutex
	sess   *C.struct_transcribe_session
	abort  abortFlag
	closed bool
}

// Open は GGUF のモデルを読み込みます。Metal が使えればそちらで動きます。
func Open(path string) (*Model, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var sess *C.struct_transcribe_session
	if err := statusErr("モデルの読み込み", C.transcribe_open(cpath, nil, nil, &sess)); err != nil {
		return nil, err
	}
	m := &Model{sess: sess, abort: newAbortFlag()}
	C.lt_set_abort(sess, m.abort.p)
	return m, nil
}

// Close はモデルを解放します。実行中なら終わるのを待ちます。
func (m *Model) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	C.transcribe_close(m.sess)
	m.sess = nil
	m.abort.free()
}

// Transcribe は 16kHz モノラルの音声を文字にします。language は "ja" などで、"auto" か空なら自動で判定します。
func (m *Model) Transcribe(ctx context.Context, pcm []float32, language string) (*Result, error) {
	if len(pcm) == 0 {
		return nil, errors.New("音声データが空です")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("モデルはもう閉じています")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var rp C.struct_transcribe_run_params
	C.transcribe_run_params_init(&rp)
	rp.timestamps = C.TRANSCRIBE_TIMESTAMPS_WORD
	if lang := strings.TrimSpace(language); lang != "" && lang != "auto" {
		clang := C.CString(lang)
		defer C.free(unsafe.Pointer(clang))
		rp.language = clang
	}

	stop := m.abort.watch(ctx)
	st := C.transcribe_run(m.sess, (*C.float)(unsafe.Pointer(&pcm[0])), C.int(len(pcm)), &rp)
	stop()

	partial := false
	switch st {
	case C.TRANSCRIBE_OK:
	case C.TRANSCRIBE_ERR_OUTPUT_TRUNCATED, C.TRANSCRIBE_ERR_OUTPUT_REPETITION:
		partial = true // そこまでの文字は入っている
	case C.TRANSCRIBE_ERR_ABORTED:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, statusErr("文字起こし", st)
	default:
		return nil, statusErr("文字起こし", st)
	}

	out := &Result{Text: strings.TrimSpace(C.GoString(C.transcribe_full_text(m.sess))), Partial: partial}
	n := int(C.transcribe_n_words(m.sess))
	for i := range n {
		var w C.struct_transcribe_word
		C.transcribe_word_init(&w)
		if C.transcribe_get_word(m.sess, C.int(i), &w) != C.TRANSCRIBE_OK || w.text == nil {
			continue
		}
		out.Words = append(out.Words, Word{
			Text:  C.GoString(w.text),
			Start: float64(w.t0_ms) / 1000,
			End:   float64(w.t1_ms) / 1000,
		})
	}
	return out, nil
}

// Turn は話者分離の 1 区間(音声の先頭からの秒)です。Speaker は 1 から、話し始めた順の番号です。
type Turn struct {
	Speaker int
	Start   float64
	End     float64
}

// Diarizer は読み込んだ話者分離モデルです。同時に 1 つの実行だけを受け付けます。
type Diarizer struct {
	mu     sync.Mutex
	model  *C.struct_transcribe_model
	sess   *C.struct_transcribe_diarize_session
	abort  abortFlag
	closed bool
	// MaxSpeakers はこのモデルが分けられる最大の人数です。
	MaxSpeakers int
}

// OpenDiarizer は話者分離の GGUF モデルを読み込みます。
func OpenDiarizer(path string) (*Diarizer, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var model *C.struct_transcribe_model
	if err := statusErr("話者分離モデルの読み込み", C.transcribe_model_load_file(cpath, nil, &model)); err != nil {
		return nil, err
	}
	var info C.struct_transcribe_diarize_info
	C.transcribe_diarize_info_init(&info)
	if err := statusErr("話者分離モデルの確認", C.transcribe_diarize_get_info(model, &info)); err != nil {
		C.transcribe_model_free(model)
		return nil, err
	}
	var sess *C.struct_transcribe_diarize_session
	if err := statusErr("話者分離の準備", C.transcribe_diarize_session_init(model, nil, &sess)); err != nil {
		C.transcribe_model_free(model)
		return nil, err
	}
	d := &Diarizer{model: model, sess: sess, abort: newAbortFlag(), MaxSpeakers: int(info.max_speakers)}
	C.lt_set_diarize_abort(sess, d.abort.p)
	return d, nil
}

// Close は話者分離モデルを解放します。実行中なら終わるのを待ちます。
func (d *Diarizer) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	C.transcribe_diarize_session_free(d.sess)
	C.transcribe_model_free(d.model)
	d.sess, d.model = nil, nil
	d.abort.free()
}

// Diarize は録音全体を 1 回で話者ごとの区間に分けます。話者の番号は 1 回の実行の中でだけ意味を持つので、
// 区切った一部ずつではなく、必ず全体を渡します。
func (d *Diarizer) Diarize(ctx context.Context, pcm []float32) ([]Turn, error) {
	if len(pcm) == 0 {
		return nil, errors.New("音声データが空です")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, errors.New("話者分離モデルはもう閉じています")
	}
	stop := d.abort.watch(ctx)
	st := C.transcribe_diarize_run(d.sess, (*C.float)(unsafe.Pointer(&pcm[0])), C.int(len(pcm)), nil)
	stop()
	if st == C.TRANSCRIBE_ERR_ABORTED && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := statusErr("話者分離", st); err != nil {
		return nil, err
	}
	n := int(C.transcribe_diarize_n_segments(d.sess))
	out := make([]Turn, 0, n)
	for i := range n {
		var s C.struct_transcribe_speaker_segment
		C.transcribe_speaker_segment_init(&s)
		if C.transcribe_diarize_get_segment(d.sess, C.int(i), &s) != C.TRANSCRIBE_OK || s.speaker_id <= 0 {
			continue
		}
		out = append(out, Turn{Speaker: int(s.speaker_id), Start: float64(s.t0_ms) / 1000, End: float64(s.t1_ms) / 1000})
	}
	return out, nil
}
