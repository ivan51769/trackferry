package takeover

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// clipFor is an announcement whose push the fake speaker comes for at once.
func clipFor(length time.Duration, volume int) Clip {
	f := make(chan struct{})
	close(f)
	return Clip{Track: Track{URL: "http://nas/stream/clip.wav", Fetched: f, Length: length}, Volume: volume}
}

func volumeOf(sp *fakeSpeaker) int { sp.mu.Lock(); defer sp.mu.Unlock(); return sp.volume }

func TestInterjectResumesTheSong(t *testing.T) {
	e, sp, st := quick(t)
	asked := seekable(t, e, sp)
	ctx := context.Background()
	c := clipFor(100*time.Millisecond, 70)
	during := 0
	c.Started = func() { during = volumeOf(sp) }
	res, err := e.Interject(ctx, "d1", "LX06", c)
	if err != nil || !res.Resumed {
		t.Fatal(res, err)
	}
	if during != 70 || volumeOf(sp) != 40 {
		t.Fatalf("volume %d during, %d after", during, volumeOf(sp))
	}
	if _, pending, _ := st.PendingVolume(ctx, "d1"); pending {
		t.Fatal("a volume is still waiting to be restored")
	}
	select {
	case <-asked:
	default:
		t.Fatal("not continued from where it was")
	}
	if !e.Playing("d1") {
		t.Fatal("the run ended")
	}
	e.Press(ctx, "d1", ControlStop)
}

func TestInterjectLeavesAPausedSongPaused(t *testing.T) {
	e, sp, _ := quick(t)
	asked := seekable(t, e, sp)
	ctx := context.Background()
	if err := e.Press(ctx, "d1", ControlPause); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	res, err := e.Interject(ctx, "d1", "LX06", clipFor(50*time.Millisecond, 0))
	if err != nil || res.Resumed {
		t.Fatal(res, err)
	}
	select {
	case <-asked:
		t.Fatal("a paused song started by itself")
	case <-time.After(100 * time.Millisecond):
	}
	// The speaker has lost the song: play has to push it again.
	if err := e.Press(ctx, "d1", ControlPlay); err != nil {
		t.Fatal(err)
	}
	select {
	case <-asked:
	case <-time.After(2 * time.Second):
		t.Fatal("play did not bring the song back")
	}
	e.Press(ctx, "d1", ControlStop)
}

func TestInterjectOnAnIdleSpeaker(t *testing.T) {
	e, sp, _ := quick(t)
	sp.playing = ""
	res, err := e.Interject(context.Background(), "d1", "LX06", clipFor(50*time.Millisecond, 25))
	if err != nil || res.Resumed || e.Playing("d1") {
		t.Fatal(res, err)
	}
	p, _ := sp.PlayStatus(context.Background(), "d1")
	if p.Playing() || p.Volume != 40 {
		t.Fatalf("left looping or at the wrong volume: %+v", p)
	}
	if !slices.Contains(sp.volumes, 25) {
		t.Fatal(sp.volumes)
	}
}

func TestInterjectNotFetchedRestoresTheSong(t *testing.T) {
	e, sp, _ := quick(t)
	asked := seekable(t, e, sp)
	c := clipFor(50*time.Millisecond, 70)
	c.Track.Fetched = make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := e.Interject(ctx, "d1", "LX06", c); !errors.Is(err, ErrClipCancelled) {
		t.Fatal(err)
	}
	select {
	case <-asked:
	case <-time.After(2 * time.Second):
		t.Fatal("the song did not go on")
	}
	if volumeOf(sp) != 40 {
		t.Fatal(volumeOf(sp))
	}
	e.Press(context.Background(), "d1", ControlStop)
}

func TestStopEndsAnAnnouncement(t *testing.T) {
	e, sp, _ := quick(t)
	sp.playing = ""
	c := clipFor(10*time.Second, 70)
	c.Started = func() { go e.Press(context.Background(), "d1", ControlStop) }
	if _, err := e.Interject(context.Background(), "d1", "LX06", c); !errors.Is(err, ErrClipStopped) {
		t.Fatal(err)
	}
	if volumeOf(sp) != 40 {
		t.Fatal(volumeOf(sp))
	}
}

// A song that starts during an announcement takes the speaker; the announcement is played over it.
func TestInterjectSurvivesANewSong(t *testing.T) {
	e, sp, _ := quick(t)
	sp.playing = ""
	starts := 0
	c := clipFor(300*time.Millisecond, 70)
	c.Started = func() {
		if starts++; starts == 1 {
			r := req(sp)
			r.Track.Length = time.Hour
			r.Track.Resume = func(_ context.Context, at time.Duration) (Track, time.Duration, error) {
				f := make(chan struct{})
				close(f)
				return Track{URL: "http://nas/stream/y.mp3", Fetched: f}, at, nil
			}
			if _, err := e.Start(context.Background(), r); err != nil {
				t.Error(err)
			}
		}
	}
	fresh := 0
	c.Fresh = func() (Track, func(), error) {
		fresh++
		n := clipFor(300*time.Millisecond, 70)
		n.Track.URL = "http://nas/stream/clip-again.wav"
		return n.Track, nil, nil
	}
	res, err := e.Interject(context.Background(), "d1", "LX06", c)
	if err != nil || starts != 2 || !res.Resumed || fresh != 1 {
		t.Fatal(res, err, starts, fresh)
	}
	if !slices.Contains(sp.urls(), "http://nas/stream/clip-again.wav") {
		t.Fatal("the second try pushed the silenced address again", sp.urls())
	}
	if volumeOf(sp) != 40 {
		t.Fatal(volumeOf(sp))
	}
	e.Press(context.Background(), "d1", ControlStop)
}

// Stop pressed while an announcement plays over a song ends both: it is not tried again.
func TestStopDuringAnAnnouncementOverASong(t *testing.T) {
	e, sp, _ := quick(t)
	seekable(t, e, sp)
	starts := 0
	c := clipFor(10*time.Second, 70)
	c.Started = func() {
		if starts++; starts == 1 {
			go e.Press(context.Background(), "d1", ControlStop)
		}
	}
	c.Fresh = func() (Track, func(), error) { t.Error("tried again after stop"); return c.Track, nil, nil }
	if _, err := e.Interject(context.Background(), "d1", "LX06", c); !errors.Is(err, ErrClipStopped) {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if starts != 1 || e.Playing("d1") {
		t.Fatal(starts, e.Playing("d1"))
	}
}
