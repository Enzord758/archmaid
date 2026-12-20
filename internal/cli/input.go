package cli

import "io"

// lineReader splits the input into lines the way bufio.Reader.ReadBytes
// would, but leaves no copy behind: every byte it has handed out or read is
// zeroed in its own buffers, so a password typed at a prompt exists only in
// the line it returns (which the caller zeroes) until it becomes the
// engine.Secret. bufio keeps the last 4 KiB read in its buffer, and the
// string conversions it invited made two more copies.
//
// intr, when not 0, is the terminal's interrupt character (Ctrl+C), which
// echo.begin makes a line end: next reports it as intr, and drops (zeroed)
// what was typed on the line in front of it.
type lineReader struct {
	r     io.Reader
	intr  byte
	pend  []byte // read, not handed out yet
	chunk []byte // one Read's worth
	err   error  // the input's end (or failure), once pend is used up
}

func newLineReader(r io.Reader, intr byte) *lineReader {
	return &lineReader{r: r, intr: intr, chunk: make([]byte, 256)}
}

// next returns the next line without its "\n" or "\r\n", or intr true
// for a Ctrl+C. At the end of the input it returns the last, unterminated
// line first (if any), then err.
func (l *lineReader) next() (line []byte, intr bool, err error) {
	for {
		for i, c := range l.pend {
			if l.intr != 0 && c == l.intr {
				l.drop(i + 1)
				return nil, true, nil
			}
			if c == '\n' {
				line = trimCR(l.take(i))
				l.drop(1)
				return line, false, nil
			}
		}
		if l.err != nil {
			if len(l.pend) > 0 {
				return trimCR(l.take(len(l.pend))), false, nil
			}
			return nil, false, l.err
		}
		n, err := l.r.Read(l.chunk)
		l.add(l.chunk[:n])
		clear(l.chunk[:n])
		if err != nil {
			l.err = err
		}
	}
}

// take returns a copy of the first n pending bytes and drops them.
func (l *lineReader) take(n int) []byte {
	b := make([]byte, n)
	copy(b, l.pend[:n])
	l.drop(n)
	return b
}

// drop removes the first n pending bytes, zeroing what they leave behind.
func (l *lineReader) drop(n int) {
	rest := copy(l.pend, l.pend[n:])
	clear(l.pend[rest:])
	l.pend = l.pend[:rest]
}

// add appends p to the pending bytes; an outgrown buffer is zeroed.
func (l *lineReader) add(p []byte) {
	if len(l.pend)+len(p) > cap(l.pend) {
		grown := make([]byte, len(l.pend), 2*cap(l.pend)+len(p))
		copy(grown, l.pend)
		clear(l.pend[:cap(l.pend)])
		l.pend = grown
	}
	l.pend = append(l.pend, p...)
}

// trimCR drops one trailing "\r" (a CRLF line end), zeroing it.
func trimCR(b []byte) []byte {
	if n := len(b); n > 0 && b[n-1] == '\r' {
		b[n-1] = 0
		return b[:n-1]
	}
	return b
}
