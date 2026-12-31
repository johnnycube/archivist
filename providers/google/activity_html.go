package google

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"

	"github.com/johnnycube/archivist/internal/provider"
)

// My Activity and the YouTube history as HTML, Takeout's default. The page is
// a list of cells, one for each record:
//
//	<div class="outer-cell …">
//	  <div class="header-cell …"><p>YouTube</p></div>
//	  <div class="content-cell …body-1">Watched <a href="…">title</a><br>
//	    <a href="…">channel</a><br>Jan 2, 2024, 3:04:05 PM CET</div>
//	  <div class="content-cell …text-right"></div>
//	  <div class="content-cell …caption"><b>Products:</b><br> YouTube<br>…</div>
//	</div>
//
// Each becomes the record it is in the JSON flavour. That one is better: here
// the time has no fraction, so the ids differ from those of the JSON, and both
// time and labels are in the language of the account.

const (
	maxCellBytes  = 256 << 10 // of the text of a cell, an answer of Gemini at most
	maxCellLines  = 2000
	maxLineBytes  = 200 // of a line that may be a time, and is read when the cell is full
	maxHTMLToken  = 1 << 20
	largeTag      = 16 << 10
	maxAnswerText = 64 << 10 // of what follows the time, which is metadata
)

type activityHTMLEx struct{}

func (activityHTMLEx) Match(member string) bool { return isActivity(member, ".html") }

func (activityHTMLEx) Extract(member string, r io.Reader, emit func(provider.RawRecord) error) error {
	src := &pageReader{r: r}
	z := newTokenizer(src)
	p := &activityPage{member: member, emit: emit}
	large := false
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return p.end(z.Err())
		}
		large = large || len(z.Raw()) > largeTag
		if err := p.token(tt, z); err != nil {
			return err
		}
		if large && !p.raw && (tt == html.StartTagToken || tt == html.SelfClosingTagToken || tt == html.EndTagToken) {
			// The tokenizer keeps room for as many attributes as the largest tag
			// had, and clears it for each tag that follows.
			src.unread(z.Buffered())
			z, large = newTokenizer(src), false
		}
	}
}

func (p *activityPage) token(tt html.TokenType, z *html.Tokenizer) error {
	switch tt {
	case html.TextToken:
		if !p.code {
			p.text(z.Text())
		}
	case html.StartTagToken, html.SelfClosingTagToken:
		tag, err := p.open(z)
		p.raw, p.code = rawElements[tag], tag == "script" || tag == "style"
		return err
	case html.EndTagToken:
		p.raw, p.code = false, false
		name, _ := z.TagName()
		p.shut(string(name))
	case html.ErrorToken, html.CommentToken, html.DoctypeToken: // nothing of the records
	}
	return nil
}

// pageReader is a reader that takes back what was read last.
type pageReader struct {
	r    io.Reader
	back []byte
	next int // of back
}

func (p *pageReader) Read(b []byte) (int, error) {
	if p.next < len(p.back) {
		n := copy(b, p.back[p.next:])
		p.next += n
		return n, nil
	}
	p.back, p.next = nil, 0
	return p.r.Read(b)
}

// unread takes back b, which are the last bytes that were read.
func (p *pageReader) unread(b []byte) {
	if len(b) <= p.next { // they are still there
		p.next -= len(b)
		return
	}
	p.back, p.next = append(bytes.Clone(b), p.back[p.next:]...), 0
}

func newTokenizer(r io.Reader) *html.Tokenizer {
	z := html.NewTokenizer(r)
	z.SetMaxBuf(maxHTMLToken)
	return z
}

// rawElements hold text up to their end tag, whatever is in it.
var rawElements = map[string]bool{
	"iframe": true, "noembed": true, "noframes": true, "noscript": true, "plaintext": true, "script": true,
	"style": true, "textarea": true, "title": true, "xmp": true,
}

// activityPage collects the cell the tokenizer is in.
type activityPage struct {
	member string
	emit   func(provider.RawRecord) error
	cells  int
	cell   *activityCell
	part   *[]cellLine // where text goes; nil outside of what is read
	raw    bool        // in an element whose end only the tokenizer knows
	code   bool        // in one whose text is none
	pre    bool        // in one where a line break is one
}

