package google

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/charmap"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

// Gmail exports one mbox file with all messages ("Mail/All mail Including Spam
// and Trash.mbox"), or one per label that was chosen, a message with several
// labels in each. Google Groups has the same files. Anybody can send a message,
// so what is in one is hostile: a message is read as a stream, and everything
// kept of it is bounded. Attachments are listed; they stay in the archive.

const (
	maxMailHeader = 256 << 10 // bytes of a message's header that are read
	maxMailText   = 4 << 20   // bytes of text and HTML of a message that are read
	maxMailParts  = 1000
	maxMailDepth  = 10
	maxMailList   = 100 // addresses, labels, attachments that are listed
	maxMailValue  = 300 // bytes of one of them
)

type mailEx struct{}

// Match takes an mbox file by its name alone: the folder has another one in
// each language, but in Drive it is somebody's own file.
func (mailEx) Match(member string) bool {
	return stem(member, ".mbox") != "" && !productDirIs(member, []string{"drive", "google drive"})
}

func (mailEx) Extract(_ string, r io.Reader, emit func(provider.RawRecord) error) error {
	box := newMailbox(r)
	if err := strayMail(box, emit); err != nil {
		return err
	}
	for {
		if ok, err := box.advance(); err != nil || !ok {
			return err
		}
		msg := readMail(box)
		msg.Separator = clip(box.separator, maxMailValue)
		payload, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		// An error of the file ends the message early; it is not the message's.
		if _, err := io.Copy(io.Discard, box); err != nil {
			return err
		}
		if err := emit(rec("mail", payload)); err != nil {
			return err
		}
	}
}

// strayMail reports what a file has above its first message.
func strayMail(box *mailbox, emit func(provider.RawRecord) error) error {
	head, digest := &prefixWriter{n: maxStrayBytes}, sha256.New()
	n, err := io.Copy(io.MultiWriter(head, digest), box)
	if err != nil || len(bytes.TrimSpace(head.b)) == 0 {
		return err
	}
	stray := bytes.ToValidUTF8(head.b, []byte("\ufffd"))
	if n > maxStrayBytes {
		stray = fmt.Appendf(stray, "\n… (%d bytes, %s)", n, hex.EncodeToString(digest.Sum(nil)[:8]))
	}
	return emit(rec("mail_unread", stray))
}

// prefixWriter keeps the first n bytes written to it.
type prefixWriter struct {
	b []byte
	n int
}

func (w *prefixWriter) Write(p []byte) (int, error) {
	w.b = append(w.b, p[:min(len(p), w.n-len(w.b))]...)
	return len(p), nil
}

// mailMessage is what is kept of a message.
type mailMessage struct {
	ID          string            `json:"id"` // digest of the message
	Separator   string            `json:"separator"`
	Header      map[string]string `json:"header,omitempty"`
	Text        string            `json:"text,omitempty"`
	Attachments []string          `json:"attachments,omitempty"`
	More        int               `json:"more_attachments,omitempty"`
	// Damaged says that a part of the message could not be read to its end.
	Damaged bool `json:"damaged,omitempty"`
	// Cut says that it has more text, or parts, than are read.
	Cut bool `json:"cut,omitempty"`
}

// mailReader reads one message.
type mailReader struct {
	msg   mailMessage
	text  int64 // bytes of text that may still be read
	parts int
}

func readMail(r io.Reader) mailMessage {
	digest := sha256.New()
	br := bufio.NewReaderSize(r, mboxBuffer)
	m := &mailReader{text: maxMailText}
	m.msg.Header = readMailHeader(br, digest)
	body := io.TeeReader(br, digest)
	// More than an event holds would be cut there (domain.Event.Capped, which
	// counts the event: it is left something to cut).
	m.msg.Text = clip(strings.TrimSpace(m.part(m.msg.Header, body, 0).text), domain.MaxBodyBytes+utf8.UTFMax)
	_, _ = io.Copy(io.Discard, body) // what no part has read is of the digest too; the caller sees the error
	m.msg.ID = hex.EncodeToString(digest.Sum(nil)[:16])
	return m.msg
}

// mailFields are the header fields that are kept, the first of each.
var mailFields = []string{
	"From", "To", "Cc", "Bcc", "Subject", "Date", "Received", "Message-Id", "In-Reply-To", "X-Gm-Thrid", "X-Gmail-Labels",
	"Content-Type", "Content-Transfer-Encoding", "Content-Disposition",
}

// mailHeader collects the header of a message.
type mailHeader struct {
	fields map[string]string
	digest hash.Hash
	left   int    // bytes that may still be kept
	name   string // of the field being read, "" for one that is not kept
	value  strings.Builder
	gmail  bool // the field is Gmail's, not the message's
}

