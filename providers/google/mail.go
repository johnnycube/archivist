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
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"

	"github.com/johnnycube/archivist/internal/bundle"
)

// Gmail exports one mbox file with all messages ("Mail/All mail Including Spam
// and Trash.mbox"), or one per label that was chosen, a message with several
// labels in each. Google Groups has the same files. Anybody can send a message,
// so what is in one is hostile: a message is read as a stream, and everything
// kept of it is bounded. Attachments are listed; they stay in the archive.

const (
	maxMailField = 64 << 10 // bytes of a header field that are read
	maxMailText  = 4 << 20  // bytes of text and HTML of a message that are read
	// maxMailWork is how many bytes are looked at for parts, those of a part
	// in a part once for each. The largest mail Gmail takes has 50 MiB.
	maxMailWork  = 110 << 20
	maxMailRaw   = 64 << 10 // bytes shown of a message with parts that has none
	maxMailParts = 1000
	maxMailDepth = 10
	maxMailList  = 100      // addresses, labels, attachments that are listed
	maxMailValue = 300      // bytes of one of them
	maxMailMeta  = 32 << 10 // bytes of such a list, as it is stored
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
	work  int64 // of maxMailWork
	parts int
}

func readMail(r io.Reader) mailMessage {
	digest := sha256.New()
	br := bufio.NewReaderSize(r, mboxBuffer)
	m := &mailReader{text: maxMailText, work: maxMailWork}
	m.msg.Header, m.msg.Cut = readMailHeader(br, digest)
	body := io.TeeReader(br, &untilLastLine{w: digest})
	// More than an event holds would be cut there (domain.Event.Capped, which
	// counts the event: it is left something to cut).
	m.msg.Text = clip(strings.TrimSpace(m.part(m.msg.Header, body, 0).text), domain.MaxBodyBytes+utf8.UTFMax)
	_, _ = io.Copy(io.Discard, body) // what no part has read is of the digest too; the caller sees the error
	m.msg.ID = hex.EncodeToString(digest.Sum(nil)[:16])
	return m.msg
}

// untilLastLine passes on what is written to it without the empty lines at the
// end: the file has one or none after its last message, and nobody can tell it
// from those of the message.
type untilLastLine struct {
	w    io.Writer
	held int // line ends that are not passed on yet
}

func (u *untilLastLine) Write(p []byte) (int, error) {
	text := bytes.TrimRight(p, "\n")
	if len(text) > 0 {
		for ; u.held > 0; u.held-- {
			if _, err := u.w.Write([]byte{'\n'}); err != nil {
				return 0, err
			}
		}
		if _, err := u.w.Write(text); err != nil {
			return 0, err
		}
	}
	u.held += len(p) - len(text)
	return len(p), nil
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
	name   string // of the field being read, "" for one that is not kept
	value  strings.Builder
	gmail  bool // the field is Gmail's, not the message's
	cut    bool // a field is longer than what is read of it
}

// readMailHeader reads up to the empty line. All that is the sender's goes into
// the digest; what Gmail says of the message can be another in the next export.
func readMailHeader(br *bufio.Reader, digest hash.Hash) (fields map[string]string, cut bool) {
	h := &mailHeader{fields: map[string]string{}, digest: digest}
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
	digest.Write([]byte{'\n'}) // or a field could move into the text
	return cleanHeader(h.fields), h.cut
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
		if _, had := h.fields[name]; ok && !had && contains(mailFields, name) {
			h.name, text = name, rest
		}
	}
	if h.name != "" {
		n := min(len(text), maxMailField-h.value.Len())
		h.value.Write(text[:n])
		h.cut = h.cut || n < len(text)
	}
	if !h.gmail {
		h.digest.Write(line)
	}
}