// activityCell is a record: the lines of its three parts.
type activityCell struct {
	header, content, caption []cellLine
	size                     int
	cut                      bool
	links                    []string // of lines without text
	over                     []byte   // the line at hand when there is no room for more
	late                     string   // the time in what there was no room for
	lateRank                 int
}

type cellLine struct {
	words []byte
	link  string // the first one
	more  []string
	bold  bool
}

func (l cellLine) String() string { return strings.Join(strings.Fields(string(l.words)), " ") }

// end is the end of the page, or what ended it.
func (p *activityPage) end(err error) error {
	if p.cell != nil && errors.Is(err, html.ErrBufferExceeded) {
		p.cell.cut = true
	}
	if ferr := p.finish(); ferr != nil {
		return ferr
	}
	switch {
	case errors.Is(err, html.ErrBufferExceeded): // of the last record, if one was open, only a part
		return p.unread(fmt.Sprintf("the page after %d records", p.cells))
	case !errors.Is(err, io.EOF):
		return err
	case p.cells == 0:
		return p.unread("a page without records")
	}
	return nil
}

func (p *activityPage) unread(what string) error {
	b, err := json.Marshal(p.member + ": " + what)
	if err != nil {
		return err
	}
	return p.emit(rec("activity_unread", b))
}

func (p *activityPage) open(z *html.Tokenizer) (tag string, err error) {
	name, more := z.TagName()
	tag = string(name)
	var class, href string
	for more {
		var k, v []byte
		switch k, v, more = z.TagAttr(); string(k) {
		case "class":
			class = string(v)
		case "href":
			href = string(v)
		}
	}
	if tag == "div" && strings.Contains(class, "-cell") {
		return tag, p.div(strings.Fields(class))
	}
	switch tag {
	case "a":
		if isWebURL(href) {
			p.link(href)
		}
	case "b":
		if p.inCaption() { // a label
			p.newLine()
			p.line().bold = true
		}
	default:
		p.pre = p.pre || tag == "pre"
		p.breakAt(tag)
	}
	return tag, nil
}

// link keeps the target of a link, whole or not at all.
func (p *activityPage) link(href string) {
	l := p.line()
	if l == nil {
		return
	}
	if p.full() || len(href) > maxCellBytes-p.cell.size {
		p.cell.cut = true
		return
	}
	p.cell.size += len(href)
	if l.link == "" {
		l.link = href
	} else {
		l.more = append(l.more, href)
	}
}

func isWebURL(s string) bool {
	scheme, _, ok := strings.Cut(clip(s, len("https://")), "://")
	return ok && (strings.EqualFold(scheme, "https") || strings.EqualFold(scheme, "http"))
}

// div begins a cell or a part of one.
func (p *activityPage) div(class []string) error {
	has := func(c string) bool { return slices.Contains(class, c) }
	switch {
	case has("outer-cell"):
		if err := p.finish(); err != nil {
			return err
		}
		p.cells++
		p.cell, p.part = &activityCell{}, nil
	case p.cell == nil:
	case has("header-cell"):
		p.part = &p.cell.header
	case has("content-cell") && has("mdl-typography--caption"):
		p.part = &p.cell.caption
	case has("content-cell") && has("mdl-typography--text-right"): // pictures
		p.part = nil
	case has("content-cell"):
		p.part = &p.cell.content
	}
	return nil
}

func (p *activityPage) shut(tag string) {
	p.pre = p.pre && tag != "pre"
	if tag == "b" && p.inCaption() {
		p.newLine()
		return
	}
	p.breakAt(tag)
}

func (p *activityPage) inCaption() bool { return p.part != nil && p.part == &p.cell.caption }

// breakAt begins a new line at the elements that do.
func (p *activityPage) breakAt(tag string) {
	switch tag {
	case "br", "p", "div", "li", "ul", "ol", "tr", "pre", "h1", "h2", "h3", "h4", "h5", "h6":
		p.newLine()
	case "td", "th":
		p.text([]byte(" "))
	}
}

// line is the line text goes to; nil if it is not kept.
func (p *activityPage) line() *cellLine {
	if p.part == nil {
		return nil
	}
	if len(*p.part) == 0 {
		*p.part = append(*p.part, cellLine{})
	}
	return &(*p.part)[len(*p.part)-1]
}

