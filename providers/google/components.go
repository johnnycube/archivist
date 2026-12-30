package google

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// iCalendar (RFC 5545) and vCard (RFC 2426) files are made of the same lines,
// `NAME;PARAM=value:VALUE`, folded by a line break and a space, and of
// components between BEGIN:<name> and END:<name>. The libraries for them read a
// file, or an entry, whole; they are quadratic in the length of a parameter,
// keep every line several times over and cut a text at an unescaped comma. What
// is needed of the format is little, so it is read here, in linear time.

const (
	// maxComponentBytes bounds an entry. An appointment with hundreds of
	// guests has some 100 KiB; pictures are links.
	maxComponentBytes = 1 << 20
	// maxStrayBytes is how much is shown of what cannot be read.
	maxStrayBytes = 4 << 10
)

// component is an entry of a file: its lines unfolded, each ending in "\n",
// with BEGIN and END.
type component struct {
	name string // upper case
	data []byte
	// whole is false when the END is missing or the entry is over the limit;
	// data is the beginning then.
	whole bool
}

// componentReader hands out the components of a file one at a time.
type componentReader struct {
	r   *bufio.Reader
	max int
	// container is the component whose children are wanted ("VCALENDAR"), or
	// "" when the file is a list of components.
	container string
	// property is called for the container's own lines, its BEGIN first. It
	// reports whether the line needs no further mention.
	property func(line []byte) bool

	buf    []byte // the current line
	cur    *component
	inside bool // the container
	// head is the beginning of all that is outside of components, stray of
	// the lines among it that belong to nothing.
	head, stray []byte
}

func newComponentReader(r io.Reader, container string, property func([]byte) bool) *componentReader {
	limit := int64(maxComponentBytes)
	if l, ok := r.(interface{ MaxRecordBytes() int64 }); ok && l.MaxRecordBytes() > 0 {
		limit = min(limit, l.MaxRecordBytes())
	}
	return &componentReader{r: bufio.NewReader(r), max: int(limit), container: container, property: property}
}

// each calls emit with every component, and returns the beginning of what is
// outside of them: nil when all of it belongs there.
func (c *componentReader) each(emit func(component) error) (stray []byte, err error) {
	if bom, err := c.r.Peek(3); err == nil && string(bom) == "\ufeff" {
		_, _ = c.r.Discard(3) // just peeked
	}
	for {
		line, cut, err := c.line()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if err := c.take(line, cut, emit); err != nil {
			return nil, err
		}
	}
	if err := c.finish(false, emit); err != nil {
		return nil, err
	}
	return c.stray, nil
}

// take adds a line to the component it belongs to.
func (c *componentReader) take(line []byte, cut bool, emit func(component) error) error {
	kind, name := delimiter(line)
	if c.cur != nil {
		switch {
		case kind == "END" && name == c.cur.name:
			c.add(line, cut)
			return c.finish(true, emit)
		case name != "" && (name == c.cur.name || name == c.container):
			// The next one begins, or the file ends: this one has no END.
			if err := c.finish(false, emit); err != nil {
				return err
			}
		default:
			c.add(line, cut)
			return nil
		}
	}
	switch {
	case name != "" && name == c.container:
		if c.inside = kind == "BEGIN"; c.inside && c.property != nil {
			c.property(line)
		}
	case kind == "BEGIN":
		c.cur = &component{name: name, whole: true}
		c.add(line, cut)
	default:
		c.outside(line)
	}
	return nil
}

func (c *componentReader) add(line []byte, cut bool) {
	room := c.max - len(c.cur.data)
	if cut || len(line)+1 > room {
		c.cur.whole = false
		line = line[:max(0, min(len(line), room-1))]
	}
	if c.cur.whole || len(line) > 0 {
		c.cur.data = append(append(c.cur.data, line...), '\n')
	}
}

func (c *componentReader) finish(ended bool, emit func(component) error) error {
	if c.cur == nil {
		return nil
	}
	cur := *c.cur
	c.cur = nil
	cur.whole = cur.whole && ended
	return emit(cur)
}

func (c *componentReader) outside(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	c.head = appendLine(c.head, line)
	if !c.inside || c.property == nil || !c.property(line) {
		c.stray = appendLine(c.stray, line)
	}
}

func appendLine(to, line []byte) []byte {
	if room := maxStrayBytes - len(to); room > 0 {
		to = append(append(to, line[:min(len(line), room)]...), '\n')
	}
	return to
}

// line reads one unfolded line without its end, valid until the next call. cut
// is set when it was longer than the limit; err is io.EOF after the last one.
func (c *componentReader) line() (line []byte, cut bool, err error) {
	if _, err := c.r.Peek(1); err != nil {
		return nil, false, err
	}
	c.buf = c.buf[:0]
	for folded := true; folded; {
		if cut, err = c.piece(cut); err != nil {
			return nil, false, err
		}
		next, _ := c.r.Peek(1) // the next call reports the error
		if folded = len(next) == 1 && (next[0] == ' ' || next[0] == '\t'); folded {
			_, _ = c.r.Discard(1) // just peeked
		}
	}
	return c.buf, cut, nil
}

// piece adds what is left of a line of the file to buf, up to the limit.
func (c *componentReader) piece(cut bool) (bool, error) {
	for {
		part, err := c.r.ReadSlice('\n')
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) && !errors.Is(err, io.EOF) {
			return cut, err
		}
		part = bytes.TrimSuffix(part, []byte("\n"))
		if room := c.max - len(c.buf); len(part) > room {
			part, cut = part[:room], true
		}
		c.buf = append(c.buf, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			c.buf = bytes.TrimSuffix(c.buf, []byte("\r"))
			return cut, nil
		}
	}
}

