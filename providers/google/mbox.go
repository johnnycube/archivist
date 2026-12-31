package google

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"regexp"
)

// An mbox file is one message after another, each below a separator line that
// begins with "From " ("From 1789012345678901234@xxx Mon Sep 01 08:12:44 +0000
// 2026" in Takeout). A line of a message that begins so has a ">" before it.
//
// The file is read here, not by emersion/go-mbox: that reader reports a read
// error once and the end of the file from then on, so a damaged archive could
// pass for a shorter one; it takes any line beginning with "From " for a
// separator, and does not tell what the separator says.

var (
	separatorRe = regexp.MustCompile(`^From \S+ .*\b\d\d:\d\d(:\d\d)?\b.*\b\d{4}\s*$`)
	// takeoutSeparatorRe is what Takeout writes. A file that begins with it
	// has no other. That a message cannot contain one, and so end early and
	// be followed by another its sender made up, rests on the ">" Takeout
	// puts before such a line, as for every reader of the format.
	takeoutSeparatorRe = regexp.MustCompile(`^From \d+@xxx .*\b\d\d:\d\d:\d\d\b.*\b\d{4}\s*$`)
)

const mboxBuffer = 64 << 10

// mailbox hands out the messages of an mbox file one at a time; Read reads the
// current one.
type mailbox struct {
	r *bufio.Reader
	// separator is the line above the current message, "" for what a file has
	// before its first.
	separator string
	form      *regexp.Regexp

	err     error  // of the file; io.EOF at its end
	next    string // the separator the current message ended at
	ended   bool   // the current message
	pending []byte // of the current message, not read yet
	blank   []byte // an empty line; it is the message's only if a line follows
	midLine bool
	// possible says that the line may be a separator: the first of the file,
	// or below an empty one. Takeout's form is one anywhere.
	possible bool
}

func newMailbox(r io.Reader) *mailbox {
	return &mailbox{r: bufio.NewReaderSize(r, mboxBuffer), form: separatorRe, possible: true}
}

// advance goes to the next message, past what is left of the current one. It
// reports false at the end of the file.
func (m *mailbox) advance() (bool, error) {
	if _, err := io.Copy(io.Discard, m); err != nil {
		return false, err
	}
	if m.next == "" {
		return false, nil
	}
	m.separator, m.next, m.ended = m.next, "", false
	return true, nil
}

func (m *mailbox) Read(p []byte) (n int, err error) {
	for n < len(p) {
		if len(m.pending) > 0 {
			c := copy(p[n:], m.pending)
			m.pending, n = m.pending[c:], n+c
			continue
		}
		if m.ended || m.err != nil {
			break
		}
		m.fill()
	}
	switch {
	case n > 0 || len(p) == 0: // the end, or the error, is for the next call
		return n, nil
	case m.ended:
		return 0, io.EOF
	}
	return 0, m.err
}

// readLine reads a line, or a piece of a long one: then whole is false.
func (m *mailbox) readLine() (line []byte, whole bool) {
	line, err := m.r.ReadSlice('\n')
	whole = !errors.Is(err, bufio.ErrBufferFull)
	if err != nil && whole {
		m.err = err
	}
	if m.separator == "" && m.next == "" {
		line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
	}
	if !whole && len(line) > 1 && line[len(line)-1] == '\r' && m.r.UnreadByte() == nil {
		line = line[:len(line)-1] // perhaps half of the line's end: read with the rest
	}
	if whole && len(line) > 0 {
		line = endLine(line)
	}
	return line, whole
}

func (m *mailbox) fill() {
	line, whole := m.readLine()
	start := !m.midLine
	m.midLine = !whole
	if start && len(line) > 0 {
		if (m.possible || m.form == takeoutSeparatorRe) && whole && m.isSeparator(line) {
			m.next, m.ended, m.blank = string(bytes.TrimSpace(line)), true, nil
			return
		}
		m.possible = len(bytes.TrimRight(line, "\r\n")) == 0
		if m.possible {
			m.pending, m.blank = m.blank, bytes.Clone(line)
			return
		}
		line = unquote(line)
	}
	// line is good until the next read, which is when pending is used up.
	if m.pending = line; len(m.blank) > 0 && len(line) > 0 {
		m.pending, m.blank = append(m.blank, line...), nil
	}
}

// unquote takes away the ">" that was put before a line beginning "From ".
func unquote(line []byte) []byte {
	if quoted := bytes.TrimLeft(line, ">"); len(quoted) < len(line) && bytes.HasPrefix(quoted, []byte("From ")) {
		return line[1:]
	}
	return line
}

// endLine ends a line in "\n", whatever the file has: "\r\n", or nothing at its
// end. A message is the same bytes then in every export.
func endLine(line []byte) []byte {
	return append(bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r")), '\n')
}

func (m *mailbox) isSeparator(line []byte) bool {
	if !bytes.HasPrefix(line, []byte("From ")) || !m.form.Match(line) {
		return false
	}
	if m.separator == "" && takeoutSeparatorRe.Match(line) {
		m.form = takeoutSeparatorRe
	}
	return true
}
