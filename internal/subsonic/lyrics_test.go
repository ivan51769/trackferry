package subsonic

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"trackferry/internal/audio"
	"trackferry/internal/online"
)

func TestSubsonicSourceEmbeddedLyrics(t *testing.T) {
	const want = "[00:02.50]山谷的回声"
	file := filepath.Join(t.TempDir(), "song.flac")
	header := append([]byte("fLaC\x80\x00\x00\x22"), make([]byte, 34)...)
	if err := os.WriteFile(file, append(header, make([]byte, 400)...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := audio.WriteTags(file, ".flac", audio.TagData{Lyrics: want}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/getLyricsBySongId.view":
			if r.URL.Query().Get("id") == "native" {
				io.WriteString(w, `{"subsonic-response":{"status":"ok","lyricsList":{"structuredLyrics":[{"synced":true,"line":[{"start":1000,"value":"原生同步歌词"}]}]}}}`)
				return
			}
			http.NotFound(w, r)
		case "/rest/getLyrics.view":
			if r.URL.Query().Get("title") == "旧接口" {
				io.WriteString(w, `{"subsonic-response":{"status":"ok","lyrics":{"value":"纯文本歌词"}}}`)
				return
			}
			http.NotFound(w, r)
		case "/rest/stream.view":
			if r.URL.Query().Get("id") != "demo" || r.URL.Query().Get("format") != "raw" || r.Header.Get("Range") == "" {
				t.Error("unexpected audio request")
			}
			http.ServeContent(w, r, "sample.flac", time.Time{}, bytes.NewReader(data))
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base, err := Base(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	src := &Source{name: Prefix + "demo", c: NewClient(base, "demo", "test", srv.Client())}
	for _, tc := range []struct{ id, title, want string }{
		{"native", "新接口", "[00:01.00]原生同步歌词"},
		{"legacy", "旧接口", "纯文本歌词"},
		{"demo", "无歌词接口", want},
	} {
		got, err := src.Lyrics(t.Context(), online.Candidate{ID: tc.id, Title: tc.title, Format: "flac"})
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v", tc.id, got, err)
		}
	}
}
