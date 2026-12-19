package mediasrv

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	tags "trackferry/internal/audio"
	"trackferry/internal/feiniu"
)

func TestServerLyricsFallback(t *testing.T) {
	const embedded = "[00:03.12]落在树上的光"
	path := filepath.Join(t.TempDir(), "demo.mp3")
	if err := os.WriteFile(path, []byte{0xff, 0xfb, 0x90, 0x64}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := tags.WriteTags(path, ".mp3", tags.TagData{Lyrics: embedded}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	original := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "" {
			t.Error("missing byte range")
		}
		switch r.URL.Path {
		case "/Audio/demo/stream":
			if r.URL.Query().Get("static") != "true" {
				t.Error("expected static original")
			}
		case "/rest/stream.view":
			if r.URL.Query().Get("format") != "raw" {
				t.Error("expected raw stream")
			}
		case "/music/api/v1/track/stream":
			if r.URL.Query().Get("guid") != "demo" {
				t.Error("wrong song")
			}
		default:
			t.Errorf("unexpected stream %s", r.URL.Path)
		}
		http.ServeContent(w, r, "demo.mp3", time.Time{}, bytes.NewReader(b))
	}
	mux := http.NewServeMux()
	reply := func(p, body string) {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, body)
		})
	}
	reply("/Audio/native/Lyrics", `{"Lyrics":[{"Text":"自带歌词","Start":12500000}]}`)
	reply("/Audio/demo/Lyrics", `{"Lyrics":[{"Text":"","Start":0}]}`)
	mux.HandleFunc("/Audio/demo/stream", original)
	reply("/rest/getSong.view", `{"subsonic-response":{"status":"ok","song":{"id":"demo","title":"晨光","suffix":"mp3"}}}`)
	reply("/rest/getLyricsBySongId.view", `{"subsonic-response":{"status":"ok","lyricsList":{"structuredLyrics":[]}}}`)
	reply("/rest/getLyrics.view", `{"subsonic-response":{"status":"ok","lyrics":{"value":"No lyrics"}}}`)
	mux.HandleFunc("/rest/stream.view", original)
	reply("/music/api/v1/lyric/list", `{"code":0,"data":{"list":[]}}`)
	mux.HandleFunc("/music/api/v1/track/stream", original)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected path %s", r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx := t.Context()
	j, err := NewJellyfin(t.TempDir(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	j.acct = &Account{URL: srv.URL, UserID: "listener"}
	if text, err := j.Lyrics(ctx, "native"); err != nil || text != "[00:01.25]自带歌词" {
		t.Errorf("native Jellyfin lyrics: %q %v", text, err)
	}
	if text, err := j.Lyrics(ctx, "demo"); err != nil || text != embedded {
		t.Errorf("Jellyfin tags: %q %v", text, err)
	}
	n, err := NewNavidrome(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n.acct = &Account{URL: srv.URL, User: "demo", Salt: "test", Token: "sample"}
	if text, err := n.Lyrics(ctx, "demo"); err != nil || text != embedded {
		t.Errorf("Navidrome tags: %q %v", text, err)
	}
	file := filepath.Join(t.TempDir(), "demo.json")
	if err := os.WriteFile(file, []byte(`{"base":"`+srv.URL+`","user":"demo","token":"sample","device_id":"demo"}`), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := feiniu.NewManager(file)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := f.Lyrics(ctx, "demo"); err != nil || text != embedded {
		t.Errorf("Feiniu tags: %q %v", text, err)
	}
}
