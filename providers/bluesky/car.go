package bluesky

import (
	"bufio"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/fxamacker/cbor/v2"

	"github.com/johnnycube/archivist/internal/provider"
)

const (
	// maxBlock is how long a block may be that is read. A server takes records
	// of up to 1 MiB; the nodes of the tree are smaller.
	maxBlock = 2 << 20
	// maxValues is how many values a block may hold: each takes a byte of it at
	// least, and a hundred or more in memory.
	maxValues = 25_000
	// maxOdd is how many blocks without a CID are reported before the rest of
	// the file counts as something else than blocks.
	maxOdd = 1000
	// maxHeld bounds the memory of the records that wait for their path, and
	// that of the paths that wait for their record. What is beyond is imported
	// without its path. heldCost and pathCost are what each takes besides its
	// text.
	maxHeld  = 64 << 20
	heldCost = 400
	pathCost = 150
	maxKey   = 1024 // bytes of a path; the specification allows fewer
	maxDID   = 2048 // bytes of the name of an account, by the specification
)

// digest is the SHA-256 of a block, by which others name it.
type digest [sha256.Size]byte

// cidPrefix begins the one form of a CID that the protocol allows for records:
// version 1, DAG-CBOR, SHA-256 with 32 bytes.
var cidPrefix = [4]byte{0x01, 0x71, 0x12, 0x20}

func (d digest) String() string {
	return cidText(append(cidPrefix[:], d[:]...))
}

func cidText(cid []byte) string {
	return "b" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(cid))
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

// didForm is how the protocol writes the name of an account.
var didForm = regexp.MustCompile(`^did:[a-z]+:[a-zA-Z0-9._:%-]*[a-zA-Z0-9._-]$`)

// tooManyValues counts the values of a block without reading them. Where it is
// not well formed the count ends; the decoder says so.
func tooManyValues(b []byte) bool {
	for n := 1; len(b) > 0; n++ {
		if n > maxValues {
			return true
		}
		b = b[headLength(b):]
	}
	return false
}

// headLength is how much of b the first value takes, without the values in it;
// all of b if it is not well formed.
func headLength(b []byte) int {
	major, arg, n := b[0]>>5, uint64(b[0]&0x1f), 1
	if arg >= 24 { // the argument follows, in 1, 2, 4 or 8 bytes
		size := 1 << (arg - 24)
		if size > 8 || size > len(b)-1 {
			return len(b)
		}
		arg, n = 0, 1+size
		for _, c := range b[1:n] {
			arg = arg<<8 | uint64(c)
		}
	}
	if major == 2 || major == 3 { // bytes, text
		return n + int(min(arg, uint64(len(b)-n))) //nolint:gosec // not more than len(b)
	}
	return n
}

var decoding = func() cbor.DecMode {
	m, err := cbor.DecOptions{
		DupMapKey:      cbor.DupMapKeyEnforcedAPF,
		IndefLength:    cbor.IndefLengthForbidden,
		NaN:            cbor.NaNDecodeForbidden,
		Inf:            cbor.InfDecodeForbidden,
		BignumTag:      cbor.BignumTagForbidden,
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
	Sum    string          `json:"sum,omitempty"`    // with a reason: the hash of the block
	Member string          `json:"member,omitempty"` // with a reason, but without a block
	Record json.RawMessage `json:"record,omitempty"`
}

// carExtractor reads a repository: a CAR file, which is a header and then
// blocks, each with its hash. A block is a record, a node of the tree that
// gives each record its path, or the commit, which names the account. They come
// in any order, so the records whose path matters wait for it.
type carExtractor struct{}

func (carExtractor) Match(member string) bool {
	return strings.HasSuffix(strings.ToLower(member), ".car") && !strings.HasPrefix(member, "__MACOSX/")
}

func (carExtractor) Extract(member string, r io.Reader, emit func(provider.RawRecord) error) error {
	c := &carReader{r: bufio.NewReader(r), member: member, emitRaw: emit, posts: newWaitingRoom(maxHeld), named: newWaitingRoom(maxHeld / 8)}
	return c.read()
}

type carReader struct {
	r       *bufio.Reader
	member  string
	emitRaw func(provider.RawRecord) error
	did     string

	posts *waitingRoom
	named *waitingRoom // the profile and the lists
	odd   int          // blocks without a CID so far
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
		return c.emit(record{Reason: "not a CAR file of version 1", Member: c.member})
	}
	for {
		var b []byte
		if b, long, err = c.block(); err != nil {
			break
		}
		if err = c.take(b, long); errors.Is(err, errNoLength) {
			break
		} else if err != nil {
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
	return c.emit(record{Reason: "the rest of the file is not made of blocks", Member: c.member})
}

var errNoLength = errors.New("not a block")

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
			if n == 0 { // a block has a CID at least; a file of zeros has none
				return 0, errNoLength
			}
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
		return c.damaged(record{CID: cidOf(d, ok), Reason: fmt.Sprintf("a block of %d bytes, more than is read", long)}, b)
	case !ok && c.odd == maxOdd:
		return errNoLength
	case !ok:
		c.odd++
		return c.damaged(record{Reason: fmt.Sprintf("a block of %d bytes that is no record", len(b)-n)}, b)
	}
	b = b[n:]
	rec := record{CID: d.String()}
	if sha256.Sum256(b) != d {
		rec.Reason = "the block does not have the hash it is said to have"
		return c.damaged(rec, b)
	}
	if tooManyValues(b) {
		rec.Reason = fmt.Sprintf("a block of more than %d values", maxValues)
		return c.damaged(rec, b)
	}
	return c.content(d, rec, b)
}