func (p *activityPage) newLine() {
	l := p.line()
	switch {
	case l == nil:
	case p.full():
		p.overLine()
	case len(l.words) == 0 && l.link == "":
		l.bold = false
	default:
		*p.part = append(*p.part, cellLine{})
	}
}

// full tells whether no more lines or bytes are kept.
func (p *activityPage) full() bool {
	return len(*p.part) >= maxCellLines || p.cell.size >= maxCellBytes
}

// overLine ends a line that there is no room for. The time comes after the
// question to an assistant, which can be long: it is not lost with the rest.
func (p *activityPage) overLine() {
	c := p.cell
	if p.part == &c.content {
		c.lateTime()
	}
	c.over = c.over[:0]
}

func (c *activityCell) lateTime() {
	if len(c.over) < minTimeBytes {
		return
	}
	s := (cellLine{words: c.over}).String()
	if rank := timeRank(s); rank > c.lateRank {
		c.late, c.lateRank = s, rank
	}
}

func (p *activityPage) text(b []byte) {
	for p.pre && p.part != nil {
		line, rest, more := bytes.Cut(b, []byte("\n"))
		if !more {
			break
		}
		p.words(line)
		p.newLine()
		b = rest
	}
	p.words(b)
}

func (p *activityPage) words(b []byte) {
	l := p.line()
	switch {
	case l == nil:
	case p.full():
		p.cell.cut = p.cell.cut || len(bytes.TrimSpace(b)) > 0
		p.cell.over = append(p.cell.over, b[:min(len(b), maxLineBytes-min(len(p.cell.over), maxLineBytes))]...)
	default:
		s := strings.ToValidUTF8(string(b), "\uFFFD")
		if len(s) > maxCellBytes-p.cell.size { // this may be the line with the time
			line := append(bytes.Clone(l.words[:min(len(l.words), maxLineBytes)]), s[:min(len(s), maxLineBytes)]...)
			p.cell.over = line[:min(len(line), maxLineBytes)]
		}
		l.words = append(l.words, p.keep(s)...)
	}
}

// keep is s, or as much of it as the cell has room for.
func (p *activityPage) keep(s string) string {
	if room := maxCellBytes - p.cell.size; len(s) > room {
		p.cell.cut, p.cell.size = true, maxCellBytes
		return strings.ToValidUTF8(s[:room], "")
	}
	p.cell.size += len(s)
	return s
}

// finish hands on the cell as the record the JSON flavour has.
func (p *activityPage) finish() error {
	c := p.cell
	p.cell, p.part = nil, nil
	if c == nil {
		return nil
	}
	a := activity{Page: true, Cut: c.cut}
	var header []string
	for _, l := range c.written(c.header) {
		header = append(header, l.String())
	}
	a.Header = clip(strings.Join(header, " "), 1000)
	c.lateTime() // of a page that ends here
	if last := len(c.content) - 1; c.late != "" && last > 0 && strings.HasPrefix(c.late, c.content[last].String()) {
		c.content = c.content[:last] // the beginning of the same
	}
	if c.late != "" {
		c.content = append(c.content, cellLine{words: []byte(c.late)})
	}
	content, caption := c.written(c.content), c.written(c.caption)
	a.Links = c.links
	a.content(content)
	a.caption(caption)
	payload, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return p.emit(rec("activity", payload))
}

// written leaves out the empty lines, but not the link of a picture.
func (c *activityCell) written(lines []cellLine) []cellLine {
	return slices.DeleteFunc(lines, func(l cellLine) bool {
		empty := l.String() == ""
		if empty && l.link != "" {
			c.links = append(append(c.links, l.link), l.more...)
		}
		return empty
	})
}

