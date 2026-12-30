package google

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/johnnycube/archivist/internal/bundle"
)

// iCalendar and vCard files are lines between BEGIN:<name> and END:<name>. A
// calendar is ONE component holding every event, which the library would read
// whole; componentReader hands out its parts one at a time.

// componentReader reads the components of a file, as they are written.
type componentReader struct {
	r *bufio.Reader
	// container is the component whose children are wanted ("VCALENDAR"), or
	// "" when the file is a list of components.
	container string
	// property is called for the container's own lines, unfolded no further
	// than they are in the file.
	property func(line []byte)
	max      int64
}

func newComponentReader(r io.Reader, container string, property func([]byte)) *componentReader {
	limit := int64(bundle.DefaultMaxRecordBytes)
	if l, ok := r.(interface{ MaxRecordBytes() int64 }); ok && l.MaxRecordBytes() > 0 {
		limit = l.MaxRecordBytes()
	}
	return &componentReader{r: bufio.NewReader(r), container: container, property: property, max: limit}
}

// each calls emit with the name and the lines of every component. One the
// file ends in the middle of is handed out as far as it goes.
func (c *componentReader) each(emit func(name string, data []byte) error) error {
	var cur component
	for last := false; !last; {
		var line []byte
		var err error
		if line, last, err = c.line(c.max - int64(cur.data.Len())); err != nil {
			return err
		}
		if cur.name == "" {
			c.outside(&cur, line)
		} else {
			cur.inside(line)
		}
		if cur.name == "" || (!cur.complete && !last) {
			continue
		}
		if err := emit(cur.name, bytes.Clone(cur.data.Bytes())); err != nil {
			return err
		}
		cur = component{}
	}
	return nil
}

// component is the one being read; name is "" between two.
type component struct {
	name     string
	data     bytes.Buffer
	depth    int // components open inside it
	complete bool
}

// outside takes a line between two components: the first of the next one, or
// one of the container's own.
func (c *componentReader) outside(cur *component, line []byte) {
	switch kind, of := delimiter(line); {
	case kind == "BEGIN" && of != c.container:
		cur.name = of
		cur.data.Write(line)
	case kind == "" && c.property != nil:
		c.property(line)
	}
}

func (cur *component) inside(line []byte) {
	cur.data.Write(line)
	switch kind, _ := delimiter(line); {
	case kind == "BEGIN":
		cur.depth++
	case kind == "END" && cur.depth > 0:
		cur.depth--
	case kind == "END":
		cur.complete = true
	}
}

// line reads one line with its end, of at most limit bytes; last is set at the
// end of the file.
func (c *componentReader) line(limit int64) (line []byte, last bool, err error) {
	for {
		part, err := c.r.ReadSlice('\n')
		if int64(len(line)+len(part)) > limit {
			return nil, false, fmt.Errorf("%w (max %d bytes)", bundle.ErrRecordTooLarge, c.max)
		}
		line = append(line, part...)
		switch {
		case err == nil:
			return line, false, nil
		case errors.Is(err, io.EOF):
			return line, true, nil
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, false, err
		}
	}
}

// delimiter reads a BEGIN: or END: line: which of the two, and the component's
// name in upper case; "" for any other line.
func delimiter(line []byte) (kind, name string) {
	if len(line) > 100 { // no component has such a name
		return "", ""
	}
	k, n, ok := strings.Cut(strings.ToUpper(strings.TrimSpace(string(line))), ":")
	n = strings.TrimSpace(n)
	if !ok || n == "" || (k != "BEGIN" && k != "END") {
		return "", ""
	}
	return k, n
}
