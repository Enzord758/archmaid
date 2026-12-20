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
	lr := newLineReader(c, 0)
	for _, want := range []string{"a", "", "bc", "d", "tail"} {
		got, intr, err := lr.next()
		if err != nil || intr || string(got) != want {
			t.Fatalf("next() = %q, %v, %v; want %q", got, intr, err, want)
		}
	}
	if got, _, err := lr.next(); err != io.EOF || got != nil {
		t.Fatalf("at the end: %q, %v", got, err)
	}
	if got, _, err := lr.next(); err != io.EOF || got != nil {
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
	lr := newLineReader(c, 0)
	c.lr = lr
	got, _, err := lr.next()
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

// TestLineReaderInterrupt: the interrupt character ends a line at once and
// is reported as such; what was typed in front of it is dropped, zeroed.
func TestLineReaderInterrupt(t *testing.T) {
	c := &chunks{parts: []string{"half a passw\x03", "y\n\x03"}}
	lr := newLineReader(c, 3)
	c.lr = lr
	if got, intr, err := lr.next(); err != nil || !intr || got != nil {
		t.Fatalf("first: %q, %v, %v; want a Ctrl+C", got, intr, err)
	}
	c.backed = append(c.backed, lr.pend[:cap(lr.pend)], lr.chunk)
	for i, b := range c.backed {
		if bytes.Contains(b, []byte("passw")) {
			t.Errorf("buffer %d still holds the line in front of Ctrl+C: %q", i, b)
		}
	}
	if got, intr, err := lr.next(); err != nil || intr || string(got) != "y" {
		t.Fatalf("second: %q, %v, %v", got, intr, err)
	}
	if _, intr, err := lr.next(); err != nil || !intr {
		t.Fatalf("third: %v, %v; want a Ctrl+C", intr, err)
	}
	// Without an interrupt character, 0x03 is just a byte of the line.
	lr = newLineReader(&chunks{parts: []string{"a\x03b\n"}}, 0)
	if got, intr, _ := lr.next(); intr || string(got) != "a\x03b" {
		t.Errorf("intr 0: %q, %v", got, intr)
	}
}
