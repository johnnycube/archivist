package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// DefaultMaxRecordBytes caps one streamed JSON record (array element, skipped
// token, or a whole document read with ReadJSON). Real export records are a
// few KiB; 64 MiB leaves room for pathological-but-honest ones (a ChatGPT
// conversation with years of turns) while keeping a hostile member from
// making the decoder buffer gigabytes.
const DefaultMaxRecordBytes = 64 << 20

// ErrRecordTooLarge is returned (wrapped) when one JSON record exceeds the
// record byte limit.
var ErrRecordTooLarge = errors.New("json record exceeds the per-record byte limit")

// MaxRecordValues caps how many values one record may hold. The limit in bytes
// is not enough: "{}," is three bytes, and in the struct or the map an
// extractor decodes it into a hundred and more, so a record of 64 MiB (of
// which a ZIP makes some KiB) took gigabytes. A chat that is one record can
// honestly have more: see LongRecords.
const MaxRecordValues = 1_000_000

// ErrTooManyValues is returned (wrapped) when one JSON record holds more than
// MaxRecordValues.
var ErrTooManyValues = errors.New("json record holds too many values")

// maxTokenBytes caps a name or a text that is read as a token: extractors repeat
// it, or collect several, where a record is handed on. The texts people write
// are in records.
const maxTokenBytes = 1 << 20

// LongRecords is r for an extractor whose records hold a whole conversation:
// they may have more than MaxRecordValues. It must not decode a record as a
// whole, but its messages with EachElement and the rest with DecodeRecord.
func LongRecords(r io.Reader) io.Reader {
	l := longRecords{Reader: r}
	if rl, ok := r.(recordLimiter); ok {
		l.max = rl.MaxRecordBytes()
	}
	return l
}

type longRecords struct {
	io.Reader
	max int64
}

func (l longRecords) MaxRecordBytes() int64 { return l.max }

// EachElement hands on the elements of the array under key in a record, each
// within the limits of a record. Like json.Unmarshal it takes the key in upper
// and lower case. The elements are parts of the record, not copies.
func EachElement(record json.RawMessage, key string, fn func(json.RawMessage) error) error {
	list := Member(record, key)
	if len(list) == 0 || list[0] != '[' {
		return nil // null, as the ArrayMark says
	}
	for i := skipSpace(list, 1); i < len(list) && list[i] != ']'; i = skipSpace(list, i) {
		end := valueEnd(list, i)
		el := list[i:end:end]
		if err := CheckRecord(el); err != nil {
			return err
		}
		if err := fn(el); err != nil {
			return err
		}
		if i = skipSpace(list, end); i < len(list) && list[i] == ',' {
			i++
		}
	}
	return nil
}

// Member is the part of a record that is under key, the last if there are more,
// or nil. The record must be valid, as one a decoder has read is.
func Member(record json.RawMessage, key string) (value json.RawMessage) {
	i := skipSpace(record, 0)
	if i >= len(record) || record[i] != '{' {
		return nil
	}
	for i = skipSpace(record, i+1); i < len(record) && record[i] == '"'; i = skipSpace(record, i) {
		end := valueEnd(record, i)
		name := record[i:end]
		i = skipSpace(record, skipSpace(record, end)+1) // the colon
		end = valueEnd(record, i)
		if isName(name, key) {
			value = record[min(i, end):end:end]
		}
		if i = skipSpace(record, end); i < len(record) && record[i] == ',' {
			i++
		}
	}
	return value
}

// isName tells whether the JSON text is key. One that is much longer is not.
func isName(text []byte, key string) bool {
	var s string
	return len(text) <= 6*len(key)+2 && json.Unmarshal(text, &s) == nil && strings.EqualFold(s, key)
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\n' || b[i] == '\r' || b[i] == '\t') {
		i++
	}
	return i
}

// valueEnd is the end of the value that begins at i.
func valueEnd(b []byte, i int) int {
	depth := 0
	for ; i < len(b); i++ {
		switch b[i] {
		case '"':
			i = stringEnd(b, i+1)
		case '[', '{':
			depth++
			continue
		case ']', '}':
			depth--
		case ' ', '\n', '\r', '\t', ',', ':':
			continue
		default:
			for i+1 < len(b) && !bytes.ContainsRune([]byte(" \n\r\t,]}"), rune(b[i+1])) {
				i++
			}
		}
		if depth <= 0 {
			return min(i+1, len(b))
		}
	}
	return len(b)
}

// DecodeRecord is json.Unmarshal within the limit of MaxRecordValues.
func DecodeRecord(record json.RawMessage, v any) error {
	if err := CheckRecord(record); err != nil {
		return err
	}
	return json.Unmarshal(record, v)
}

