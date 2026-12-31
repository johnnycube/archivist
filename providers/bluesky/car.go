package bluesky

import (
	"bufio"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/fxamacker/cbor/v2"

	"github.com/johnnycube/archivist/internal/provider"
)

const (
	// maxBlock is how long a block may be that is read. A server takes records
	// of up to 1 MiB; the nodes of the tree are smaller.
	maxBlock = 2 << 20
	// maxHeld bounds the records that wait for their path, maxPaths the paths
	// that wait for their record. What is beyond is imported without its path.
	maxHeld  = 64 << 20
	maxPaths = 500_000
	maxKey   = 1024 // bytes of a path; the specification allows fewer
)

// digest is the SHA-256 of a block, by which others name it.
type digest [sha256.Size]byte

// cidPrefix begins the one form of a CID that the protocol allows for records:
// version 1, DAG-CBOR, SHA-256 with 32 bytes.
var cidPrefix = [4]byte{0x01, 0x71, 0x12, 0x20}

func (d digest) String() string {
	return "b" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(append(cidPrefix[:], d[:]...)))
}

// parseCID reads a CID at the start of b. ok is false for any other than a
// block of DAG-CBOR: n is then its length, or 0 if it is none.
func parseCID(b []byte) (d digest, n int, ok bool) {
	var field [4]uint64 // version, codec, hash function, length of the hash
	for i := range field {
		v, size := binary.Uvarint(b[n:])
		if size <= 0 {
			return d, 0, false
		}
		field[i], n = v, n+size
	}
	if field[0] != 1 || field[3] > uint64(len(b)-n) {
		return d, 0, false
	}
	n += int(field[3]) //nolint:gosec // not more than len(b)
	if [4]uint64{1, 0x71, 0x12, sha256.Size} != field {
		return d, n, false
	}
	copy(d[:], b[n-sha256.Size:n])
	return d, n, true
}

// linkDigest reads a link of a record: tag 42 with a zero byte and the CID.
func linkDigest(v any) (d digest, ok bool) {
	tag, isTag := v.(cbor.Tag)
	b, isBytes := tag.Content.([]byte)
	if !isTag || !isBytes || tag.Number != 42 || len(b) == 0 || b[0] != 0 {
		return d, false
	}
	d, _, ok = parseCID(b[1:])
	return d, ok
}

var decoding = func() cbor.DecMode {
	m, err := cbor.DecOptions{
		DupMapKey:      cbor.DupMapKeyEnforcedAPF,
		IndefLength:    cbor.IndefLengthForbidden,
		NaN:            cbor.NaNDecodeForbidden,
		Inf:            cbor.InfDecodeForbidden,
		DefaultMapType: reflect.TypeFor[map[string]any](),
	}.DecMode()
	if err != nil {
		panic(err) // the options are constant
	}
	return m
}()

// record is what a block becomes: the payload of a RawRecord.
type record struct {
	CID    string          `json:"cid,omitempty"`
	DID    string          `json:"did,omitempty"`  // the account
	Path   string          `json:"path,omitempty"` // "<collection>/<key>", of some collections (see hasPath)
	Reason string          `json:"reason,omitempty"`
	Record json.RawMessage `json:"record,omitempty"`
}

// carExtractor reads a repository: a CAR file, which is a header and then
// blocks, each with its hash. A block is a record, a node of the tree that
// gives each record its path, or the commit, which names the account. They come
// in any order, so the records whose path matters wait for it.
type carExtractor struct{}

func (carExtractor) Match(member string) bool {
	return strings.HasSuffix(strings.ToLower(member), ".car")
}

func (carExtractor) Extract(_ string, r io.Reader, emit func(provider.RawRecord) error) error {
	c := &carReader{r: bufio.NewReader(r), emitRaw: emit, paths: map[digest]string{}, held: map[digest]record{}}
	return c.read()
}

type carReader struct {
	r       *bufio.Reader
	emitRaw func(provider.RawRecord) error
	did     string
	paths   map[digest]string
	held    map[digest]record
	order   []digest // of held
	size    int      // bytes of held
}

func (c *carReader) read() error {
	header, long, err := c.block()
	if errors.Is(err, io.EOF) {
		return nil // an empty file
	}
	if err != nil && !errors.Is(err, errNoLength) {
		return err
	}
	var h struct {
		Version uint64 `cbor:"version"`
	}
	if err != nil || long > 0 || decoding.Unmarshal(header, &h) != nil || h.Version != 1 {
		return c.emit(record{Reason: "not a CAR file of version 1"})
	}
	for {
		var b []byte
		if b, long, err = c.block(); err != nil {
			break
		}
		if err := c.take(b, long); err != nil {
			return err
		}
	}
	damaged := errors.Is(err, errNoLength)
	if !damaged && !errors.Is(err, io.EOF) {
		return err
	}
	if err := c.flush(); err != nil || !damaged {
		return err
	}
	return c.emit(record{Reason: "the rest of the file is not made of blocks"})
}

var errNoLength = errors.New("no length of a block")

// block reads the next block, with its CID. One that is too long is passed
// over: long is its length then, and b its beginning. The error is io.EOF at
// the end of the file, and only there.
func (c *carReader) block() (b []byte, long uint64, err error) {
	if _, err := c.r.Peek(1); err != nil {
		return nil, 0, err
	}
	n, err := c.length()
	if err != nil {
		return nil, 0, err
	}
	b = make([]byte, min(n, maxBlock))
	if _, err := io.ReadFull(c.r, b); err != nil {
		return nil, 0, inside(err)
	}
	if n <= maxBlock {
		return b, 0, nil
	}
	for left := n - maxBlock; left > 0; {
		part := min(left, 1<<30)
		if _, err := io.CopyN(io.Discard, c.r, int64(part)); err != nil {
			return nil, 0, inside(err)
		}
		left -= part
	}
	return b[:64], n, nil
}

