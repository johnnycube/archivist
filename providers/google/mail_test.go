package google

import (
	"context"
	"encoding/base64"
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

// A file that cannot be read to its end fails the import; it is not a shorter one.
func TestMailboxReadErrorIsReported(t *testing.T) {
	broken := errors.New("checksum")
	for _, at := range []string{"", sep, sep + "Subject: x\n", sep + "Subject: x\n\nhi", sep + "Content-Type: multipart/mixed; boundary=b\n\n--b\n\nhi"} {
		if _, err := readMbox(t, io.MultiReader(strings.NewReader(at), iotest.ErrReader(broken))); !errors.Is(err, broken) {
			t.Errorf("after %q: %v; want the error", at, err)
		}
	}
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
		"quoted From":      "Subject: x\n\n" + strings.Repeat(">", 5*mb) + "From ",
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
			if took > 5*time.Second {
				t.Errorf("took %v", took)
			}
			if mem := (after.TotalAlloc - before.TotalAlloc) >> 20; mem > 150 {
				t.Errorf("allocated %d MB", mem)
			} else {
				t.Logf("%v, %d MB", took.Round(time.Millisecond), mem)
			}
			capped, _ := ev.Capped()
			if len(ev.Metadata) > 0 && len(capped.Metadata) == 0 || len(fmt.Sprint(ev.Metadata)) > 100_000 {
				t.Errorf("metadata of %d bytes", len(fmt.Sprint(ev.Metadata)))
			}
		})
	}
	// An attachment of any size is counted, not held.
	big := oneMail(t, multi+"--b\nContent-Type: video/mp4\nContent-Transfer-Encoding: base64\n\n"+base64.StdEncoding.EncodeToString(make([]byte, 30*mb))+"\n--b--\n")
	if got := fmt.Sprint(big.Metadata["attachments"]); got != "[unnamed (video/mp4, 31457280 bytes)]" {
		t.Errorf("attachments = %s", got)
	}
}