// CheckRecord is an error if the record holds more than MaxRecordValues.
func CheckRecord(record json.RawMessage) error {
	if tooManyValues(record) {
		return fmt.Errorf("%w (more than %d)", ErrTooManyValues, MaxRecordValues)
	}
	return nil
}

// ArrayMark tells whether there is an array with elements, without keeping them.
type ArrayMark bool

// UnmarshalJSON accepts an array and null.
func (m *ArrayMark) UnmarshalJSON(b []byte) error {
	rest, isArray := bytes.CutPrefix(b, []byte("["))
	if !isArray && string(b) != "null" {
		return errors.New("not an array")
	}
	*m = ArrayMark(isArray && bytes.TrimLeft(rest, " \t\r\n")[0] != ']')
	return nil
}

// MaxTokenDepth caps how deeply the values a RecordDecoder walks token by
// token may nest. Real exports nest a dozen levels; json.Decoder.Token keeps
// one stack entry per open container, so without a cap a member of nothing
// but "[" (a few MB deflated, gigabytes inflated) grows that stack without
// bound — on Go 1.26 nothing else stops it (1.27's decoder stops at 10,000,
// later than this cap, which therefore decides on every Go version).
const MaxTokenDepth = 8_192

// ErrTooDeep is returned (wrapped) when token-by-token decoding nests deeper
// than MaxTokenDepth.
var ErrTooDeep = errors.New("json nests too deeply")

// recordLimiter is implemented by readers that know the record limit of the
// import they belong to (the Importer's member reader), so the package-level
// Stream*/Read* helpers honor Limits.MaxRecordBytes without a signature change.
type recordLimiter interface{ MaxRecordBytes() int64 }

// RecordDecoder is a json.Decoder whose memory use per operation is bounded.
//
// encoding/json buffers a complete value before Decode (or Token, for a long
// string) returns, so a single huge element is held in memory whatever the
// caller does with it. Measuring after the fact (InputOffset deltas) is too
// late: the allocation already happened. Instead the source is wrapped so the
// decoder can never pull more than max bytes past the point where the current
// operation started; the read fails with ErrRecordTooLarge before the buffer
// can grow beyond that window.
//
// Token, More, Decode and UseNumber shadow the embedded decoder's methods (the
// first three move the window forward first); every other json.Decoder method is promoted as is.
// Token also bounds the nesting depth (MaxTokenDepth), and Decode the number of
// values (MaxRecordValues).
type RecordDecoder struct {
	*json.Decoder
	lr        *recordLimitReader
	depth     int // containers opened by Token and not yet closed
	useNumber bool
	long      bool // see LongRecords
}

// NewRecordLimitedDecoder returns a decoder over r that fails with
// ErrRecordTooLarge instead of buffering more than max bytes for one record.
// With max <= 0 the limit is the one r advertises (members handed out by an
// Importer carry Limits.MaxRecordBytes), else DefaultMaxRecordBytes.
func NewRecordLimitedDecoder(r io.Reader, max int64) *RecordDecoder {
	if max <= 0 {
		max = DefaultMaxRecordBytes
		if rl, ok := r.(recordLimiter); ok && rl.MaxRecordBytes() > 0 {
			max = rl.MaxRecordBytes()
		}
	}
	lr := &recordLimitReader{r: r, max: max}
	_, long := r.(longRecords)
	return &RecordDecoder{Decoder: json.NewDecoder(lr), lr: lr, long: long}
}

// mark starts a new window at the decoder's current position. Bytes the
// decoder has read ahead but not consumed stay counted against the window —
// they are part of the upcoming record (or already in memory either way).
func (d *RecordDecoder) mark() { d.lr.start = d.Decoder.InputOffset() }

// Token is json.Decoder.Token, bounded to the record limit, maxTokenBytes and
// MaxTokenDepth.
func (d *RecordDecoder) Token() (json.Token, error) {
	tok, err := d.SkipToken()
	if text, ok := tok.(string); ok && len(text) > maxTokenBytes {
		return nil, fmt.Errorf("%w (%d bytes for a text outside of a record)", ErrRecordTooLarge, maxTokenBytes)
	}
	return tok, err
}

// SkipToken is Token for what is skipped or shown as a short preview: a text may
// be as long as a record.
func (d *RecordDecoder) SkipToken() (json.Token, error) {
	d.mark()
	tok, err := d.Decoder.Token()
	if delim, ok := tok.(json.Delim); ok {
		switch delim {
		case '[', '{':
			if d.depth++; d.depth > MaxTokenDepth {
				return nil, fmt.Errorf("%w (more than %d levels)", ErrTooDeep, MaxTokenDepth)
			}
		case ']', '}':
			d.depth--
		}
	}
	return tok, err
}

// More is json.Decoder.More, bounded to the record limit.
func (d *RecordDecoder) More() bool {
	d.mark()
	return d.Decoder.More()
}