// readMailHeader reads up to the empty line. All that is the sender's goes into
// the digest; what Gmail says of the message can be another in the next export.
func readMailHeader(br *bufio.Reader, digest hash.Hash) map[string]string {
	h := &mailHeader{fields: map[string]string{}, digest: digest, left: maxMailHeader}
	start := true // of a line; one longer than the buffer comes in pieces
	for {
		line, err := br.ReadSlice('\n')
		if start && len(bytes.TrimRight(line, "\r\n")) == 0 {
			break // the end of the header, or of the message
		}
		h.add(line, start)
		if start = !errors.Is(err, bufio.ErrBufferFull); start && err != nil {
			break
		}
	}
	h.end()
	return cleanHeader(h.fields)
}

// add takes a line. One that is no field is passed over: old messages and spam
// have some.
func (h *mailHeader) add(line []byte, start bool) {
	text := line
	if start && line[0] != ' ' && line[0] != '\t' {
		h.end()
		field, rest, ok := bytes.Cut(line, []byte(":"))
		name := textproto.CanonicalMIMEHeaderKey(string(field[:min(len(field), 100)]))
		h.gmail = ok && (strings.HasPrefix(name, "X-Gm-") || strings.HasPrefix(name, "X-Gmail-"))
		if ok && contains(mailFields, name) {
			h.name, text = name, rest
		}
	}
	if h.name != "" {
		h.value.Write(text[:min(len(text), h.left)])
	}
	h.left -= min(len(line), h.left)
	if !h.gmail {
		h.digest.Write(line)
	}
}

// end keeps the field that was read, unless there was one of its name.
func (h *mailHeader) end() {
	if _, had := h.fields[h.name]; h.name != "" && !had {
		h.fields[h.name] = strings.TrimSpace(h.value.String())
	}
	h.name = ""
	h.value.Reset()
}

// cleanHeader unfolds the values and makes them valid text.
func cleanHeader(h map[string]string) map[string]string {
	for k, v := range h {
		v = strings.NewReplacer("\r", "", "\n", "").Replace(v)
		h[k] = strings.ReplaceAll(toUTF8([]byte(v)), "\t", " ")
	}
	return h
}

// partText is the text of a part; plain is false when it was made from HTML.
type partText struct {
	text  string
	plain bool
}

func (m *mailReader) part(h map[string]string, r io.Reader, depth int) partText {
	m.parts++
	kind, params := mediaType(h["Content-Type"])
	if boundary := params["boundary"]; strings.HasPrefix(kind, "multipart/") && boundary != "" && depth < maxMailDepth {
		return m.multipart(kind, multipart.NewReader(r, boundary), depth)
	}
	body := decodeTransfer(h["Content-Transfer-Encoding"], r)
	disposition, dparams := mediaType(h["Content-Disposition"])
	name := firstNonEmpty(dparams["filename"], params["name"])
	// A message of one part is shown whatever it says of itself, if it is text.
	if (kind == "text/plain" || kind == "text/html" || strings.HasPrefix(kind, "multipart/")) && (depth == 0 || disposition != "attachment" && name == "") {
		return m.readText(kind, params["charset"], body)
	}
	size, err := io.Copy(io.Discard, body)
	if err != nil {
		m.msg.Damaged = true
	}
	if len(m.msg.Attachments) == maxMailList {
		m.msg.More++
		return partText{}
	}
	m.msg.Attachments = append(m.msg.Attachments,
		fmt.Sprintf("%s (%s, %d bytes)", clip(firstNonEmpty(decodeWords(name), "unnamed"), maxMailValue), clip(kind, 100), size))
	return partText{}
}

// multipart reads the parts of a part.
func (m *mailReader) multipart(kind string, mr *multipart.Reader, depth int) partText {
	var texts []partText
	for {
		p, err := mr.NextRawPart()
		if err != nil {
			m.msg.Damaged = m.msg.Damaged || !errors.Is(err, io.EOF)
			break
		}
		if m.parts >= maxMailParts {
			m.msg.Cut = true
			break
		}
		h := map[string]string{}
		for _, k := range mailFields {
			if v := p.Header.Get(k); v != "" {
				h[k] = clip(v, maxMailHeader)
			}
		}
		if t := m.part(cleanHeader(h), p, depth+1); strings.TrimSpace(t.text) != "" {
			texts = append(texts, t)
		}
	}
	if kind == "multipart/alternative" {
		return bestText(texts)
	}
	return joinTexts(texts)
}

// bestText is the one of several alternatives that is shown: the plain text
// rather than the HTML.
func bestText(texts []partText) partText {
	for _, t := range texts {
		if t.plain {
			return t
		}
	}
	return append(texts, partText{})[0]
}

