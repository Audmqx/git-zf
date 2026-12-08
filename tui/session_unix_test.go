//go:build unix

package tui

import (
	"context"
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

// opened is a split session between two screens, its output emptied, that
// records the signals it re-raises and whether it stopped itself.
func opened(t *testing.T) (ts *testSession, raised *[]os.Signal, stopped *bool) {
	t.Helper()
	ts = newTestSession(true, 24)
	ts.screen(t)
	ts.out.Reset()
	raised, stopped = new([]os.Signal), new(bool)
	ts.raise = func(sig os.Signal) { *raised = append(*raised, sig) }
	ts.stop = func() { *stopped = true }

	return ts, raised, stopped
}

func TestSession_Interrupt(t *testing.T) {
	l24 := layout{rows: 24, cols: 80, top: 12}
	// waiting is an opened session whose watcher runs (set by hand: the
	// tests have none), under an interrupt context.
	waiting := func(t *testing.T) (*testSession, *[]os.Signal, context.Context, context.CancelFunc) {
		t.Helper()
		ts, raised, _ := opened(t)
		ts.watching = true
		ctx, release := ts.interruptContext(context.Background())
		t.Cleanup(release)

		return ts, raised, ctx, release
	}

	t.Run("an interrupt under an interrupt context cancels it and nothing else", func(t *testing.T) {
		ts, raised, ctx, _ := waiting(t)
		ts.onSignal(syscall.SIGINT)
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Errorf("ctx.Err() = %v, want canceled", ctx.Err())
		}
		if len(*raised) != 0 || ts.dying || ts.active == nil || ts.out.Len() != 0 {
			t.Errorf("out=%q dying=%v raised=%v active=%v", ts.out.String(), ts.dying, *raised, ts.active)
		}
	})

	t.Run("a second interrupt during the wait is swallowed too", func(t *testing.T) {
		ts, raised, _, _ := waiting(t)
		ts.onSignal(syscall.SIGINT)
		ts.onSignal(syscall.SIGINT)
		if len(*raised) != 0 || ts.dying {
			t.Errorf("dying=%v raised=%v", ts.dying, *raised)
		}
	})

	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP} {
		t.Run(sig.String()+" still ends the process during the wait", func(t *testing.T) {
			ts, raised, _, _ := waiting(t)
			ts.onSignal(sig)
			if ts.out.String() != l24.closeSeq() || !ts.dying || len(*raised) != 1 || (*raised)[0] != sig {
				t.Errorf("out=%q dying=%v raised=%v", ts.out.String(), ts.dying, *raised)
			}
		})
	}

	t.Run("release cancels the context", func(t *testing.T) {
		_, _, ctx, release := waiting(t)
		release()
		if ctx.Err() == nil {
			t.Error("ctx is not done after release")
		}
	})

	t.Run("after release an interrupt ends the process as before", func(t *testing.T) {
		ts, raised, _, release := waiting(t)
		release()
		ts.onSignal(syscall.SIGINT)
		if !ts.dying || len(*raised) != 1 || (*raised)[0] != syscall.SIGINT {
			t.Errorf("dying=%v raised=%v", ts.dying, *raised)
		}
	})

	t.Run("the parent's cancellation passes through", func(t *testing.T) {
		ts, _, _ := opened(t)
		ts.watching = true
		parent, cancel := context.WithCancel(context.Background())
		ctx, release := ts.interruptContext(parent)
		defer release()
		cancel()
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Error("ctx is not done after the parent was cancelled")
		}
	})

	// Not parallel: it sends a signal to the test process.
	t.Run("without a watcher the signal itself cancels the context", func(t *testing.T) {
		ts, _, _ := opened(t)
		ctx, release := ts.interruptContext(context.Background())
		defer release()
		if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
			t.Fatalf("kill: %v", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Error("ctx is not done after SIGINT")
		}
	})
}

func TestSession_Signals(t *testing.T) {
	l24 := layout{rows: 24, cols: 80, top: 12}

	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP} {
		t.Run(sig.String()+" between screens gives the terminal back and lets the signal through", func(t *testing.T) {
			ts, raised, _ := opened(t)
			ts.onSignal(sig)
			if ts.out.String() != l24.closeSeq() || !ts.dying || len(*raised) != 1 || (*raised)[0] != sig {
				t.Errorf("out=%q dying=%v raised=%v", ts.out.String(), ts.dying, *raised)
			}
		})
	}

	t.Run("an interrupt while a screen runs is bubbletea's", func(t *testing.T) {
		ts, raised, _ := opened(t)
		ts.inScreen = true
		ts.onSignal(syscall.SIGINT)
		if ts.out.Len() != 0 || ts.dying || len(*raised) != 0 || ts.active == nil {
			t.Errorf("out=%q dying=%v raised=%v", ts.out.String(), ts.dying, *raised)
		}
	})

	t.Run("a stop between screens hands the shell the whole terminal", func(t *testing.T) {
		ts, _, stopped := opened(t)
		ts.onSignal(syscall.SIGTSTP)
		if ts.out.String() != "\x1b7\x1b[r\x1b8" || !*stopped || ts.active == nil {
			t.Errorf("out=%q stopped=%v", ts.out.String(), *stopped)
		}
	})

	t.Run("a stop while a screen runs is ignored", func(t *testing.T) {
		ts, _, stopped := opened(t)
		ts.inScreen = true
		ts.onSignal(syscall.SIGTSTP)
		if ts.out.Len() != 0 || *stopped {
			t.Errorf("out=%q stopped=%v", ts.out.String(), *stopped)
		}
	})

	t.Run("a continue sets the region again", func(t *testing.T) {
		ts, _, _ := opened(t)
		ts.onSignal(syscall.SIGCONT)
		if ts.out.String() != "\x1b7\x1b[13;24r\x1b8" {
			t.Errorf("out=%q", ts.out.String())
		}
	})

	t.Run("a continue with no split writes nothing", func(t *testing.T) {
		ts := newTestSession(false, 24)
		ts.onSignal(syscall.SIGCONT)
		if ts.out.Len() != 0 {
			t.Errorf("out=%q", ts.out.String())
		}
	})
}