// length reads the varint before a block.
func (c *carReader) length() (uint64, error) {
	var n uint64
	for shift := 0; shift < 63; shift += 7 {
		b, err := c.r.ReadByte()
		if err != nil {
			return 0, inside(err)
		}
		n |= uint64(b&0x7f) << shift
		if b < 0x80 {
			return n, nil
		}
	}
	return 0, errNoLength
}

// inside is the error of a file that ends within a block.
func inside(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// take reads a block.
func (c *carReader) take(b []byte, long uint64) error {
	d, n, ok := parseCID(b)
	switch {
	case long > 0:
		return c.emit(record{CID: cidOf(d, ok), Reason: fmt.Sprintf("a block of %d bytes, more than is read", long)})
	case !ok:
		return c.emit(record{Reason: fmt.Sprintf("a block of %d bytes that is no record", len(b)-n), Record: quote(b)})
	case sha256.Sum256(b[n:]) != d:
		return c.emit(record{CID: d.String(), Reason: "the block does not have the hash it is said to have", Record: quote(b[n:])})
	}
	var v any
	if err := decoding.Unmarshal(b[n:], &v); err != nil {
		return c.emit(record{CID: d.String(), Reason: "not readable: " + err.Error(), Record: quote(b[n:])})
	}
	m, _ := v.(map[string]any)
	if _, typed := m["$type"]; !typed {
		if entries, isNode := m["e"].([]any); isNode {
			return c.takeNode(entries)
		}
		if did, isCommit := m["did"].(string); isCommit && m["sig"] != nil {
			c.did = did
			return nil
		}
	}
	doc, err := json.Marshal(plain(v))
	if err != nil {
		return c.emit(record{CID: d.String(), Reason: "not readable: " + err.Error(), Record: quote(b[n:])})
	}
	kind, _ := m["$type"].(string)
	return c.place(d, kind, doc)
}

func cidOf(d digest, ok bool) string {
	if !ok {
		return ""
	}
	return d.String()
}

// quote shows the beginning of what is no record.
func quote(b []byte) json.RawMessage {
	q, err := json.Marshal(map[string]any{"$bytes": b[:min(len(b), 200)]})
	if err != nil {
		return nil
	}
	return q
}

// hasPath tells the collections whose records are known by their path: they
// have a web page, or, like the profile, stay the same one when they change.
func hasPath(collection string) bool {
	switch collection {
	case typePost, typeList, typeProfile:
		return true
	}
	return false
}

// place hands a record on, or keeps it until its path is known.
func (c *carReader) place(d digest, kind string, doc json.RawMessage) error {
	rec := record{CID: d.String(), DID: c.did, Record: doc}
	if !hasPath(kind) {
		return c.emit(rec)
	}
	path, known := c.paths[d]
	if known && c.did != "" {
		delete(c.paths, d)
		rec.Path = path
		return c.emit(rec)
	}
	if _, twice := c.held[d]; twice {
		return nil
	}
	if c.size+len(doc) > maxHeld {
		rec.Path = path
		return c.emit(rec)
	}
	c.held[d], c.order, c.size = rec, append(c.order, d), c.size+len(doc)
	return nil
}

// takeNode reads the paths of a node of the tree. Each says how much of it is
// the same as in the one before.
func (c *carReader) takeNode(entries []any) error {
	key := []byte{}
	for _, e := range entries {
		m, _ := e.(map[string]any)
		shared, okP := m["p"].(uint64)
		rest, okK := m["k"].([]byte)
		if !okP || !okK || shared > uint64(len(key)) || shared+uint64(len(rest)) > maxKey {
			return c.emit(record{Reason: "a part of the index is damaged"})
		}
		key = append(key[:shared], rest...)
		collection, _, _ := strings.Cut(string(key), "/")
		if d, ok := linkDigest(m["v"]); ok && hasPath(collection) {
			if err := c.found(d, string(key)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *carReader) found(d digest, path string) error {
	if rec, waits := c.held[d]; waits && c.did != "" {
		delete(c.held, d)
		c.size -= len(rec.Record)
		rec.DID, rec.Path = c.did, path
		return c.emit(rec)
	}
	if len(c.paths) < maxPaths {
		c.paths[d] = path
	}
	return nil
}

// flush hands on what still waits: at the end no more is known.
func (c *carReader) flush() error {
	for _, d := range c.order {
		rec, waits := c.held[d]
		if !waits {
			continue
		}
		delete(c.held, d)
		rec.DID, rec.Path = c.did, c.paths[d]
		if err := c.emit(rec); err != nil {
			return err
		}
	}
	return nil
}

func (c *carReader) emit(rec record) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	raw := provider.RawRecord{Kind: "record", Payload: b}
	if rec.Reason == "" { // or a damaged copy would pass for the record
		raw.ContentHash = rec.CID
	}
	return c.emitRaw(raw)
}

// plain gives a value the form in which the protocol writes it as JSON.
func plain(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			v[k] = plain(e)
		}
	case []any:
		for i, e := range v {
			v[i] = plain(e)
		}
	case []byte:
		return map[string]any{"$bytes": base64.StdEncoding.EncodeToString(v)}
	case cbor.Tag:
		if d, ok := linkDigest(v); ok {
			return map[string]any{"$link": d.String()}
		}
		return map[string]any{"$tag": v.Number, "value": plain(v.Content)}
	}
	return v
}
