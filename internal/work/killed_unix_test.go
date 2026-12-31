//go:build unix

package work

import (
	"context"
	"math/rand"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestReallyKilled lets a separate process do the work and take it back, and kills it at random moments.
func TestReallyKilled(t *testing.T) {
	ctx := context.Background()
	slow := func(string, int) error { time.Sleep(2 * time.Millisecond); return nil }
	if dir := os.Getenv("KILLED_STORE"); dir != "" {
		s := &Store{dir}
		w, err := s.Open(os.Getenv("KILLED_RUN"), nil)
		must(t, err)
		w.Hook = slow
		if os.Getenv("KILLED_BACK") == "" {
			must(t, w.Do(ctx))
		} else {
			must(t, w.TakeBack(ctx))
		}
		w.Close()
		return
	}
	kills := 0
	for n := range 25 {
		d, plan := example(t)
		before := state(t, d)
		s := &Store{t.TempDir()}
		w, err := s.Start(ctx, plan(s), nil, "")
		must(t, err)
		id := w.ID
		w.Close()
		child := func(back string, after time.Duration) {
			c := exec.Command(os.Args[0], "-test.run=^TestReallyKilled$")
			c.Env = append(os.Environ(), "KILLED_STORE="+s.Dir, "KILLED_RUN="+id, "KILLED_BACK="+back)
			must(t, c.Start())
			time.AfterFunc(after, func() { _ = c.Process.Kill() })
			if c.Wait() != nil {
				kills++
			}
		}
		moment := func() time.Duration { return time.Duration(4+rand.Intn(70)) * time.Millisecond }
		for range n % 3 {
			child("", moment())
		}
		child("", moment())
		child("yes", moment())
		w, err = s.Open(id, nil)
		must(t, err)
		must(t, w.TakeBack(ctx))
		w.Close()
		if got := state(t, d); got != before {
			t.Fatalf("round %d: not as before\n%s\nbefore\n%s", n, got, before)
		}
	}
	t.Logf("%d processes killed", kills)
	if kills < 5 {
		t.Skip("this machine was too fast or too slow to be interrupted")
	}
}
