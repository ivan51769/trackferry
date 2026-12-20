package routing

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"trackferry/internal/intent"
	"trackferry/internal/library"
	"trackferry/internal/lists"
	"trackferry/internal/store"
)

func TestFolderByVoice(t *testing.T) {
	ctx, log := context.Background(), slog.New(slog.DiscardHandler)
	dir := t.TempDir()
	for _, p := range []string{
		"华语/示例歌手甲/晨光.mp3", "华语/示例歌手甲/晚风.mp3", "华语/示例歌手乙/山谷.mp3",
		"儿歌/小星星.mp3", "旧盘/华语/河流.mp3",
	} {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte{0xff, 0xfb, 0x90, 0x64}, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	lib := library.New(dir, st, log)
	if err := lib.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	shelf := &lists.Service{Lib: lib, St: st, Log: log}
	r := &Router{Library: lib, Lists: shelf, Log: log}
	ask := func(q string, track int64) *Route {
		c := ctx
		if track != 0 {
			c = After(ctx, Previous{Title: "x", Track: track})
		}
		return r.Decide(c, intent.Parse(q), q)
	}

	// The shallower 华语 wins over 旧盘/华语, with its subfolders.
	rt := ask("播放华语文件夹", 0)
	if rt.Decision != Local || rt.List != "文件夹“华语”" || len(rt.Queue()) != 3 || rt.Queue()[0] != rt.TrackID {
		t.Fatalf("named: %+v", rt)
	}
	// While a song plays: the folder it is in.
	star := lib.Song("小星星", "", "小星星").Matches[0].ID
	if rt := ask("播放这个文件夹", star); rt.List != "文件夹“儿歌”" || len(rt.Queue()) != 1 {
		t.Fatalf("this folder: %+v", rt)
	}
	for q, c := range map[string]struct {
		track int64
		why   string
	}{"播放这个文件夹": {0, "不知道"}, "播放不存在的文件夹": {0, "没有文件夹"}} {
		if rt := ask(q, c.track); rt.Decision != Native || !strings.Contains(rt.Reason, c.why) {
			t.Errorf("%s: %+v", q, rt)
		}
	}
	// The page's switch for folders turns the voice off too.
	if err := lib.SetFoldersEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if rt := ask("播放华语文件夹", 0); rt.Decision != Native || !strings.Contains(rt.Reason, "没有打开") {
		t.Errorf("folders off: %+v", rt)
	}
}