// end keeps the field that was read.
func (h *mailHeader) end() {
	if h.name != "" {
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
		return m.multipart(kind, boundary, r, depth)
	}
	body := decodeTransfer(h["Content-Transfer-Encoding"], r)
	disposition, dparams := mediaType(h["Content-Disposition"])
	name := firstNonEmpty(dparams["filename"], params["name"])
	if isText(kind, depth == 0) && (depth == 0 || disposition != "attachment" && name == "") {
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

// isText reports whether a part is text to show: also under an old name, and
// under any when it is all there is of the message. One that has parts but does
// not say how to tell them apart is shown as it is.
func isText(kind string, only bool) bool {
	switch kind {
	case "text/plain", "text/html", "text/enriched", "text/richtext":
		return true
	}
	return !strings.Contains(kind, "/") || strings.HasPrefix(kind, "multipart/") || only && strings.HasPrefix(kind, "text/")
}

// workReader ends what is read for parts when the message had its share.
type workReader struct {
	r io.Reader
	m *mailReader
}

func (w workReader) Read(p []byte) (int, error) {
	if w.m.work <= 0 {
		w.m.msg.Cut = true
		return 0, io.EOF
	}
	n, err := w.r.Read(p[:min(int64(len(p)), w.m.work)])
	w.m.work -= int64(n)
	return n, err
}

// multipart reads the parts of a part.
func (m *mailReader) multipart(kind, boundary string, r io.Reader, depth int) partText {
	raw := &prefixWriter{n: maxMailRaw}
	mr := multipart.NewReader(io.TeeReader(workReader{r, m}, raw), boundary)
	var texts []partText
	for first := true; ; first = false {
		p, err := mr.NextRawPart()
		if err != nil {
			// Not errors.Is: it wraps io.EOF when the end is not marked.
			m.msg.Damaged = m.msg.Damaged || err != io.EOF
			if first {
				return partText{text: toUTF8(raw.b), plain: true}
			}
			break
		}
		if m.parts >= maxMailParts {
			m.msg.Cut = true
			break
		}
		if t := m.part(partHeader(p.Header), p, depth+1); strings.TrimSpace(t.text) != "" {
			texts = append(texts, t)
		}
	}
	if kind == "multipart/alternative" {
		return bestText(texts)
	}
	return joinTexts(texts)
}

func partHeader(all textproto.MIMEHeader) map[string]string {
	h := map[string]string{}
	for _, k := range mailFields {
		if v := all.Get(k); v != "" {
			h[k] = clip(v, maxMailField)
		}
	}
	return cleanHeader(h)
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

var paramRe = regexp.MustCompile(`(?i);\s*(boundary|charset|name|filename)\s*=\s*(?:"([^"]*)"|([^;"]+))`)

// mediaType reads a Content-Type or a Content-Disposition. No type is plain
// text; of one that is written wrongly the parameters that matter are looked for.
func mediaType(v string) (kind string, params map[string]string) {
	kind, params, err := mime.ParseMediaType(v)
	if err == nil {
		return kind, params
	}
	kind, _, _ = strings.Cut(v, ";")
	params = map[string]string{}
	for _, m := range paramRe.FindAllStringSubmatch(v, 20) {
		if name := strings.ToLower(m[1]); params[name] == "" {
			params[name] = strings.TrimSpace(m[2] + m[3])
		}
	}
	kind, _, _ = strings.Cut(strings.TrimSpace(kind), " ") // perhaps with a comment
	return firstNonEmpty(strings.ToLower(kind), "text/plain"), params
}

func decodeTransfer(encoding string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(trailingCommentRe.ReplaceAllString(encoding, ""))) {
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
	var e encoding.Encoding
	var name string
	switch label = strings.ToLower(strings.TrimSpace(label)); label {
	case "utf-8", "utf8":
		return strings.ToValidUTF8(string(b), "\ufffd")
	case "", "us-ascii", "ascii":
	case "hz-gb-2312":
		e = simplifiedchinese.HZGB2312
	default:
		e, name = charset.Lookup(label)
	}
	if e == nil || name == "replacement" { // which is for browsers: it hides all of the text
		return toUTF8(b)
	}
	out, err := e.NewDecoder().Bytes(b)
	if err != nil {
		return toUTF8(b)
	}
	return strings.ToValidUTF8(string(out), "\ufffd")
}

// toUTF8 reads text of which nobody says what it is: UTF-8, also when a few
// bytes of it are damaged, or else the encoding most of the mail had before.
func toUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	good, bad := 0, 0
	for rest := b; len(rest) > 0; {
		c, n := utf8.DecodeRune(rest)
		if rest = rest[n:]; c == utf8.RuneError && n == 1 {
			bad++
		} else if n > 1 {
			good++
		}
	}
	if good <= bad {
		if out, err := charmap.Windows1252.NewDecoder().Bytes(b); err == nil {
			return string(out)
		}
	}
	return strings.ToValidUTF8(string(b), "\ufffd")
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
	hiddenHTML = []string{"script", "style", "title", "template"} // not head, which often has no end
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
	case w.hidden != "":
		if end && name == w.hidden {
			w.hidden = ""
		}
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
	metaList(ev, "attachments", boundList(m.Attachments, len(m.Attachments)+m.More))
	if m.Damaged {
		metaAny(ev, "damaged", true)
	}
	if m.Cut {
		metaAny(ev, "cut", true)
	}
	meta(ev, "message_id", clip(h["Message-Id"], maxMailValue))
	meta(ev, "in_reply_to", clip(h["In-Reply-To"], maxMailValue))
	if thread := clip(h["X-Gm-Thrid"], maxMailValue); thread != "" {
		ev.ThreadExternalID = "g.mail:" + thread
	}
	// Not the Message-ID: the sender chooses it, and one who takes that of
	// another message would replace it.
	ev.ExternalID = "g.mail:" + m.ID
	return one(ev), nil
}

// mailTime is when the message says it was written, else when it arrived. The
// name of a time zone counts if the mail standard has it: others are not unique.
func mailTime(m mailMessage) time.Time {
	date := strings.TrimSpace(trailingCommentRe.ReplaceAllString(m.Header["Date"], ""))
	named := ""
	if i := strings.LastIndexByte(date, ' '); i > 0 && strings.Trim(date[i+1:], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
		date, named = date[:i], strings.ToUpper(date[i+1:])
	}
	offset, known := mailZones[named]
	if known {
		date += " " + offset
	} else {
		date += " +0000"
	}
	written, err := mailDate(date)
	if err == nil && known {
		return written
	}
	if t := arrivalTime(m); !t.IsZero() || err != nil {
		return t
	}
	return written
}

func mailDate(s string) (time.Time, error) {
	t, err := mail.ParseDate(strings.TrimSpace(s))
	t = t.UTC()
	if err == nil && (t.Year() < 1 || t.Year() > 9999) {
		err = errors.New("a year that is none")
	}
	return t, err
}

// arrivalTime is the one of the separator, or of the last server.
func arrivalTime(m mailMessage) time.Time {
	if parts := strings.SplitN(m.Separator, " ", 3); len(parts) == 3 {
		for _, layout := range []string{"Mon Jan _2 15:04:05 -0700 2006", time.ANSIC} {
			if t, err := bundle.ParseTime(layout, strings.TrimSpace(parts[2])); err == nil {
				return t.UTC()
			}
		}
	}
	if i := strings.LastIndexByte(m.Header["Received"], ';'); i >= 0 {
		if t, err := mailDate(m.Header["Received"][i+1:]); err == nil {
			return t
		}
	}
	return time.Time{}
}

var (
	trailingCommentRe = regexp.MustCompile(`\s*\([^()]*\)\s*$`)
	// mailZones are those of RFC 5322; "" is a date that ends in a number.
	mailZones = map[string]string{
		"": "", "UT": "+0000", "GMT": "+0000", "UTC": "+0000", "Z": "+0000", "EST": "-0500", "EDT": "-0400",
		"CST": "-0600", "CDT": "-0500", "MST": "-0700", "MDT": "-0600", "PST": "-0800", "PDT": "-0700",
	}
)

var addressParser = mail.AddressParser{WordDecoder: &words}

// mailAddresses reads a list of addresses, and the name of the first. What is
// no list of addresses is shown as it is.
func mailAddresses(v string) (list []string, first string) {
	if v == "" {
		return nil, ""
	}
	addrs, err := addressParser.ParseList(v)
	if err != nil {
		for a := range strings.SplitSeq(decodeWords(v), ",") {
			if a = strings.TrimSpace(a); a != "" {
				list = append(list, a)
			}
		}
		return boundList(list, len(list)), clip(append(list, "")[0], maxMailValue)
	}
	for _, a := range addrs[:min(len(addrs), maxMailList)] {
		name := clip(strings.Join(strings.Fields(decodeWords(a.Name)), " "), maxMailValue)
		if first == "" {
			first = clip(firstNonEmpty(name, a.Address), maxMailValue)
		}
		if name == "" {
			list = append(list, a.Address)
		} else {
			list = append(list, name+" <"+clip(a.Address, maxMailValue)+">")
		}
	}
	return boundList(list, len(addrs)), first
}

// boundList cuts a list, of which there are total in the message, so that all
// lists of an event fit into its metadata: too much of that is no metadata at
// all (domain.Event.Capped), and what a message has is the sender's choice.
func boundList(values []string, total int) []string {
	var out []string
	size := 0
	for _, v := range values {
		v = clip(v, 2*maxMailValue)
		b, err := json.Marshal(v) // up to six bytes for one
		if size += len(b); err != nil || size > maxMailMeta || len(out) == maxMailList {
			break
		}
		out = append(out, v)
	}
	if total > len(out) {
		out = append(out, fmt.Sprintf("and %d more", total-len(out)))
	}
	return out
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
		if l = strings.Trim(l, ` "`); l != "" {
			out = append(out, l)
		}
	}
	return boundList(out, len(out))
}