// delimiter reads a BEGIN: or END: line: which of the two, and the component's
// name in upper case; "" for any other line.
func delimiter(line []byte) (kind, name string) {
	if len(line) > 100 { // no component has such a name
		return "", ""
	}
	kind, name, _ = strings.Cut(strings.ToUpper(strings.TrimRight(string(line), " \t")), ":")
	if (kind != "BEGIN" && kind != "END") || name == "" || strings.Trim(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-") != "" {
		return "", ""
	}
	return kind, name
}

// property is a line of a component. Its value is as written, see textValue.
type property struct{ group, params, value string }

type properties map[string][]property

// parseComponent reads the lines of a component. Those of components in it (an
// alarm) are not its own.
func parseComponent(data string) (properties, error) {
	props := properties{}
	first, in := true, "" // the component inside that is being skipped
	for line := range strings.Lines(data) {
		line = strings.TrimSuffix(line, "\n")
		kind, name := delimiter([]byte(line))
		switch {
		case first:
			first = false
		case in != "":
			if kind == "END" && name == in {
				in = ""
			}
		case kind == "BEGIN":
			in = name
		case kind == "":
			if name, p, ok := parseProperty(line); ok {
				props[name] = append(props[name], p)
			}
		}
	}
	if in != "" {
		return nil, errors.New("an entry with an unfinished part: " + in)
	}
	return props, nil
}

// parseProperty splits a line at the first colon that is not in quotes. A
// vCard's group is what "item1.EMAIL" begins with.
func parseProperty(line string) (name string, p property, ok bool) {
	colon, quoted := -1, false
	for i := 0; i < len(line) && colon < 0; i++ {
		switch {
		case line[i] == '"':
			quoted = !quoted
		case line[i] == ':' && !quoted:
			colon = i
		}
	}
	if colon < 0 { // a quote that does not end is none
		colon = strings.IndexByte(line, ':')
	}
	if colon < 0 {
		return "", property{}, false
	}
	name, params, _ := strings.Cut(line[:colon], ";")
	dot := strings.LastIndexByte(name, '.')
	group := name[:max(dot, 0)]
	name = strings.ToUpper(name[dot+1:])
	return name, property{group: group, params: params, value: line[colon+1:]}, name != ""
}

// param is the first value of a parameter, without its quotes.
func (p property) param(name string) string {
	if v := p.all(name); len(v) > 0 {
		return v[0]
	}
	return ""
}

// all are the values of the parameters of the name.
func (p property) all(name string) []string {
	var out []string
	rest := p.params
	for rest != "" {
		end, quoted := len(rest), false
		for i := 0; i < len(rest) && end == len(rest); i++ {
			switch {
			case rest[i] == '"':
				quoted = !quoted
			case rest[i] == ';' && !quoted:
				end = i
			}
		}
		k, v, _ := strings.Cut(rest[:end], "=")
		if strings.EqualFold(k, name) {
			out = append(out, strings.Trim(v, `"`))
		}
		rest = rest[min(end+1, len(rest)):]
	}
	return out
}

// first is the first property of the name that has a value.
func (ps properties) first(name string) property {
	for _, p := range ps[name] {
		if strings.TrimSpace(p.value) != "" {
			return p
		}
	}
	return property{}
}

func (ps properties) raw(name string) string { return strings.TrimSpace(ps.first(name).value) }

func (ps properties) text(name string) string {
	return strings.TrimSpace(textValue(ps.first(name).value))
}

// texts are the values of all properties of the name, each once.
func (ps properties) texts(name string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range ps[name] {
		if v := strings.TrimSpace(textValue(p.value)); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

var textEscapes = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";", `\:`, ":")

// textValue resolves the escapes of a text.
func textValue(s string) string { return textEscapes.Replace(s) }

// textParts splits a value at the separators that are not escaped, and
// resolves the escapes.
func textParts(s string, sep byte) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case sep:
			out = append(out, strings.TrimSpace(textValue(s[start:i])))
			start = i + 1
		}
	}
	return append(out, strings.TrimSpace(textValue(s[start:])))
}

// productDirIs reports whether the member lies in one of the product folders:
// the one below "Takeout", or the first when there is no such folder.
func productDirIs(member string, names []string) bool {
	dirs := strings.Split(strings.ToLower(member), "/")
	dirs = dirs[:len(dirs)-1]
	for i, d := range dirs {
		if d == "takeout" {
			dirs = dirs[i+1:]
			break
		}
	}
	return len(dirs) > 0 && contains(names, dirs[0])
}

// clip cuts a text after n bytes, between two characters.
func clip(s string, n int) string { return strings.ToValidUTF8(s[:min(len(s), n)], "") }

// unreadComponent is the record of something that is no readable entry: its
// beginning, and when that is not all of it how much there was.
func unreadComponent(data []byte) []byte {
	if len(data) <= maxStrayBytes {
		return bytes.ToValidUTF8(data, []byte("\ufffd"))
	}
	head := bytes.ToValidUTF8(data[:maxStrayBytes], []byte("\ufffd"))
	return fmt.Appendf(head, "\n… (%d bytes, %s)", len(data), short(string(data)))
}
