package ui

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

// StreamLoop is the live mode for --json: the frames must reach the writer
// exactly as produced, with nothing a JSON consumer would choke on.
func TestStreamLoopWritesFramesVerbatim(t *testing.T) {
	stop := errors.New("stop")
	calls := 0
	var buf bytes.Buffer
	err := StreamLoop(&buf, time.Millisecond, func() (string, error) {
		calls++
		if calls > 3 {
			return "", stop
		}
		return `{"frame": ` + string(rune('0'+calls)) + "}\n", nil
	})
	if !errors.Is(err, stop) {
		t.Fatalf("StreamLoop returned %v, want the error from next", err)
	}
	want := "{\"frame\": 1}\n{\"frame\": 2}\n{\"frame\": 3}\n"
	if buf.String() != want {
		t.Errorf("output = %q, want %q", buf.String(), want)
	}
	if strings.ContainsRune(buf.String(), '\x1b') {
		t.Error("output contains terminal escape sequences")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// A consumer that goes away (closed pipe) ends the loop instead of spinning.
func TestStreamLoopStopsOnWriteError(t *testing.T) {
	calls := 0
	err := StreamLoop(failingWriter{}, time.Millisecond, func() (string, error) {
		calls++
		return "{}\n", nil
	})
	if err == nil || calls != 1 {
		t.Errorf("err = %v after %d calls, want a write error after the first", err, calls)
	}
}