// content reads the main part: the sentence, what belongs to it, the time, and
// after it, of Gemini, the answer.
func (a *activity) content(lines []cellLine) {
	gemini := productOf(activity{Header: a.Header}, "") == "gemini"
	at := timeLine(lines, gemini)
	after := min(at+1, len(lines))
	if at < len(lines) {
		a.Time = lines[at].String()
		if t, note, ok := localTime(a.Time); ok {
			a.DateNote = dateNote(a.Time)
			a.Time, a.ZoneNote = t.Format(time.RFC3339), note
		}
	}
	if at > 1 && gemini { // all lines are the question
		var question []string
		for _, l := range lines[:at] {
			question = append(question, l.String())
		}
		a.Links = append(a.Links, lines[0].more...)
		a.addLinks(lines[1:at])
		a.Title, a.TitleURL, at = strings.Join(question, "\n"), lines[0].link, 0
	}
	for i, l := range lines[:at] {
		a.Links = append(a.Links, l.more...)
		if i == 0 {
			a.Title, a.TitleURL = l.String(), l.link
			continue
		}
		a.Subtitles = append(a.Subtitles, activitySubtitle{Name: l.String(), URL: l.link})
	}
	var answer []string
	for _, l := range lines[after:] {
		answer = append(answer, l.String())
	}
	a.addLinks(lines[after:])
	text := strings.Join(answer, "\n")
	a.Description = clip(text, maxAnswerText)
	a.Cut = a.Cut || a.Description != text
}

func (a *activity) addLinks(lines []cellLine) {
	for _, l := range lines {
		if l.link != "" {
			a.Links = append(append(a.Links, l.link), l.more...)
		}
	}
}

// timeLine is where the time is, or the end. The first line is the sentence, and
// never the time if there are more. Google writes the time with a zone; a
// question can have one in it, a line of a log, but seldom such a one. It is the
// last line, but of Gemini, where the answer follows: there the first one counts.
func timeLine(lines []cellLine, answers bool) int {
	first := min(1, max(len(lines)-1, 0))
	at, best := len(lines), 1
	for i, l := range lines[first:] {
		if rank := timeRank(l.String()); rank > best || rank == best && (!answers || at == len(lines)) {
			at, best = first+i, rank
		}
	}
	if len(lines) < 2 || at < len(lines) && (best > 1 || !answers) {
		return at
	}
	// In a form that is not known. A time without a zone may be one of the answer.
	if last := len(lines) - 1; !answers && lines[last].link == "" && looksLikeTime(lines[last].String()) {
		return last
	}
	if i := slices.IndexFunc(lines[1:], func(l cellLine) bool { return looksLikeTime(l.String()) }); answers && i >= 0 {
		return min(at, i+1)
	}
	return at
}

// The labels of the last part. A label in another language is told by where it
// is, or what: the products are first, and why Google keeps the record is a
// question.
var captionLabels = map[string]string{
	"products": "products", "produkte": "products", "produits": "products", "productos": "products", "prodotti": "products", "producten": "products", "produtos": "products",
	"details": "details", "détails": "details", "detalles": "details", "dettagli": "details", "detalhes": "details",
	"locations": "locations", "standorte": "locations", "orte": "locations", "lieux": "locations", "ubicaciones": "locations", "località": "locations", "luoghi": "locations", "posizioni": "locations", "locaties": "locations", "locais": "locations", "localizações": "locations",
	"why is this here?": "why", "warum steht das hier?": "why", "warum ist das hier?": "why",
}

