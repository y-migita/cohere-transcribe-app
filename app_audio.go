package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"live-transcribe/internal/live"
)

// minAudioSeconds より短い録音は音声を残しません(押してすぐ止めたときなど)。
const minAudioSeconds = 0.5

// audioBitrate は保存する音声(AAC)のビットレート。16kHz モノラルの話し声なら十分で、1 時間で約 12 MB
const audioBitrate = "32000"

// encodeAudio は WAV を AAC の m4a に変換します。
func encodeAudio(ctx context.Context, in, out string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/afconvert", "-f", "m4af", "-d", "aac", "-b", audioBitrate, in, out)
	if b, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(string(b))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("音声を変換できませんでした(%s)", msg)
	}
	return nil
}

// saveAudio は録音全体を、議事録と同じ名前の .m4a として隣に保存します。1 回だけ試します
// (失敗しても、もう一度は試さない)。同じ名前のファイルがあれば上書きせず、_2 などを付けます。
func (a *App) saveAudio(rec *recording) error {
	rec.audioMu.Lock()
	defer rec.audioMu.Unlock()
	a.mu.Lock()
	done, md := rec.audioDone, rec.base
	a.mu.Unlock()
	if done || rec.tap == nil {
		return nil
	}
	defer func() {
		a.mu.Lock()
		rec.audioDone = true
		a.mu.Unlock()
	}()
	if float64(rec.tap.samples())/16000 < minAudioSeconds {
		return nil
	}
	// 変換の入力にする WAV は、録音の一時ファイルと同じく自分だけが読める場所に置く
	f, err := os.CreateTemp("", "livetranscribe-rec-*.wav")
	if err != nil {
		return err
	}
	wav := f.Name()
	_ = f.Close()
	defer os.Remove(wav)
	if err := rec.tap.writeWAV(wav); err != nil {
		return err
	}
	dir := filepath.Dir(md)
	name := strings.TrimSuffix(filepath.Base(md), ".md")
	f, err = os.CreateTemp(dir, "."+name+".*.m4a.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_ = f.Close()
	defer os.Remove(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), convertTimeout)
	defer cancel()
	if err := a.p.encodeAudio(ctx, wav, tmp); err != nil {
		return err
	}
	// 議事録より読める人を増やさない
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(md); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	out, err := linkUnique(tmp, dir, name, ".m4a")
	if err != nil {
		return err
	}
	a.mu.Lock()
	rec.audio = out
	a.mu.Unlock()
	return nil
}

// linkUnique は tmp を dir/base.ext として置きます。同名があれば base_2.ext … にします(上書きしない)。
func linkUnique(tmp, dir, base, ext string) (string, error) {
	for i := 1; i < 1000; i++ {
		name := base + ext
		if i > 1 {
			name = fmt.Sprintf("%s_%d%s", base, i, ext)
		}
		path := filepath.Join(dir, name)
		err := os.Link(tmp, path)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("%s で始まるファイルが多すぎます", base)
}

// emitStateIfCur は rec が画面の録音なら状態を知らせます。
func (a *App) emitStateIfCur(rec *recording) {
	a.mu.Lock()
	cur := a.cur == rec
	a.mu.Unlock()
	if cur {
		a.emitState()
	}
}

// audioPath は画面の録音の音声を返す URL のパスです。?rec= に録音の番号を付けます。
const audioPath = "/recording-audio"

// audioServer は画面の録音の音声を返します(Wails のアセットサーバーが、埋め込みにないパスをここに回す)。
// 返すのは画面に出している録音の音声だけで、リクエストからパスは受け取りません。
// App とは別の型にする(App のメソッドにすると、画面から呼べる関数として公開されてしまう)
type audioServer struct{ a *App }

func (srv audioServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a := srv.a
	if r.URL.Path != audioPath || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	a.mu.Lock()
	var file string
	if a.cur != nil && strconv.Itoa(a.cur.id) == r.URL.Query().Get("rec") {
		file = a.cur.audio
	}
	a.mu.Unlock()
	if file == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "audio/mp4")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, file)
}

// editableLocked は rec の区間を直せるかを返します。録音・文字起こし・再実行・話者分離の途中は
// 区間が書き換わるので直せません。a.mu を持って呼びます。
func (a *App) editableLocked(rec *recording) bool {
	return a.state == live.StateIdle && a.retrying == 0 && !a.switching && !rec.diarizing && rec.session.Idle()
}

// EditSegment は画面で直した区間を反映して、自動保存します。録音・文字起こし・話者分離の途中は直せません。
func (a *App) EditSegment(seq int, e live.SegmentEdit) (live.Segment, error) {
	a.mu.Lock()
	rec := a.cur
	ok := rec != nil && a.editableLocked(rec)
	a.mu.Unlock()
	if !ok {
		return live.Segment{}, errors.New("録音・文字起こし・話者分離の途中は直せません。終わってからもう一度お試しください")
	}
	return rec.session.Edit(seq, e) // 区間の知らせが出て、自動保存される
}