// content reads a block that is what its CID says.
func (c *carReader) content(d digest, rec record, b []byte) error {
	var v any
	if err := decoding.Unmarshal(b, &v); err != nil {
		rec.Reason = "not readable: " + err.Error()
		return c.damaged(rec, b)
	}
	m, _ := v.(map[string]any)
	if _, typed := m["$type"]; !typed {
		if entries, isNode := m["e"].([]any); isNode {
			if ok, err := c.takeNode(entries); ok || err != nil {
				return err
			}
			rec.Reason = "a part of the index is damaged"
			return c.damaged(rec, b)
		}
		if did, isCommit := m["did"].(string); isCommit && m["sig"] != nil {
			return c.commit(did, rec, b)
		}
	}
	doc, err := json.Marshal(plain(v))
	if err != nil {
		rec.Reason = "not readable: " + err.Error()
		return c.damaged(rec, b)
	}
	kind, _ := m["$type"].(string)
	return c.place(d, kind, doc)
}

// commit takes the name of the account, which each record repeats.
func (c *carReader) commit(did string, rec record, b []byte) error {
	if len(did) > maxDID || !didForm.MatchString(did) {
		rec.Reason = "the commit does not name an account"
		return c.damaged(rec, b)
	}
	c.did = did
	return nil
}

func cidOf(d digest, ok bool) string {
	if !ok {
		return ""
	}
	return d.String()
}

// damaged reports a block that is not read, with its beginning.
func (c *carReader) damaged(rec record, block []byte) error {
	sum := sha256.Sum256(block)
	rec.Sum = hex.EncodeToString(sum[:])
	quote, err := json.Marshal(map[string]any{"$bytes": block[:min(len(block), 200)]})
	if err != nil {
		return err
	}
	rec.Record = quote
	return c.emit(rec)
}

// waitingRoom keeps the records that wait for their path, and the paths that
// wait for their record, each within a limit of memory.
type waitingRoom struct {
	max       int // of heldSize and of pathsSize
	held      map[digest]heldRecord
	heldSize  int
	order     []turn // of held, and of some that no longer are
	turns     int
	paths     map[digest]string
	pathsSize int
}

type heldRecord struct {
	record
	turn int
}

// turn is one time a record came to wait. The same one can come and go often.
type turn struct {
	of digest
	n  int
}

func (w *waitingRoom) waits(t turn) bool {
	rec, held := w.held[t.of]
	return held && rec.turn == t.n
}

func newWaitingRoom(size int) *waitingRoom {
	return &waitingRoom{max: size, held: map[digest]heldRecord{}, paths: map[digest]string{}}
}

// hold keeps the record; false says that there is no room for it.
func (w *waitingRoom) hold(d digest, rec record) bool {
	if _, twice := w.held[d]; twice {
		return true
	}
	size := heldCost + len(rec.Record)
	if w.heldSize+size > w.max {
		return false
	}
	rec.Record = slices.Clip(rec.Record)
	w.turns++
	w.held[d], w.heldSize = heldRecord{rec, w.turns}, w.heldSize+size
	w.order = append(w.order, turn{d, w.turns})
	return true
}

