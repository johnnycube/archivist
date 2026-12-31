package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

func TestImportMail(t *testing.T) {
	events, cov := importFixture(t, "en")
	if n := cov.PerType["google.mail.message"]; n != 3 {
		t.Errorf("%d messages, want 3: the one that is in two files once", n)
	}
	a := byTitle(events, "google.mail.message", "Packing list 🎒")
	if a == nil || !a.OccurredAt.Equal(time.Date(2024, 3, 4, 9, 15, 0, 0, time.UTC)) || a.Actor != "Jörg Example" ||
		a.Body != "Tent, stove, and the grüne bag.\n\nFrom the hut it is two hours." || a.ThreadExternalID != "g.mail:1790000000000000001" {
		t.Fatalf("message = %+v", a)
	}
	for key, want := range map[string]string{
		"from": "[Jörg Example <joerg@example.net>]", "to": "[Jane Doe <jane@example.com> Example, Bob <bob@example.com>]", "cc": "[eve@example.com]",
		"attachments": "[map.pdf (application/pdf, 18 bytes)]", "message_id": "<trip-1@example.net>", "damaged": "<nil>", "cut": "<nil>",
	} {
		if got := fmt.Sprint(a.Metadata[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	if got := fmt.Sprintf("%q", a.Metadata["labels"]); got != `["Inbox" "Important" "Trips, 2024"]` {
		t.Errorf("labels = %s", got)
	}
	if r := byTitle(events, "google.mail.message", "Re: Packing list"); r == nil || r.ThreadExternalID != a.ThreadExternalID || r.ExternalID == a.ExternalID {
		t.Errorf("answer = %+v", r)
	}
	// Only HTML, and no date but the one it arrived at.
	s := byTitle(events, "google.mail.message", "Spring sale")
	if s == nil || s.Body != "Tents 20 % off\n\nGrüße,\nyour shop" || !s.OccurredAt.Equal(time.Date(2024, 3, 5, 7, 30, 0, 0, time.UTC)) {
		t.Errorf("HTML message = %+v", s)
	}
	events, _ = importFixture(t, "de")
	g := byTitle(events, "google.mail.message", "Grüße")
	if g == nil || g.Actor != "Käthe Müller" || g.Body != "Bis morgen, Käthe" || fmt.Sprint(g.Metadata["labels"]) != "[Posteingang Geöffnet]" {
		t.Errorf("German message = %+v", g)
	}
}

const sep = "From 1790000000000000001@xxx Mon Mar 04 09:15:00 +0000 2024\n"

// readMbox runs a file through the extractor and Normalize.
func readMbox(t *testing.T, r io.Reader) ([]domain.Event, error) {
	t.Helper()
	var out []domain.Event
	err := mailEx{}.Extract("Takeout/Mail/x.mbox", r, func(raw provider.RawRecord) error {
		evs, err := New().Normalize(context.Background(), raw)
		out = append(out, evs...)
		return err
	})
	return out, err
}

func oneMail(t *testing.T, message string) domain.Event {
	t.Helper()
	evs, err := readMbox(t, strings.NewReader(sep+message))
	if err != nil || len(evs) != 1 {
		t.Fatalf("%d events, %v; want one", len(evs), err)
	}
	return evs[0]
}

func TestMailFromTheWild(t *testing.T) {
	multi := func(rest string) string { return "Subject: x\nContent-Type: multipart/mixed; boundary=b\n\n" + rest }
	for name, c := range map[string]struct {
		message, title, body, meta string
	}{
		"no type":                {"Subject: x\n\nhi\n", "x", "hi", ""},
		"windows line ends":      {"Subject: x\r\n\r\na\r\nb\r\n", "x", "a\nb", ""},
		"no subject":             {"From: a@x.example\n\nhi\n", "(no subject)", "hi", ""},
		"only a header":          {"Subject: x\n", "x", "", ""},
		"a line that is none":    {"Subject: x\nthis is no field\nTo: a@x.example\n\nhi\n", "x", "hi", "to:[a@x.example]"},
		"latin-1, not declared":  {"Subject: Caf\xe9\n\nCaf\xe9\n", "Café", "Café", ""},
		"unknown charset":        {"Subject: x\nContent-Type: text/plain; charset=bogus\n\nhi\n", "x", "hi", ""},
		"folded subject":         {"Subject: a\n b\n\tc\n\nhi\n", "a b c", "hi", ""},
		"no address":             {"Subject: x\nTo: undisclosed-recipients:;\nFrom: nobody\n\nhi\n", "x", "hi", "from:[nobody]"},
		"wrong parameter":        {"Subject: x\nContent-Type: multipart/mixed; name=a b; boundary=\"b\"\n\n--b\n\nhi\n--b--\n", "x", "hi", ""},
		"no boundary":            {"Subject: x\nContent-Type: multipart/mixed\n\nhi\n", "x", "hi", ""},
		"cut off":                {multi("--b\n\nhi\n"), "x", "hi", "damaged:true"},
		"base64 with junk":       {"Subject: x\nContent-Transfer-Encoding: base64\n\naGk!-\ngdGhlcmU=\n", "x", "hi there", ""},
		"damaged base64":         {"Subject: x\nContent-Transfer-Encoding: base64\n\naGkgdGhl=cmU\n", "x", "hi the", "damaged:true"},
		"two texts":              {multi("--b\n\none\n--b\nContent-Type: text/html\n\n<p>two\n--b--\n"), "x", "one\n\ntwo", ""},
		"a text file":            {multi("--b\n\none\n--b\nContent-Disposition: attachment; filename*=UTF-8''%C3%A4.txt\n\ntwo\n--b--\n"), "x", "one", "attachments:[ä.txt (text/plain, 3 bytes)]"},
		"a forwarded message":    {multi("--b\nContent-Type: message/rfc822\n\nSubject: y\n\nz\n--b--\n"), "x", "", "attachments:[unnamed (message/rfc822, 13 bytes)]"},
		"parts that are none":    {multi("--c\n\nhi\n--c--\n"), "x", "--c\n\nhi\n--c--", "damaged:true"},
		"UTF-8 with a bad byte":  {"Subject: Gr\u00fc\u00dfe \xff\nContent-Type: text/plain; charset=utf-8\n\nK\u00f6ln \xff\n", "Gr\u00fc\u00dfe \ufffd", "K\u00f6ln \ufffd", ""},
		"a charset of no use":    {"Subject: x\nContent-Type: text/plain; charset=iso-2022-kr\n\nhi\n", "x", "hi", ""},
		"old Chinese mail":       {"Subject: x\nContent-Type: text/plain; charset=hz-gb-2312\n\n~{VPND~}\n", "x", "\u4e2d\u6587", ""},
		"an old type":            {"Subject: x\nContent-Type: text\n\nhi\n", "x", "hi", ""},
		"only a calendar":        {"Subject: x\nContent-Type: text/calendar\n\nhi\n", "x", "hi", ""},
		"name without quotes":    {multi("--b\nContent-Disposition: attachment; filename=my file.pdf\n\nx\n--b--\n"), "x", "", "attachments:[my file.pdf (text/plain, 1 bytes)]"},
		"charset, then a mess":   {"Subject: x\nContent-Type: text/plain; charset=koi8-r; foo\n\n\xf0\xd2\xc9\n", "x", "\u041f\u0440\u0438", ""},
		"quoted encoded name":    {"From: \"=?utf-8?Q?J=C3=B6rg?= =?utf-8?B?IEJhaHI=?=\" <a@x.example>\nSubject: x\n\nhi\n", "x", "hi", "from:[J\u00f6rg Bahr <a@x.example>]"},
		"commented encoding":     {"Subject: x\nContent-Transfer-Encoding: base64 (MIME)\n\naGk=\n", "x", "hi", ""},
		"an answer":              {"Subject: x\nIn-Reply-To: <1@x.example>\n\nhi\n", "x", "hi", "in_reply_to:<1@x.example>"},
		"a type and a comment":   {"Subject: x\nContent-Type: text/html (html); charset=utf-8\n\n<b>hi</b>\n", "x", "hi", ""},
		"a long unknown field":   {"X-J: " + strings.Repeat("x", 300_000) + "\nSubject: x\n\nhi\n", "x", "hi", ""},
		"a long field":           {"To: " + strings.Repeat("a@x.example,", 10_000) + "\nSubject: x\n\nhi\n", "x", "hi", "cut:true"},
		"one bad address":        {"Subject: x\nTo: A <a@x.example>, b at x, " + strings.Repeat("c@x.example, ", 40) + "d@x.example\n\nhi\n", "x", "hi", "c@x.example d@x.example]"},
		"HTML with no end":       {"Subject: x\nContent-Type: text/html\n\n<html><head><title>t</title><div>hi</div></html>", "x", "hi", ""},
		"HTML with an open head": {"Subject: x\nContent-Type: text/html\n\n<head><meta x><body>a<div>b</div>c", "x", "a\nb\nc", ""},
	} {
		t.Run(name, func(t *testing.T) {
			ev := oneMail(t, c.message)
			if ev.Type != "google.mail.message" || ev.Title != c.title || ev.Body != c.body {
				t.Errorf("%s %q: %q; want %q: %q", ev.Type, ev.Title, ev.Body, c.title, c.body)
			}
			if got := fmt.Sprint(ev.Metadata); !strings.Contains(got, c.meta) || strings.Contains(got, "damaged") != strings.Contains(c.meta, "damaged") {
				t.Errorf("metadata = %s; want %s", got, c.meta)
			}
		})
	}
}

// What a sender writes into a message does not become another one, and does
// not take the place of one.
func TestMailCannotForgeAnother(t *testing.T) {
	inside := "Subject: x\nMessage-ID: <1@x.example>\n\nhi\n\nFrom me Mon Mar 04 09:15:00 2024\nSubject: forged\n\nFrom here on\n>From there\n>>From far\n"
	if ev := oneMail(t, inside); ev.Body != "hi\n\nFrom me Mon Mar 04 09:15:00 2024\nSubject: forged\n\nFrom here on\nFrom there\n>From far" {
		t.Errorf("body = %q", ev.Body)
	}
	// In the form of Takeout, which puts a ">" before it.
	if ev := oneMail(t, "Subject: x\n\nhi\n\n>"+sep+"Subject: forged\n"); ev.Body != "hi\n\n"+sep+"Subject: forged" {
		t.Errorf("body = %q", ev.Body)
	}
	if ev, moved := oneMail(t, "A: b\n\nC: d\n"), oneMail(t, "A: b\nC: d\n\n"); ev.ExternalID == moved.ExternalID {
		t.Error("a line of the header and one of the text are the same")
	}
	a, b := oneMail(t, "Message-ID: <1@x.example>\nSubject: x\n\nreal\n"), oneMail(t, "Message-ID: <1@x.example>\nSubject: x\n\nother\n")
	if a.ExternalID == b.ExternalID {
		t.Error("two messages with one Message-ID are one event")
	}
}

// The same message is the same event in every export: whatever its labels are,
// and wherever it is in the file.
func TestMailIsTheSameInEveryExport(t *testing.T) {
	message := func(labels string) string {
		return "X-GM-THRID: 1\nX-Gmail-Labels: " + labels + "\nSubject: x\n\nhi\n"
	}
	first, err := readMbox(t, strings.NewReader(sep+message("Inbox,Unread")+"\n"+sep+"Subject: y\n\nho\n"))
	if err != nil || len(first) != 2 {
		t.Fatalf("%d events, %v", len(first), err)
	}
	last := oneMail(t, message("Inbox,\n Archived"))
	if first[0].ExternalID != last.ExternalID || first[0].Body != last.Body {
		t.Errorf("%s %q, then %s %q", first[0].ExternalID, first[0].Body, last.ExternalID, last.Body)
	}
	if first[0].ExternalID == first[1].ExternalID {
		t.Error("two messages are one event")
	}
}

func TestMailLineEnds(t *testing.T) {
	want := oneMail(t, "Subject: x\n\nhi\n").ExternalID
	for _, message := range []string{"Subject: x\n\nhi", "Subject: x\n\nhi\n\n", "Subject: x\r\n\r\nhi\r\n", "Subject: x\r\n\r\nhi\r\n\r\n"} {
		if got := oneMail(t, message).ExternalID; got != want {
			t.Errorf("%q is another message", message)
		}
	}
}

// Whether a message is the last of its file makes no difference, whatever it
// ends in; an empty line within it does.
func TestMailAtTheEndOfTheFile(t *testing.T) {
	for _, body := range []string{"hi\n", "hi\n\n", "hi\n\n\n", "", "\n", strings.Repeat("x", mboxBuffer) + "\n\n"} {
		message := sep + "Subject: x\n\n" + body
		evs, err := readMbox(t, strings.NewReader(message+"\n"+sep+"Subject: y\n\nho\n"))
		if err != nil || len(evs) != 2 {
			t.Fatalf("%d events, %v", len(evs), err)
		}
		for _, end := range []string{"", "\n", "\r\n"} {
			last, err := readMbox(t, strings.NewReader(message+end))
			if err != nil || len(last) != 1 || last[0].ExternalID != evs[0].ExternalID {
				t.Errorf("%q and %q is another message at the end of the file, %v", body[max(0, len(body)-5):], end, err)
			}
		}
	}
	if oneMail(t, "Subject: x\n\na\nb\n").ExternalID == oneMail(t, "Subject: x\n\na\n\nb\n").ExternalID {
		t.Error("an empty line within the text makes no difference")
	}
	for size := mboxBuffer - 3; size < mboxBuffer+3; size++ {
		body := "Subject: x\n\n" + strings.Repeat("x", size)
		if oneMail(t, body+"\nend\n").ExternalID != oneMail(t, strings.ReplaceAll(body+"\nend\n", "\n", "\r\n")).ExternalID {
			t.Errorf("a line of %d bytes is another with another line end", size)
		}
	}
}

func TestMailTime(t *testing.T) {
	for date, want := range map[string]string{
		"Mon, 4 Mar 2024 10:15:00 +0100":       "2024-03-04T09:15:00Z",
		"Mon, 4 Mar 2024 10:15:00 -0800 (PST)": "2024-03-04T18:15:00Z",
		"4 Mar 2024 10:15:00 EST":              "2024-03-04T15:15:00Z",
		"Mon, 04 Mar 2024 10:15:00 GMT":        "2024-03-04T10:15:00Z",
		"Mon, 4 Mar 2024 10:15 pdt":            "2024-03-04T17:15:00Z",
		"Mon, 4 Mar 2024 10:15:00 MEZ":         "2024-03-04T09:15:00Z", // when it arrived
		"Fri, 31 Dec 9999 23:59:59 -1200":      "2024-03-04T09:15:00Z",
		"yesterday":                            "2024-03-04T09:15:00Z",
		"":                                     "2024-03-04T09:15:00Z",
	} {
		if got := oneMail(t, "Date: "+date+"\n\nx\n").OccurredAt.Format(time.RFC3339); got != want {
			t.Errorf("%q = %s, want %s", date, got, want)
		}
	}
	m := mailMessage{Separator: "From a", Header: map[string]string{"Date": "Mon, 4 Mar 2024 10:15:00 MEZ"}}
	if got := mailTime(m).Format(time.RFC3339); got != "2024-03-04T10:15:00Z" {
		t.Errorf("a zone nobody knows and no arrival = %s", got)
	}
}

func TestMailboxThatIsNone(t *testing.T) {
	evs, err := readMbox(t, strings.NewReader("not a mailbox\n"+strings.Repeat("x\n", 5000)+"\n"+sep+"Subject: x\n\nhi\n"))
	if err != nil || len(evs) != 2 || evs[0].Type != "google.unknown" || !strings.HasPrefix(evs[0].Metadata["content"].(string), "not a mailbox\n") || evs[1].Title != "x" {
		t.Errorf("%+v, %v; want what is no message, and the message", evs, err)
	}
	if evs, err := readMbox(t, strings.NewReader("\n\n")); err != nil || len(evs) != 0 {
		t.Errorf("an empty file: %v, %v", evs, err)
	}
	// Another program's file has other separators.
	evs, err = readMbox(t, strings.NewReader("From a@x.example Mon Mar  4 09:15:00 2024\nSubject: x\n\nhi\n\nFrom b@x.example Mon Mar  4 09:16:00 2024\nSubject: y\n\nho\n"))
	if err != nil || len(evs) != 2 || evs[1].OccurredAt != time.Date(2024, 3, 4, 9, 16, 0, 0, time.UTC) {
		t.Errorf("%+v, %v", evs, err)
	}
}

// No empty line above a separator, and a byte order mark.
func TestMailboxSeparators(t *testing.T) {
	evs, err := readMbox(t, strings.NewReader("\ufeff"+sep+"Subject: x\n\nhi\n"+sep+"Subject: y\n\nho\n"))
	if err != nil || len(evs) != 2 || evs[0].Body != "hi" || evs[1].Title != "y" {
		t.Errorf("%+v, %v", evs, err)
	}
	evs, err = readMbox(t, strings.NewReader("From a@x.example Mon Mar  4 09:15:00 2024\nSubject: x\n\nhi\nFrom b@x.example Mon Mar  4 09:16:00 2024\nho\n"))
	if err != nil || len(evs) != 1 {
		t.Errorf("a line of the text became a message: %+v, %v", evs, err)
	}
}

// What is looked at for parts is counted once for each level.
func TestMailWorkIsBounded(t *testing.T) {
	body := strings.NewReader("--b\nContent-Type: multipart/mixed; boundary=c\n\n--c\n\n" + strings.Repeat("x\n", 1<<20))
	size := body.Len()
	m := &mailReader{text: maxMailText, work: 100_000}
	m.part(map[string]string{"Content-Type": "multipart/mixed; boundary=b"}, body, 0)
	if read := size - body.Len(); !m.msg.Cut || read < 40_000 || read > 100_000 {
		t.Errorf("cut = %v after %d bytes", m.msg.Cut, read)
	}
}

// A file that cannot be read to its end fails the import; it is not a shorter one.
func TestMailboxReadErrorIsReported(t *testing.T) {
	broken := errors.New("checksum")
	for _, at := range []string{"", sep, sep + "Subject: x\n", sep + "Subject: x\n\nhi", sep + "Content-Type: multipart/mixed; boundary=b\n\n--b\n\nhi"} {
		if _, err := readMbox(t, io.MultiReader(strings.NewReader(at), iotest.ErrReader(broken))); !errors.Is(err, broken) {
			t.Errorf("after %q: %v; want the error", at, err)
		}
	}
}

// hostileLists is a message whose lists are as long as they can be, of
// characters that take six bytes each where they are stored.
func hostileLists() string {
	name := strings.Repeat("&", 299)
	var b strings.Builder
	for _, field := range []string{"From", "To", "Cc", "Bcc"} {
		fmt.Fprintf(&b, "%s: %sz@x.example\n", field, strings.Repeat("\""+name+"\" <a@x.example>, ", 200))
	}
	fmt.Fprintf(&b, "X-Gmail-Labels: %s\nMessage-ID: %s\nContent-Type: multipart/mixed; boundary=b\n\n", strings.Repeat(name+",", 200), name)
	return b.String() + strings.Repeat("--b\nContent-Disposition: attachment; filename=\""+name+"\"\n\nx\n", 200) + "--b--\n"
}

// No message takes long, much memory, or makes a large event.
func TestHostileMail(t *testing.T) {
	const mb = 1 << 20
	multi := "Subject: x\nContent-Type: multipart/mixed; boundary=b\n\n"
	var nested strings.Builder
	nested.WriteString("Content-Type: multipart/mixed; boundary=b0\n\n")
	for i := range 20_000 {
		fmt.Fprintf(&nested, "--b%d\nContent-Type: multipart/mixed; boundary=b%d\n\n", i, i+1)
	}
	for name, message := range map[string]string{
		"nested":                nested.String(),
		"nested, one boundary":  multi + strings.Repeat("--b\nContent-Type: multipart/mixed; boundary=b\n\n", 40_000),
		"parts":                 multi + strings.Repeat("--b\n\n", mb/4),
		"parts with text":       multi + strings.Repeat("--b\n\n"+strings.Repeat("x", 10_000)+"\n", 2000),
		"attachments":           multi + strings.Repeat("--b\nContent-Disposition: attachment; filename="+strings.Repeat("n", 2000)+"\n\nx\n", 5000),
		"header line of a part": multi + "--b\nX: " + strings.Repeat("x", 5*mb) + "\n\nx\n--b--\n",
		"fields of a part":      multi + "--b\n" + strings.Repeat("X: y\n", mb/2) + "\nx\n--b--\n",
		"header line":           "Subject: " + strings.Repeat("x", 5*mb) + "\n\nx\n",
		"fields":                strings.Repeat("Subject: y\n", mb/4) + "\nx\n",
		"folds":                 "Subject: " + strings.Repeat("x\n ", mb) + "\n\nx\n",
		"encoded words":         "Subject: " + strings.Repeat("=?utf-8?q?a?= ", 20_000) + "\n\nx\n",
		"addresses":             "To: " + strings.Repeat("a@b.c, ", 37_000) + "d@e.f\n\nx\n",
		"comments":              "To: " + strings.Repeat("(", 250_000) + "\n\nx\n",
		"everything":            hostileLists(),
		"labels":                "X-Gmail-Labels: " + strings.Repeat("a,", 120_000) + "\n\nx\n",
		"parameters":            "Content-Type: text/plain" + strings.Repeat("; a=b", 50_000) + "\n\nx\n",
		"parameter pieces": "Content-Type: text/plain" + func() string {
			var b strings.Builder
			for i := range 15_000 {
				fmt.Fprintf(&b, "; name*%d=x", i)
			}
			return b.String()
		}() + "\n\nx\n",
		"quoted parameter": "Content-Type: text/plain; name=\"" + strings.Repeat(`\"`, 120_000) + "\n\nx\n",
		"long boundary":    "Content-Type: multipart/mixed; boundary=" + strings.Repeat("b", 250_000) + "\n\n" + strings.Repeat("--b\n", mb),
		"text":             "Subject: x\n\n" + strings.Repeat("ä", 4*mb),
		"HTML tags":        "Content-Type: text/html\n\n" + strings.Repeat("<p>", mb/4),
		"open HTML tag":    "Content-Type: text/html\n\n<p " + strings.Repeat("a=b ", mb/4),
		"HTML open angles": "Content-Type: text/html\n\n" + strings.Repeat("<", 5*mb),
		"HTML comments":    "Content-Type: text/html\n\n" + strings.Repeat("<!--", mb),
		"quoted-printable": "Content-Transfer-Encoding: quoted-printable\n\n" + strings.Repeat("=", 5*mb),
		"base64 of junk":   "Content-Transfer-Encoding: base64\n\n" + strings.Repeat("!", 5*mb),
		"lines From":       "Subject: x\n\n" + strings.Repeat("\nFrom ", mb/2),
		"nested, empty lines": func() string {
			var b strings.Builder
			b.WriteString("Content-Type: multipart/mixed; boundary=b0\n\n")
			for i := range 9 {
				fmt.Fprintf(&b, "--b%d\nContent-Type: multipart/mixed; boundary=b%d\n\n", i, i+1)
			}
			return b.String() + "--b9\n\n" + strings.Repeat("\n", mb)
		}(),
		"quoted From": "Subject: x\n\n" + strings.Repeat(">", 5*mb) + "From ",
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			file := io.MultiReader(strings.NewReader(sep), strings.NewReader(message))
			runtime.ReadMemStats(&before)
			start := time.Now()
			evs, err := readMbox(t, file)
			if err != nil || len(evs) != 1 {
				t.Fatalf("%d events, %v; want one", len(evs), err)
			}
			ev := evs[0]
			took := time.Since(start)
			runtime.ReadMemStats(&after)
			if took > 15*time.Second { // most take less than one, but not beside others
				t.Errorf("took %v", took)
			}
			if mem := (after.TotalAlloc - before.TotalAlloc) >> 20; mem > 150 {
				t.Errorf("allocated %d MB", mem)
			} else {
				t.Logf("%v, %d MB", took.Round(time.Millisecond), mem)
			}
			// Each has more of one thing than is read.
			if contains([]string{"parts", "parts with text", "text", "header line"}, name) && ev.Metadata["cut"] != true {
				t.Errorf("metadata = %v; want it to say that the message is cut", ev.Metadata)
			}
			if b, err := json.Marshal(ev.Metadata); err != nil || len(b) > domain.MaxMetadataBytes {
				t.Errorf("metadata of %d bytes, %v", len(b), err)
			}
		})
	}
	// An attachment of any size is counted, not held.
	big := oneMail(t, multi+"--b\nContent-Type: video/mp4\nContent-Transfer-Encoding: base64\n\n"+base64.StdEncoding.EncodeToString(make([]byte, 30*mb))+"\n--b--\n")
	if got := fmt.Sprint(big.Metadata["attachments"]); got != "[unnamed (video/mp4, 31457280 bytes)]" {
		t.Errorf("attachments = %s", got)
	}
}