func (a *activity) caption(lines []cellLine) {
	var starts []int
	for i, l := range lines {
		if l.bold {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		a.section("details", lines)
	} else {
		a.section("details", lines[:starts[0]])
	}
	for n, start := range starts {
		end := len(lines)
		if n+1 < len(starts) {
			end = starts[n+1]
		}
		kind := captionLabels[strings.TrimRight(strings.ToLower(lines[start].String()), " :")]
		if kind == "" {
			switch {
			case n == 0:
				kind = "products"
			case strings.ContainsAny(lines[start].String(), "?？;؟"):
				kind = "why"
			default:
				kind = "details"
			}
		}
		a.section(kind, lines[start+1:end])
	}
}

func (a *activity) section(kind string, lines []cellLine) {
	for _, l := range lines {
		switch kind {
		case "products":
			a.Products = append(a.Products, l.String())
		case "details":
			a.addLinks([]cellLine{l})
			a.Details = append(a.Details, activityDetail{Name: l.String()})
		case "locations":
			loc := activityLocation{Name: l.String(), URL: l.link}
			a.Links = append(a.Links, l.more...)
			if i := strings.LastIndex(loc.Name, " - "); i > 0 { // "At this general area - From your device"
				loc.Name, loc.Source = loc.Name[:i], loc.Name[i+3:]
			}
			a.LocationInfos = append(a.LocationInfos, loc)
		}
	}
}

// ---- the time, as the languages write it ----

var (
	zoneRe       = regexp.MustCompile(`^(?:[A-Z]{2,5}|(?:GMT|UTC)?[+−-]\d[\d:]*)$`)
	unreadTimeRe = regexp.MustCompile(`^(.{0,60}?)\d{1,2}[:.]\d{2}[:.]\d{2}(?: ?[AaPp]\.? ?[Mm]\.?)?(?: (\S{1,12}))?$`)
	utcOffsetRe  = regexp.MustCompile(`(?:^|[ (])(?:GMT|UTC) ?[+−-]\p{Nd}[\p{Nd}:]*`)
	clockRe      = regexp.MustCompile(`\p{Nd}{1,2}:\p{Nd}{2}:\p{Nd}{2}`)
	numberRe     = regexp.MustCompile(`\p{Nd}+`)
	anyDigitRe   = regexp.MustCompile(`\p{Nd}`)
	yearRe       = regexp.MustCompile(`\d{4}`)
	hoursRe      = regexp.MustCompile(`(\d{1,2}) ?h ?(\d{2}) ?min ?(\d{2}) ?s\b`) // 15 h 04 min 05 s
	// A date, a time with seconds, and a zone: "Jan 2, 2024, 3:04:05 PM CET",
	// "02.01.2024, 15:04:05 MEZ", "2 ene 2024, 15:04:05 CET".
	localTimeRe = regexp.MustCompile(`^(.{6,40}?)[, ]+(\d{1,2})[:.](\d{2})[:.](\d{2})(?: ?([AaPp])\.? ?[Mm]\.?)?(?: (\S{1,12}))?$`)
	spacedRe    = regexp.MustCompile(`((?:GMT|UTC)) ([+−-]\d)`) // GMT +3
	offsetRe    = regexp.MustCompile(`^(?:GMT|UTC)?([+-])(\d{1,2})(?::?(\d{2}))?$`)
)

// monthStems are the beginnings of the names of the months in English, German,
// French, Spanish, Italian, Dutch and Portuguese. No two months share one; of
// two that fit, the longer decides.
var monthStems = map[string]time.Month{
	"jan": 1, "ene": 1, "gen": 1, "feb": 2, "fév": 2, "fev": 2, "mar": 3, "mär": 3, "mrt": 3, "apr": 4, "avr": 4, "abr": 4,
	"may": 5, "mai": 5, "mei": 5, "mag": 5, "jun": 6, "juin": 6, "giu": 6, "jul": 7, "juil": 7, "lug": 7,
	"aug": 8, "aoû": 8, "ago": 8, "sep": 9, "set": 9, "oct": 10, "okt": 10, "out": 10, "ott": 10, "nov": 11,
	"dec": 12, "dez": 12, "déc": 12, "dic": 12,
}

// zoneOffsets are the abbreviations Takeout writes, in minutes east of UTC.
// Of those that mean more than one zone the one with more accounts is taken.
var zoneOffsets = map[string]int{
	"UTC": 0, "GMT": 0, "WET": 0, "Z": 0, "WEZ": 0, "BST": 60, "WEST": 60, "WESZ": 60, "CET": 60, "MEZ": 60, "CEST": 120, "MESZ": 120,
	"EET": 120, "OEZ": 120, "EEST": 180, "OESZ": 180, "SAST": 120, "MSK": 180, "IST": 330, "SGT": 480, "HKT": 480, "AWST": 480,
	"JST": 540, "KST": 540, "ACST": 570, "AEST": 600, "ACDT": 630, "AEDT": 660, "NZST": 720, "NZDT": 780,
	"NST": -210, "NDT": -150, "AST": -240, "ADT": -180, "EST": -300, "EDT": -240, "CST": -360, "CDT": -300, "MST": -420, "MDT": -360,
	"PST": -480, "PDT": -420, "AKST": -540, "AKDT": -480, "HST": -600, "BRT": -180, "ART": -180,
	"TRT": 180, "WAT": 60, "CAT": 120, "EAT": 180, "PKT": 300, "NPT": 345, "ICT": 420, "WIB": 420, "WITA": 480, "WIT": 540, "MYT": 480, "PHT": 480,
	"COT": -300, "PET": -300, "VET": -240, "CLT": -240, "CLST": -180, "UYT": -180,
	// In Canadian French.
	"HNT": -210, "HAT": -150, "HNA": -240, "HAA": -180, "HNE": -300, "HAE": -240, "HNC": -360, "HAC": -300, "HNR": -420, "HAR": -360,
	"HNP": -480, "HAP": -420,
}

// ambiguousZones are India, Ireland and Israel; America and China or Cuba;
// America and Arabia; Britain and Bangladesh; America and the Philippines.
var ambiguousZones = map[string]bool{"IST": true, "CST": true, "CDT": true, "AST": true, "BST": true, "PST": true}

// timeRank is 0 if s is no time, 1 if it is one, and 2 if it ends in a zone as
// Google's do, whether or not the rest can be read.
func timeRank(s string) int {
	if len(s) < minTimeBytes || len(s) > maxLineBytes { // most lines are none, and this is quick
		return 0
	}
	_, _, ok := localTime(s)
	last := s[strings.LastIndexByte(s, ' ')+1:]
	switch {
	case ok && zoneRe.MatchString(last) && !logLevels[last]:
		return 2
	case ok:
		return 1
	}
	if offsetTime(s) {
		return 2
	}
	if zone, isTime := unreadTime(s); isTime {
		if _, known := zoneOffset(zone); known && zone != "" {
			return 2
		}
	}
	return 0
}

// offsetTime tells whether s has a zone like GMT+9 and before or after it all of
// a date and a clock with seconds, six numbers or five and a month, and little
// else: a question can have an appointment in it.
func offsetTime(s string) bool {
	rest := utcOffsetRe.ReplaceAllString(s, " ")
	if rest == s || !looksLikeTime(s) {
		return false
	}
	words := 0
	for _, f := range strings.Fields(rest) {
		if !anyDigitRe.MatchString(f) && strings.ContainsFunc(f, unicode.IsLetter) {
			words++
		}
	}
	switch len(numberRe.FindAllString(rest, -1)) {
	case 6:
		return words <= 2
	case 5:
		return words <= 3 && clockRe.MatchString(rest)
	}
	return false
}

// unreadTime tells whether s is nothing but a time in a language that is not
// read: a few words with a year, a clock with seconds, and a zone.
func unreadTime(s string) (zone string, ok bool) {
	if len(s) < minTimeBytes || len(s) > maxLineBytes/2 {
		return "", false
	}
	m := unreadTimeRe.FindStringSubmatch(s)
	if m == nil || !yearRe.MatchString(m[1]) || len(strings.Fields(m[1])) > 6 {
		return "", false
	}
	return m[2], true
}

// looksLikeTime tells whether a short line has as many digits as a date and a
// clock, in whatever way they are written.
func looksLikeTime(s string) bool {
	digits := 0
	for _, r := range clip(s, maxLineBytes+1) {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	return digits >= 7 && len(s) <= maxLineBytes && len(strings.Fields(s)) <= 10
}

const minTimeBytes = len("1/1/2024 1:01:01")

// logLevels stand after the time in the lines of a log, and look like a zone.
var logLevels = map[string]bool{"TRACE": true, "DEBUG": true, "INFO": true, "WARN": true, "ERROR": true, "FATAL": true, "PANIC": true}

// localTime reads a line that is nothing but a time. zoneNote says why it is
// taken for UTC, if its zone does not say so.
func localTime(s string) (t time.Time, zoneNote string, ok bool) {
	if len(s) < minTimeBytes || len(s) > maxLineBytes {
		return t, "", false
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
	m := localTimeRe.FindStringSubmatch(spacedRe.ReplaceAllString(hoursRe.ReplaceAllString(s, "$1:$2:$3"), "$1$2"))
	if m == nil || m[6] != "" && !zoneRe.MatchString(m[6]) { // a word after the clock can say that it is the afternoon
		return t, "", false
	}
	year, month, day, ok := localDate(m[1])
	if !ok {
		return t, "", false
	}
	hour, minute, second := number(m[2]), number(m[3]), number(m[4])
	switch strings.ToLower(m[5]) {
	case "a":
		hour %= 12
	case "p":
		hour = hour%12 + 12
	}
	if hour > 23 || minute > 59 || second > 59 {
		return t, "", false
	}
	offset, known := zoneOffset(m[6])
	offset += offsetThen(m[6], year, month, day)
	switch {
	case m[6] == "":
		zoneNote = "not given, treated as UTC"
	case !known:
		zoneNote = m[6] + ": not known, treated as UTC"
	case ambiguousZones[strings.ToUpper(m[6])]:
		zoneNote = fmt.Sprintf("%s: more than one zone, treated as UTC%+03d:%02d", m[6], offset/60, max(offset, -offset)%60)
	}
	t = time.Date(year, month, day, hour, minute-offset, second, 0, time.UTC)
	return t, zoneNote, true
}

func number(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

// localDate reads a date of three parts: with the name of the month, or the
// year first, or the day first.
func localDate(s string) (year int, month time.Month, day int, ok bool) {
	var numbers []string
	for _, f := range strings.FieldsFunc(s, betweenDateParts) {
		switch {
		case number(f) >= 0:
			numbers = append(numbers, f)
		case strings.EqualFold(f, "de"), strings.EqualFold(f, "à"): // 2 de mar. de 2024, 2 mars 2024 à 15:04:05
		case month != 0 || monthNamed(f) == 0:
			return 0, 0, 0, false
		default:
			month = monthNamed(f)
		}
	}
	if month == 0 && len(numbers) == 3 {
		month = time.Month(number(numbers[1]))
		numbers = slices.Delete(numbers, 1, 2)
	}
	if month < 1 || month > 12 || len(numbers) != 2 {
		return 0, 0, 0, false
	}
	if len(numbers[0]) == 4 {
		slices.Reverse(numbers)
	}
	day, year = number(numbers[0]), number(numbers[1])
	if len(numbers[1]) != 4 || time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Day() != day {
		return 0, 0, 0, false
	}
	return year, month, day, true
}

func betweenDateParts(r rune) bool {
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) || strings.ContainsRune("年月日", r)
}

func monthNamed(s string) time.Month {
	r := []rune(strings.ToLower(s))
	for _, n := range []int{4, 3} {
		if len(r) >= n {
			if m, ok := monthStems[string(r[:n])]; ok {
				return m
			}
		}
	}
	return 0
}

// offsetThen is by how many minutes the zone was another than today. Of those
// that are read, these two changed while there were records of activity; the
// zones of the others got another name when they did.
func offsetThen(zone string, year int, month time.Month, day int) int {
	at := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	between := func(from, to string) bool {
		s := at.Format(time.DateOnly)
		return from <= s && s < to
	}
	switch {
	case strings.EqualFold(zone, "MSK") && between("2011-03-27", "2014-10-26"):
		return 60
	case strings.EqualFold(zone, "VET") && between("2007-12-09", "2016-05-01"):
		return -30
	}
	return 0
}

var numericDateRe = regexp.MustCompile(`^(\d{1,2})[/-](\d{1,2})[/-]\d{4}\b`)

// dateNote tells of a date that has two meanings: 2/3/2024 is read as the 2nd of
// March, but there are countries that write the month first.
func dateNote(s string) string {
	m := numericDateRe.FindStringSubmatch(s)
	if m == nil || number(m[1]) > 12 || number(m[2]) > 12 || number(m[1]) == number(m[2]) {
		return ""
	}
	return m[0] + ": read as day/month/year"
}

func zoneOffset(s string) (minutes int, ok bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\u2212", "-")
	if minutes, ok = zoneOffsets[strings.ToUpper(s)]; ok {
		return minutes, true
	}
	m := offsetRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	minutes = number(m[2]) * 60
	if m[3] != "" {
		minutes += number(m[3])
	}
	if m[1] == "-" {
		minutes = -minutes
	}
	if minutes < -14*60 || minutes > 14*60 {
		return 0, false
	}
	return minutes, true
}