// joinTexts puts texts one below the other.
func joinTexts(texts []partText) partText {
	all := make([]string, len(texts))
	plain := true
	for i, t := range texts {
		all[i], plain = strings.TrimSpace(t.text), plain && t.plain
	}
	return partText{text: strings.Join(all, "\n\n"), plain: plain}
}

func (m *mailReader) readText(kind, label string, r io.Reader) partText {
	b, err := io.ReadAll(io.LimitReader(r, m.text))
	if err != nil {
		m.msg.Damaged = true
	}
	if m.text -= int64(len(b)); m.text == 0 {
		m.msg.Cut = true
		for i := len(b) - 1; i >= max(len(b)-utf8.UTFMax, 0); i-- { // perhaps inside a character
			if utf8.RuneStart(b[i]) && !utf8.FullRune(b[i:]) {
				b = b[:i]
			}
		}
	}
	text := decodeCharset(label, b)
	if kind == "text/html" {
		return partText{text: htmlText(text)}
	}
	return partText{text: strings.ReplaceAll(text, "\r\n", "\n"), plain: true}
}

var boundaryRe = regexp.MustCompile(`(?i);\s*boundary\s*=\s*(?:"([^"]+)"|([^\s;"]+))`)

// mediaType reads a Content-Type or a Content-Disposition. No type is plain
// text; of one that is written wrongly the type counts, and the boundary.
func mediaType(v string) (kind string, params map[string]string) {
	kind, params, err := mime.ParseMediaType(v)
	if err == nil {
		return kind, params
	}
	kind, _, _ = strings.Cut(v, ";")
	if m := boundaryRe.FindStringSubmatch(v); m != nil {
		params = map[string]string{"boundary": m[1] + m[2]}
	}
	return firstNonEmpty(strings.ToLower(strings.TrimSpace(kind)), "text/plain"), params
}

func decodeTransfer(encoding string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, base64Chars{r})
	case "quoted-printable":
		return quotedprintable.NewReader(bufio.NewReaderSize(r, mboxBuffer)) // it gives up at a line longer than the buffer
	}
	return r
}

// base64Chars passes over what is no base64, as the standard asks for.
type base64Chars struct{ r io.Reader }

func (f base64Chars) Read(p []byte) (int, error) {
	for {
		n, err := f.r.Read(p)
		kept := 0
		for _, c := range p[:n] {
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=' {
				p[kept] = c
				kept++
			}
		}
		if kept > 0 || err != nil || len(p) == 0 {
			return kept, err
		}
	}
}

func decodeCharset(label string, b []byte) string {
	switch label = strings.ToLower(strings.TrimSpace(label)); label {
	case "", "utf-8", "utf8", "us-ascii", "ascii":
		return toUTF8(b)
	}
	e, _ := charset.Lookup(label)
	if e == nil {
		return toUTF8(b)
	}
	out, err := e.NewDecoder().Bytes(b)
	if err != nil {
		return toUTF8(b)
	}
	return strings.ToValidUTF8(string(out), "\ufffd")
}

// toUTF8 reads text of which nobody says what it is: UTF-8, or else the
// encoding most of the mail had before.
func toUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	out, err := charmap.Windows1252.NewDecoder().Bytes(b)
	if err != nil {
		return strings.ToValidUTF8(string(b), "\ufffd")
	}
	return string(out)
}

var words = mime.WordDecoder{CharsetReader: func(label string, r io.Reader) (io.Reader, error) {
	b, err := io.ReadAll(r)
	return strings.NewReader(decodeCharset(label, b)), err
}}

// decodeWords resolves the =?utf-8?q?…?= of a header.
func decodeWords(s string) string {
	if d, err := words.DecodeHeader(s); err == nil {
		s = d
	}
	return strings.Join(strings.Fields(strings.ToValidUTF8(s, "\ufffd")), " ")
}

// Elements whose content is not shown, and those that begin a line of their own.
var (
	hiddenHTML = []string{"head", "script", "style", "title", "template"}
	blockHTML  = []string{"p", "div", "br", "tr", "table", "li", "ul", "ol", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "hr", "section", "article", "header", "footer", "center"}
)

// htmlText is the text of an HTML message, a line for each block. It is text
// for the timeline and the search, never shown as HTML.
func htmlText(s string) string {
	z := html.NewTokenizer(strings.NewReader(s))
	var w htmlWriter
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			w.newLine()
			return strings.TrimSpace(w.out.String())
		}
		if kind == html.TextToken {
			if w.hidden == "" {
				w.line.Write(z.Text())
			}
			continue
		}
		tag, _ := z.TagName() // none of a comment
		w.tag(string(tag), kind == html.EndTagToken)
	}
}

type htmlWriter struct {
	out, line strings.Builder
	hidden    string // the element whose content is passed over
	gap       bool   // the last line may be followed by an empty one
}