func (w *waitingRoom) release(d digest) (record, bool) {
	rec, waited := w.held[d]
	if !waited {
		return record{}, false
	}
	delete(w.held, d)
	w.heldSize -= heldCost + len(rec.Record)
	if len(w.order) > 1000 && len(w.order) > 2*len(w.held) {
		w.order = slices.DeleteFunc(w.order, func(t turn) bool { return !w.waits(t) })
	}
	return rec.record, true
}

func (w *waitingRoom) keepPath(d digest, path string) {
	if _, known := w.paths[d]; !known && w.pathsSize+pathCost+len(path) <= w.max {
		w.paths[d], w.pathsSize = path, w.pathsSize+pathCost+len(path)
	}
}

func (w *waitingRoom) takePath(d digest) string {
	path, known := w.paths[d]
	if known {
		delete(w.paths, d)
		w.pathsSize -= pathCost + len(path)
	}
	return path
}

// roomFor is where the records of a collection wait that are known by their
// path; nil for the others. A post has a web page. The profile and the lists
// stay the same ones when they change, so their id is their path: they have a
// room of their own, which the posts cannot fill.
func (c *carReader) roomFor(collection string) *waitingRoom {
	switch collection {
	case typePost:
		return c.posts
	case typeList, typeProfile:
		return c.named
	}
	return nil
}

// place hands a record on, or keeps it until its path is known.
func (c *carReader) place(d digest, kind string, doc json.RawMessage) error {
	rec := record{CID: d.String(), DID: c.did, Record: doc}
	room := c.roomFor(kind)
	if room == nil {
		return c.emit(rec)
	}
	if _, known := room.paths[d]; (!known || c.did == "") && room.hold(d, rec) {
		return nil
	}
	if room == c.named { // the path is the id, also of a copy that comes later
		rec.Path = room.paths[d]
	} else {
		rec.Path = room.takePath(d)
	}
	return c.emit(rec)
}

// takeNode reads the paths of a node of the tree. Each says how much of it is
// the same as in the one before. It tells whether all of them make sense.
func (c *carReader) takeNode(entries []any) (ok bool, err error) {
	key := []byte{}
	ok = true
	for _, e := range entries {
		m, _ := e.(map[string]any)
		shared, okP := m["p"].(uint64)
		rest, okK := m["k"].([]byte)
		if !okP || !okK || shared > uint64(len(key)) || shared+uint64(len(rest)) > maxKey {
			return false, nil
		}
		key = append(key[:shared], rest...)
		d, isLink := linkDigest(m["v"])
		if !isLink {
			ok = false
			continue
		}
		collection, _, _ := strings.Cut(string(key), "/")
		if room := c.roomFor(collection); room != nil {
			if err := c.found(room, d, string(key)); err != nil {
				return false, err
			}
		}
	}
	return ok, nil
}

func (c *carReader) found(room *waitingRoom, d digest, path string) error {
	if room == c.named {
		room.keepPath(d, path)
	}
	if c.did != "" {
		if rec, waited := room.release(d); waited {
			rec.DID, rec.Path = c.did, path
			return c.emit(rec)
		}
	}
	room.keepPath(d, path)
	return nil
}

// flush hands on what still waits: at the end no more is known.
func (c *carReader) flush() error {
	for _, room := range []*waitingRoom{c.named, c.posts} {
		for _, t := range room.order {
			if !room.waits(t) {
				continue
			}
			rec := room.held[t.of].record
			delete(room.held, t.of)
			rec.DID, rec.Path = c.did, room.paths[t.of]
			if err := c.emit(rec); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r record) collection() string {
	collection, _, _ := strings.Cut(r.Path, "/")
	return collection
}

func (c *carReader) emit(rec record) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	raw := provider.RawRecord{Kind: "record", Payload: b}
	if rec.Reason == "" { // or a damaged copy would pass for the record
		raw.ContentHash = rec.CID
		if rec.DID != "" && c.roomFor(rec.collection()) == c.named { // two accounts can have the same profile
			raw.ContentHash += " " + rec.DID + "/" + rec.Path
		}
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
		if b, ok := v.Content.([]byte); ok && v.Number == 42 && len(b) > 1 && len(b) <= 128 && b[0] == 0 { // also of a picture
			return map[string]any{"$link": cidText(b[1:])}
		}
		return map[string]any{"$tag": v.Number, "value": plain(v.Content)}
	}
	return v
}
