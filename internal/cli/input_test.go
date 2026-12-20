package cli

import (
	"bytes"
	"io"
	"testing"
)

// chunks is an io.Reader that returns one chunk per Read and, before each,
// keeps a reference to every buffer the lineReader has held, so a test can
// look at what is left in them afterwards.
type chunks struct {
	lr     *lineReader
	parts  []string
	backed [][]byte
}

func (c *chunks) Read(p []byte) (int, error) {
	if c.lr != nil {
		c.backed = append(c.backed, c.lr.pend[:cap(c.lr.pend)], c.lr.chunk)
	}
	if len(c.parts) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.parts[0])
	c.parts = c.parts[1:]
	return n, nil
}

func TestLineReaderSplitsLikeReadBytes(t *testing.T) {
	c := &chunks{parts: []string{"a\r\n\nb", "c\nd\r", "\ntail"}}
	lr := newLineReader(c)
	for _, want := range []string{"a", "", "bc", "d", "tail"} {
		got, err := lr.next()
		if err != nil || string(got) != want {
			t.Fatalf("next() = %q, %v; want %q", got, err, want)
		}
	}
	if got, err := lr.next(); err != io.EOF || got != nil {
		t.Fatalf("at the end: %q, %v", got, err)
	}
	if got, err := lr.next(); err != io.EOF || got != nil {
		t.Fatalf("after the end: %q, %v", got, err)
	}
}

// TestPasswordLeavesNoCopyInTheReader: once the line is handed out, the
// reader's buffers (the current ones and every one it outgrew) hold no byte
// of it. bufio.Reader kept the last 4 KiB it read, and trimEOL and line's
// string(...) made two more copies of every password.
func TestPasswordLeavesNoCopyInTheReader(t *testing.T) {
	secret := "correct horse battery staple, long enough to make the buffer grow twice over"
	// Split across many reads, so pend is reallocated on the way.
	var parts []string
	for i := 0; i < len(secret); i += 7 {
		parts = append(parts, secret[i:min(i+7, len(secret))])
	}
	parts[len(parts)-1] += "\r\nnext line\n"
	c := &chunks{parts: parts}
	lr := newLineReader(c)
	c.lr = lr
	got, err := lr.next()
	if err != nil || string(got) != secret {
		t.Fatalf("next() = %q, %v", got, err)
	}
	c.backed = append(c.backed, lr.pend[:cap(lr.pend)], lr.chunk)
	if len(c.backed) < 6 {
		t.Fatalf("only %d buffers seen: the test no longer makes the reader grow", len(c.backed))
	}
	for i, b := range c.backed {
		for _, frag := range []string{"horse", "battery", "staple", "twice"} {
			if bytes.Contains(b, []byte(frag)) {
				t.Errorf("buffer %d still holds %q: %q", i, frag, b)
			}
		}
	}
	// What is not handed out yet is still there.
	if !bytes.Contains(lr.pend, []byte("next line")) {
		t.Errorf("the next line is gone: %q", lr.pend)
	}
}