func (w *htmlWriter) tag(name string, end bool) {
	switch {
	case w.hidden != "" && (end && name == w.hidden || w.hidden == "head" && name == "body"): // a head that is not closed
		w.hidden = ""
	case w.hidden != "":
	case !end && contains(hiddenHTML, name):
		w.hidden = name
	case contains(blockHTML, name):
		w.newLine()
	case name == "td" || name == "th":
		w.line.WriteByte(' ')
	}
}

func (w *htmlWriter) newLine() {
	l := strings.Join(strings.Fields(w.line.String()), " ")
	w.line.Reset()
	if l != "" || w.gap {
		w.out.WriteString(l + "\n")
	}
	w.gap = l != ""
}

// ---- normalization ----

func normalizeMail(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	var m mailMessage
	if err := json.Unmarshal(raw.Payload, &m); err != nil {
		return nil, err
	}
	if m.ID == "" || len(m.Header) == 0 && m.Text == "" && len(m.Attachments) == 0 {
		return nil, errors.New("a message without content")
	}
	h := m.Header
	ev := base
	ev.Type, ev.Category = "google.mail.message", domain.CategoryMessage
	ev.Title = firstNonEmpty(decodeWords(h["Subject"]), "(no subject)")
	ev.Body = m.Text
	ev.OccurredAt = mailTime(m)
	if ev.OccurredAt.IsZero() {
		meta(ev, "date", clip(h["Date"], maxMailValue))
	}
	ev.Actor = "unknown"
	for field, key := range map[string]string{"From": "from", "To": "to", "Cc": "cc", "Bcc": "bcc"} {
		list, first := mailAddresses(h[field])
		metaList(ev, key, list)
		if field == "From" && first != "" {
			ev.Actor = first
		}
	}
	metaList(ev, "labels", mailLabels(h["X-Gmail-Labels"]))
	metaList(ev, "attachments", m.Attachments)
	if m.More > 0 {
		metaAny(ev, "more_attachments", m.More)
	}
	if m.Damaged {
		metaAny(ev, "damaged", true)
	}
	if m.Cut {
		metaAny(ev, "cut", true)
	}
	meta(ev, "message_id", clip(h["Message-Id"], maxMailValue))
	if thread := clip(h["X-Gm-Thrid"], maxMailValue); thread != "" {
		ev.ThreadExternalID = "g.mail:" + thread
	}
	// Not the Message-ID: the sender chooses it, and one who takes that of
	// another message would replace it.
	ev.ExternalID = "g.mail:" + m.ID
	return one(ev), nil
}

// mailTime is when the message says it was written, else when it arrived.
func mailTime(m mailMessage) time.Time {
	if t, err := mail.ParseDate(m.Header["Date"]); err == nil {
		return t.UTC()
	}
	if _, date, ok := strings.Cut(m.Separator, " "); ok {
		_, date, _ = strings.Cut(date, " ")
		for _, layout := range []string{"Mon Jan _2 15:04:05 -0700 2006", time.ANSIC} {
			if t, err := time.Parse(layout, strings.TrimSpace(date)); err == nil {
				return t.UTC()
			}
		}
	}
	if i := strings.LastIndexByte(m.Header["Received"], ';'); i >= 0 {
		if t, err := mail.ParseDate(strings.TrimSpace(m.Header["Received"][i+1:])); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

var addressParser = mail.AddressParser{WordDecoder: &words}

// mailAddresses reads a list of addresses, and the name of the first. What is
// no list of addresses is shown as it is.
func mailAddresses(v string) (list []string, first string) {
	if v == "" {
		return nil, ""
	}
	addrs, err := addressParser.ParseList(v)
	if err != nil {
		text := clip(decodeWords(v), maxMailValue)
		return []string{text}, text
	}
	for i, a := range addrs {
		if i == maxMailList {
			return append(list, fmt.Sprintf("and %d more", len(addrs)-i)), first
		}
		name := strings.Join(strings.Fields(strings.ToValidUTF8(a.Name, "\ufffd")), " ")
		if i == 0 {
			first = clip(firstNonEmpty(name, a.Address), maxMailValue)
		}
		text := a.Address
		if name != "" {
			text = clip(name, maxMailValue) + " <" + a.Address + ">"
		}
		list = append(list, clip(text, 2*maxMailValue))
	}
	return list, first
}

// mailLabels reads the list Gmail writes; a label with a comma is in quotes.
func mailLabels(v string) []string {
	var out []string
	quoted := false
	for l := range strings.FieldsFuncSeq(decodeWords(v), func(c rune) bool {
		if c == '"' {
			quoted = !quoted
		}
		return c == ',' && !quoted
	}) {
		if l = clip(strings.Trim(l, ` "`), maxMailValue); l != "" && len(out) < maxMailList {
			out = append(out, l)
		}
	}
	return out
}