// Decode is json.Decoder.Decode, bounded to the record limit, also as a
// payload that is encoded again, and MaxRecordValues. The values are counted before any is decoded.
func (d *RecordDecoder) Decode(v any) error {
	d.mark()
	raw, asIs := v.(*json.RawMessage)
	if !asIs {
		raw = new(json.RawMessage)
	}
	if err := d.Decoder.Decode(raw); err != nil {
		return err
	}
	if escapedSize(*raw) > d.lr.max {
		return fmt.Errorf("%w (%d bytes, with <, > and & escaped)", ErrRecordTooLarge, d.lr.max)
	}
	if longText(*raw) {
		return fmt.Errorf("%w (%d bytes for one text)", ErrRecordTooLarge, maxRecordText)
	}
	if !d.long {
		if err := CheckRecord(*raw); err != nil {
			return err
		}
	}
	if asIs {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(*raw))
	if d.useNumber {
		dec.UseNumber()
	}
	return dec.Decode(v)
}

// UseNumber is json.Decoder.UseNumber.
func (d *RecordDecoder) UseNumber() {
	d.Decoder.UseNumber()
	d.useNumber = true
}

// escapedSize is how long b is when json.Marshal writes it as part of a payload:
// it makes six bytes of each <, > and & and of two line separators, and three of
// a byte that is no UTF-8.
func escapedSize(b []byte) int64 {
	n := int64(len(b)) + 2*invalidBytes(b)
	for _, c := range []string{"<", ">", "&"} {
		n += 5 * int64(bytes.Count(b, []byte(c)))
	}
	for _, c := range []string{"\u2028", "\u2029"} {
		n += 3 * int64(bytes.Count(b, []byte(c)))
	}
	return n
}

func invalidBytes(b []byte) (n int64) {
	if utf8.Valid(b) {
		return 0
	}
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size == 1 {
			n++
		}
		b = b[size:]
	}
	return n
}

// maxRecordText caps one text or number of a record, as it is written in the file, bytes
// that are no UTF-8 as the three each is decoded to. Events repeat ids, names and
// addresses in several places, each of them a copy; and of the longest text, the
// body, an event keeps 1 MiB.
const maxRecordText = 16 << 20

// longText tells whether a text, a name or a number in a valid JSON value is longer.
func longText(b []byte) bool {
	if len(b) <= maxRecordText/3 { // of bytes that are no UTF-8 three are made
		return false
	}
	from := 0 // of what is no text
	for i := bytes.IndexByte(b, '"'); i >= 0 && i < len(b); {
		if longNumber(b[from:i]) {
			return true
		}
		end := min(stringEnd(b, i+1), len(b))
		if text := b[i+1 : end]; len(text) > maxRecordText/3 && int64(len(text))+2*invalidBytes(text) > maxRecordText {
			return true
		}
		from = min(end+1, len(b))
		next := bytes.IndexByte(b[from:], '"')
		if next < 0 {
			break
		}
		i = from + next
	}
	return longNumber(b[from:])
}

func longNumber(b []byte) bool {
	for len(b) > maxRecordText {
		end := bytes.IndexAny(b, " \t\r\n,:[]{}")
		if end < 0 || end > maxRecordText {
			return true
		}
		b = b[end+1:]
	}
	return false
}

// tooManyValues counts the values of a valid JSON value, itself included: one
// for each comma, and the first one of each container that is not empty.
func tooManyValues(b []byte) bool {
	if len(b) <= MaxRecordValues { // a value takes a byte at least
		return false
	}
	n, opened := 1, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c == ' ' || c == '\n' || c == '\r' || c == '\t' {
			continue
		}
		if c == ',' || opened && c != ']' && c != '}' {
			n++
		}
		opened = c == '[' || c == '{'
		if c == '"' {
			i = stringEnd(b, i+1)
		}
	}
	return n > MaxRecordValues
}

// stringEnd is the position of the quote that ends the string at i.
func stringEnd(b []byte, i int) int {
	for ; i < len(b) && b[i] != '"'; i++ {
		if b[i] == '\\' {
			i++
		}
	}
	return i
}

// recordLimitReader lets its consumer read at most max bytes past start.
type recordLimitReader struct {
	r     io.Reader
	max   int64
	read  int64 // bytes handed to the decoder so far (absolute stream offset)
	start int64 // stream offset where the current record began
}

func (l *recordLimitReader) Read(p []byte) (int, error) {
	room := l.start + l.max - l.read
	if room <= 0 {
		// The decoder only asks for more when what it holds is not yet a
		// complete value, so the record in flight really is over the limit.
		return 0, fmt.Errorf("%w (%d bytes)", ErrRecordTooLarge, l.max)
	}
	if int64(len(p)) > room {
		p = p[:room]
	}
	n, err := l.r.Read(p)
	l.read += int64(n)
	return n, err
}
