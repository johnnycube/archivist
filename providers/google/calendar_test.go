package google

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

func TestImportCalendar(t *testing.T) {
	events, _ := importFixture(t, "en")
	utc := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }

	w := byTitle(events, "google.calendar.event", "Wheel workshop")
	if w == nil || !w.OccurredAt.Equal(utc(2024, 3, 4, 17)) || w.Body != "Bring the truing stand, please.\nSecond line." ||
		w.Metadata["calendar"] != "Jane, private" || w.Metadata["location"] != "Bike shop, Main St 1" || w.Metadata["end"] != "2024-03-04T18:00:00Z" ||
		w.Metadata["organizer"] != "Jane Doe <jane@example.com>" || w.Metadata["conference"] != "https://meet.example.com/abc" ||
		fmt.Sprint(w.Metadata["attendees"]) != "[Bob Example <bob@example.com> eve@example.com (needs action)]" || w.Metadata["created"] != "2024-03-01T09:00:00Z" {
		t.Errorf("event = %+v", w)
	}
	// A time in the zone it names; a recurring event once, a changed
	// occurrence as an event of its own.
	c, l := byTitle(events, "google.calendar.event", "Choir"), byTitle(events, "google.calendar.event", "Choir (later)")
	if c == nil || l == nil {
		t.Fatalf("choir = %v, later = %v", c, l)
	}
	if !c.OccurredAt.Equal(utc(2024, 1, 5, 18)) || c.Metadata["recurrence"] != "FREQ=WEEKLY;BYDAY=FR" || c.Metadata["occurrence_of"] != nil {
		t.Errorf("recurring = %+v", c)
	}
	if !l.OccurredAt.Equal(utc(2024, 1, 12, 19)) || l.Metadata["occurrence_of"] != "weekly@google.com" || l.Metadata["status"] != "cancelled" || l.ExternalID == c.ExternalID {
		t.Errorf("changed occurrence = %+v", l)
	}
	// A whole day begins at the calendar's midnight.
	d := byTitle(events, "google.calendar.event", "Untitled event")
	if d == nil || !d.OccurredAt.Equal(utc(2024, 6, 30, 22)) || d.Metadata["all_day"] != true {
		t.Errorf("whole day = %+v", d)
	}
	// An unknown zone: the calendar's. The calendar's name from the file.
	events, _ = importFixture(t, "de")
	if e := byTitle(events, "google.calendar.event", "Elternabend"); e == nil || !e.OccurredAt.Equal(utc(2024, 3, 5, 17)) || e.Metadata["calendar"] != "Familie" {
		t.Errorf("event = %+v", e)
	}
}

func TestImportContacts(t *testing.T) {
	events, _ := importFixture(t, "en")
	a := byTitle(events, "google.contacts.contact", "Ada Lovelace")
	if a == nil || !a.OccurredAt.IsZero() || a.Body != "Met at the fair, 2019." {
		t.Fatalf("contact = %+v", a)
	}
	for key, want := range map[string]string{
		"emails": "[ada@example.com (home) work@example.com]", "phones": "[+49 170 0000001 (cell)]", "urls": "[https://ada.example.com (Homepage)]",
		"addresses": "[Main St 1, Berlin, 10115, Germany (home)]", "organization": "Engines Ltd, Research", "job_title": "Analyst",
		"birthday": "1815-12-10", "photo": "https://lh3.example.com/photo.jpg",
	} {
		if got := fmt.Sprint(a.Metadata[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	if b := byTitle(events, "google.contacts.contact", "Dr. Bob Example"); b == nil || b.Metadata["photo"] != nil || b.Metadata["photo_in_archive"] != true {
		t.Errorf("contact without FN = %+v", b)
	}
	if s := byTitle(events, "google.contacts.contact", "shop@example.com"); s == nil {
		t.Error("the contact that is only an address is missing")
	}
	events, _ = importFixture(t, "de")
	if k := byTitle(events, "google.contacts.contact", "Käthe Müller"); k == nil {
		t.Error("the contact of the German export is missing")
	}
}

func TestCalendarAndContactMembers(t *testing.T) {
	for member, want := range map[string]bool{
		"Takeout/Calendar/a.ics": true, "Takeout/Kalender/a.ICS": true, "Takeout/Contacts/All/a.vcf": true,
		"Takeout/Drive/Contacts/a.vcf": false, "Contacts/a.vcf": true, "a.vcf": false,
		"Takeout/Drive/a.ics": false, "Takeout/Drive/a.vcf": false, "Takeout/Calendar/a.txt": false,
		"Takeout/Google Chat/Groups/DM 1/a.vcf": false,
	} {
		if got := (calendarEx{}).Match(member) || (contactsEx{}).Match(member); got != want {
			t.Errorf("Match(%q) = %v, want %v", member, got, want)
		}
	}
}

type limited struct {
	io.Reader
	max int64
}

func (l limited) MaxRecordBytes() int64 { return l.max }

// read is what becomes of a file: the events, in order.
func read(t *testing.T, member, content string) []domain.Event {
	t.Helper()
	return readLimited(t, member, content, 0)
}

func readLimited(t *testing.T, member, content string, limit int64) []domain.Event {
	t.Helper()
	var ex provider.Extractor = calendarEx{}
	if strings.HasSuffix(member, ".vcf") {
		ex = contactsEx{}
	}
	var out []domain.Event
	err := ex.Extract(member, limited{strings.NewReader(content), limit}, func(r provider.RawRecord) error {
		r.Member = member
		evs, err := New().Normalize(context.Background(), r)
		out = append(out, evs...)
		return err
	})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	return out
}

func titles(events []domain.Event) string {
	var out []string
	for _, ev := range events {
		if ev.Type == "google.unknown" {
			out = append(out, "?")
		} else {
			out = append(out, ev.Title)
		}
	}
	return strings.Join(out, "|")
}

// Whatever is wrong with an entry, the ones around it are read, and it is seen
// to be missing ("?").
func TestEntriesThatCannotBeRead(t *testing.T) {
	const ics, vcf = "Calendar/a.ics", "Contacts/a.vcf"
	event := func(s string) string { return "BEGIN:VEVENT\r\nSUMMARY:" + s + "\r\nEND:VEVENT\r\n" }
	card := func(s string) string { return "BEGIN:VCARD\r\nFN:" + s + "\r\nEND:VCARD\r\n" }
	cal := func(s string) string { return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" + s + "END:VCALENDAR\r\n" }
	for name, c := range map[string]struct{ member, content, want string }{
		"calendar":                {ics, cal(event("a") + event("b")), "a|b"},
		"two calendars":           {ics, cal(event("a")) + cal(event("b")), "a|b"},
		"text that looks like it": {ics, cal(event("a\r\n end: 9pm") + event("b\r\n begin: 9pm") + event("c\r\n END:VEVENT")), "aend: 9pm|bbegin: 9pm|cEND:VEVENT"},
		"in a line of its own":    {ics, cal(event("a\r\nbegin: 9pm\r\nEND:VALARM") + event("b")), "a|b"},
		"no end":                  {ics, cal("BEGIN:VEVENT\r\nSUMMARY:x\r\n" + event("b")), "?|b"},
		"alarm without an end":    {ics, cal("BEGIN:VEVENT\r\nBEGIN:VALARM\r\nEND:VEVENT\r\n" + event("b")), "?|b"},
		"cut off":                 {ics, "BEGIN:VCALENDAR\r\n" + event("a") + "BEGIN:VEVENT\r\nSUMMARY:x", "a|?"},
		"too long":                {ics, cal(event("a") + event(strings.Repeat("x", 500)) + event("b")), "a|?|b"},
		"too many lines":          {ics, cal(event("a") + event("x"+strings.Repeat("\r\nX:1", 100)) + event("b")), "a|?|b"},
		"empty calendar":          {ics, cal("BEGIN:VTIMEZONE\r\nTZID:x\r\nEND:VTIMEZONE\r\n"), "?"},
		"not a calendar":          {ics, "<html>", "?"},
		"empty file":              {ics, "", "?"},
		"content around it":       {ics, "hello\r\n" + cal(event("a")), "a|?"},
		"damaged begin":           {ics, cal(event("a") + "BEGIN:VEVENT \x01\r\nSUMMARY:x\r\nEND:VEVENT\r\n" + event("b")), "a|b|?"},
		"end without a begin":     {ics, cal(event("a") + "END:VEVENT\r\n"), "a|?"},
		"calendar description":    {ics, cal("X-WR-CALDESC:x\r\n" + event("a")), "a|?"},
		"event in a time zone":    {ics, cal("BEGIN:VTIMEZONE\r\n" + event("x") + "END:VTIMEZONE\r\n" + event("a")), "?|a"},
		"only a note":             {vcf, "BEGIN:VCARD\r\nNOTE:x\r\nEND:VCARD\r\n", "Unnamed contact"},
		"only a title":            {vcf, "BEGIN:VCARD\r\nTITLE:x\r\nEND:VCARD\r\n", "Unnamed contact"},
		"only a place":            {vcf, "BEGIN:VCARD\r\nADR:;;Main St;Berlin;;;\r\nEND:VCARD\r\n", "Main St, Berlin"},
		"cards":                   {vcf, card("a") + "\r\n" + card("b"), "a|b"},
		"byte order mark":         {vcf, "\ufeff" + card("a") + card("b"), "a|b"},
		"folded note":             {vcf, card("a\r\nNOTE:from\r\n begin: 9am") + card("b"), "a|b"},
		"card cut off":            {vcf, card("a") + "BEGIN:VCARD\r\nFN:x", "a|?"},
		"card too long":           {vcf, card(strings.Repeat("x", 500)) + card("b"), "?|b"},
		"nameless card":           {vcf, "BEGIN:VCARD\r\nEND:VCARD\r\n" + card("b"), "?|b"},
		"line without a card":     {vcf, card("a") + "FN:x\r\n" + card("b"), "a|b|?"},
		"not a card":              {vcf, "hello", "?"},
	} {
		if got := titles(readLimited(t, c.member, c.content, 400)); got != c.want {
			t.Errorf("%s: read %q, want %q", name, got, c.want)
		}
	}
}

// Two entries that are too long and begin alike are two.
func TestUnreadEntriesAreToldApart(t *testing.T) {
	if a, b := unreadComponent(append(make([]byte, 5000), 'a')), unreadComponent(append(make([]byte, 5000), 'b')); string(a) == string(b) || len(a) > maxStrayBytes+100 {
		t.Errorf("%d and %d bytes, the same: %v", len(a), len(b), string(a) == string(b))
	}
}

func TestCalendarText(t *testing.T) {
	read1 := func(lines ...string) domain.Event {
		evs := read(t, "Calendar/a.ics", "BEGIN:VCALENDAR\r\nX-WR-CALNAME:Fam\r\n ily\r\nBEGIN:VEVENT\r\n"+strings.Join(lines, "\r\n")+"\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
		if len(evs) != 1 {
			t.Fatalf("read %d events", len(evs))
		}
		return evs[0]
	}
	// A fold in the middle of a character; a comma nobody escaped.
	ev := read1("SUMMARY:K\xc3\r\n \xa4the, Bob", `DESCRIPTION:a\, b\; c\\n\nd`, "EXDATE;TZID=Europe/Berlin:20240101T100000", "DURATION:PT1H")
	if ev.Title != "Käthe, Bob" || ev.Body != "a, b; c\\n\nd" || ev.Metadata["calendar"] != "Family" ||
		fmt.Sprint(ev.Metadata["not_on"]) != "[20240101T100000 Europe/Berlin]" || ev.Metadata["duration"] != "PT1H" {
		t.Errorf("event = %+v", ev)
	}
	// Quoted parameters may have the separators in them.
	ev = read1(`ORGANIZER;X="a;CN=no:";CN="Doe; Jane: MD":mailto:jane@example.com`)
	if ev.Metadata["organizer"] != "Doe; Jane: MD <jane@example.com>" {
		t.Errorf("organizer = %v", ev.Metadata["organizer"])
	}
	if ev = read1("DTEND:soon"); ev.Metadata["end"] != "soon" {
		t.Errorf("end = %v", ev.Metadata["end"])
	}
	if ev = read1("DTSTART;TZID=Eastern Standard Time:20240304T100000"); ev.Metadata["unknown_time_zone"] != "Eastern Standard Time" {
		t.Errorf("metadata = %v", ev.Metadata)
	}
	// Where the clocks change a time comes twice, and the first is meant, or
	// not at all, and is counted on from before the change.
	for in, want := range map[string]string{
		"Europe/Berlin:20241027T023000":       "2024-10-27T00:30:00Z",
		"Australia/Lord_Howe:20240407T014500": "2024-04-06T14:45:00Z",
		"Europe/Berlin:20241027T100000":       "2024-10-27T09:00:00Z", // later that day
		"America/New_York:20240310T023000":    "2024-03-10T07:30:00Z",
		"Europe/Berlin:20240331T023000":       "2024-03-31T01:30:00Z",
		"Europe/Berlin:20240331T100000":       "2024-03-31T08:00:00Z",
	} {
		if got := read1("DTSTART;TZID=" + in).OccurredAt.Format(time.RFC3339); got != want {
			t.Errorf("%s = %s, want %s", in, got, want)
		}
	}
	// Ids the encoding made alike are not used.
	if a := read1("UID:\xff", "SUMMARY:a"); a.ExternalID == read1("UID:\xfe", "SUMMARY:b").ExternalID {
		t.Errorf("two appointments have the id %q", a.ExternalID)
	}
	if a, b := read1("DTSTAMP:20240101T000000Z", "SUMMARY:a"), read1("DTSTAMP:20250101T000000Z", "SUMMARY:a"); a.ExternalID != b.ExternalID {
		t.Error("the time of the export changes the id of an appointment")
	}
	// "Local" is the time zone of the server, not of the calendar.
	ev = read(t, "Calendar/a.ics", "BEGIN:VCALENDAR\r\nX-WR-TIMEZONE:Pacific/Kiritimati\r\nBEGIN:VEVENT\r\nDTSTART;TZID=Local:20240704T140000\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")[0]
	if !ev.OccurredAt.Equal(time.Date(2024, 7, 4, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("OccurredAt = %v", ev.OccurredAt)
	}
}

func TestContactText(t *testing.T) {
	ev := read(t, "Contacts/a.vcf", "BEGIN:VCARD\r\nFN:Ann\r\nTEL:1\r\nTEL:1\r\nNOTE:a\\; b\r\nitem1.URL:https\\://a.example.com\r\nORG:A\\;B;C\r\nCATEGORIES:x\\,y,z\r\nEND:VCARD\r\n")[0]
	if ev.Body != "a; b" || fmt.Sprint(ev.Metadata["urls"]) != "[https://a.example.com]" || ev.Metadata["organization"] != "A;B, C" ||
		fmt.Sprintf("%q", ev.Metadata["labels"]) != `["x,y" "z"]` || fmt.Sprint(ev.Metadata["phones"]) != "[1]" {
		t.Errorf("contact = %+v", ev)
	}
}

// What a number or an address is for stays with it.
func TestContactKinds(t *testing.T) {
	ev := read(t, "Contacts/a.vcf", "BEGIN:VCARD\r\nTEL;TYPE=CELL:1\r\nTEL;TYPE=\"WORK\",\"FAX\";TYPE=pref:2\r\nitem1.EMAIL:a@example.com\r\nitem1.X-ABLabel:Boat\r\n"+
		"item2.ADR:;;Main St;;;;\r\nitem2.X-ABLabel:_$!<Other>!$_\r\nIMPP;X-SERVICE-TYPE=Skype:foo\r\nEND:VCARD\r\n")[0]
	if fmt.Sprint(ev.Metadata["phones"]) != "[1 (cell) 2 (work, fax, pref)]" || fmt.Sprint(ev.Metadata["emails"]) != "[a@example.com (Boat)]" ||
		fmt.Sprint(ev.Metadata["addresses"]) != "[Main St (Other)]" || fmt.Sprint(ev.Metadata["chat"]) != "[foo (skype)]" || ev.Title != "a@example.com" {
		t.Errorf("contact = %+v", ev)
	}
}

// What nothing shows is listed as it is written.
func TestContactOther(t *testing.T) {
	if o := read(t, "Contacts/a.vcf", "BEGIN:VCARD\r\nFN:Ann\r\nKEY:"+strings.Repeat("k", 5000)+"\r\nEND:VCARD\r\n")[0].Metadata["other"].([]string); len(o[0]) != 1000 {
		t.Errorf("a long line is not bounded: %d bytes", len(o[0]))
	}
	ev := read(t, "Contacts/a.vcf", "BEGIN:VCARD\r\nFN:Ann\r\nORG:\r\nORG:A\r\nORG:B\r\nitem1.X-ABDATE:20200101\r\nitem1.X-ABLabel:Anniversary\r\nEND:VCARD\r\n")[0]
	if ev.Metadata["organization"] != "A" || fmt.Sprint(ev.Metadata["other"]) != "[ORG:B item1.X-ABDATE:20200101 item1.X-ABLabel:Anniversary]" {
		t.Errorf("contact = %+v", ev)
	}
}

// Two cards that differ are two contacts, whatever they share; the picture and
// the labels make no other contact.
func TestContactIDs(t *testing.T) {
	id := func(lines string) string {
		return read(t, "Contacts/a.vcf", "BEGIN:VCARD\r\nFN:John\r\nTEL:1\r\n"+lines+"END:VCARD\r\n")[0].ExternalID
	}
	if id("BDAY:2000-01-01\r\n") == id("NOTE:x\r\n") {
		t.Error("two contacts of one name and number have the same id")
	}
	if id("UID:7\r\nNOTE:x\r\n") != id("UID:7\r\n") {
		t.Error("the id of the card is not used")
	}
	if a := id("UID:\xff\r\n"); a == id("UID:\xfe\r\n") || !utf8.ValidString(a) {
		t.Errorf("a damaged id is used: %q", a)
	}
	if id("NOTE:x\r\nPHOTO:https://a\r\nCATEGORIES:a\r\n") != id("PHOTO:https://b\r\nNOTE:x\r\n") {
		t.Error("the picture or a label changes the id of a contact")
	}
}

// What the file says about the calendar is in every event: it is bounded, and
// not the next calendar's.
func TestCalendarHeader(t *testing.T) {
	event := "BEGIN:VEVENT\r\nDTSTART:20240704T100000\r\nEND:VEVENT\r\n"
	evs := read(t, "Calendar/file.ics", "BEGIN:VCALENDAR\r\nX-WR-CALNAME:"+strings.Repeat("ä", 5000)+"\r\nX-WR-TIMEZONE:Europe/Berlin\r\n"+event+
		"END:VCALENDAR\r\nBEGIN:VCALENDAR\r\nX-WR-TIMEZONE:"+strings.Repeat("x", 5000)+"\r\n"+event+"END:VCALENDAR\r\n")
	if len(evs) != 2 {
		t.Fatalf("read %d events", len(evs))
	}
	if evs[0].Metadata["calendar"] != strings.Repeat("ä", 100) || evs[0].OccurredAt.Hour() != 8 {
		t.Errorf("first = %+v", evs[0])
	}
	if evs[1].Metadata["calendar"] != "file" || evs[1].OccurredAt.Hour() != 10 || evs[1].Metadata["unknown_time_zone"] != strings.Repeat("x", 100) {
		t.Errorf("second = %+v", evs[1])
	}
	if long := read(t, "Calendar/"+strings.Repeat("x", 5000)+".ics", event); len(long[0].Metadata["calendar"].(string)) != 200 {
		t.Errorf("the name of the file is not bounded: %d bytes", len(long[0].Metadata["calendar"].(string)))
	}
}

// Where the clocks go forward at midnight the day begins at one.
func TestWholeDayWithoutMidnight(t *testing.T) {
	for zone, day := range map[string]string{"America/Sao_Paulo": "20171015", "America/Havana": "20240310", "Asia/Amman": "20211029", "Europe/Berlin": "20240331"} {
		ev := read(t, "Calendar/a.ics", "BEGIN:VCALENDAR\r\nX-WR-TIMEZONE:"+zone+"\r\nBEGIN:VEVENT\r\nDTSTART;VALUE=DATE:"+day+"\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")[0]
		l, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		at := ev.OccurredAt.In(l)
		if at.Format("20060102") != day || at.Add(-time.Second).Format("20060102") == day {
			t.Errorf("%s: %s begins at %v", zone, day, at)
		}
	}
}

// What an event says is no more than a few times what its entry says: nothing
// long is repeated for every line. (Entries of 64 KiB, so that a mistake costs
// some 100 MB and not the machine.)
func TestEntriesDoNotGrow(t *testing.T) {
	long := strings.Repeat("x", 32<<10)
	for name, c := range map[string]struct{ member, begin, line, end string }{
		"name of a number":  {"Contacts/a.vcf", "BEGIN:VCARD\r\nitem1.X-ABLabel:" + long + "\r\n", "item1.TEL:%d\r\n", "END:VCARD\r\n"},
		"name of a place":   {"Contacts/a.vcf", "BEGIN:VCARD\r\nitem1.X-ABLabel:" + long + "\r\n", "item1.ADR:;;%d\r\n", "END:VCARD\r\n"},
		"no group":          {"Contacts/a.vcf", "BEGIN:VCARD\r\nX-ABLabel:" + long + "\r\n", "TEL:%d\r\n", "END:VCARD\r\n"},
		"guests":            {"Calendar/a.ics", "BEGIN:VEVENT\r\nSUMMARY:" + long + "\r\n", "ATTENDEE;CN=a:%d\r\n", "END:VEVENT\r\n"},
		"many appointments": {"Calendar/a.ics", "BEGIN:VCALENDAR\r\nX-WR-CALNAME:" + long + "\r\n", "BEGIN:VEVENT\r\nUID:%d\r\nEND:VEVENT\r\n", "END:VCALENDAR\r\n"},
	} {
		var b strings.Builder
		b.WriteString(c.begin)
		for i := 0; b.Len() < 64<<10; i++ {
			fmt.Fprintf(&b, c.line, i)
		}
		b.WriteString(c.end)
		size := 0
		for _, ev := range read(t, c.member, b.String()) {
			meta, err := json.Marshal(ev.Metadata)
			if err != nil {
				t.Fatal(err)
			}
			size += len(ev.Title) + len(ev.Body) + len(meta)
		}
		if size > 16*b.Len() {
			t.Errorf("%s: %d bytes became %d", name, b.Len(), size)
		}
	}
}

// An entry as large as the limit takes no time to speak of, whatever it is
// made of. (The generous bound tells linear from quadratic: seconds per MiB.)
func TestLargeEntriesAreLinear(t *testing.T) {
	const n = maxComponentBytes - 100
	many := func(line func(i int) string) string {
		var b strings.Builder
		for i := 0; b.Len() < n-40; i++ {
			b.WriteString(line(i))
		}
		return b.String()
	}
	for name, body := range map[string]string{
		"a long parameter": "ATTENDEE;CN=" + strings.Repeat("x", n-40) + ":mailto:a\r\n",
		"many parameters":  "ATTENDEE;" + strings.Repeat("a=b;", n/4-20) + "CN=x:mailto:a\r\n",
		"many quotes":      "ATTENDEE;CN=" + strings.Repeat(`"`, n-41) + ":mailto:a\r\n",
		"many numbers":     many(func(i int) string { return fmt.Sprintf("TEL:%d\r\n", i) }),
		"many names":       many(func(i int) string { return fmt.Sprintf("X%d:\r\n", i) }),
		"many parts":       "ADR:" + strings.Repeat(";a", n/2-20) + "\r\n",
	} {
		start := time.Now()
		evs := append(read(t, "Calendar/a.ics", "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\n"+body+"END:VEVENT\r\nEND:VCALENDAR\r\n"),
			read(t, "Contacts/a.vcf", "BEGIN:VCARD\r\nFN:x\r\n"+body+"END:VCARD\r\n")...)
		if took := time.Since(start); took > 20*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
		if got := titles(evs); got != "Untitled event|x" {
			t.Errorf("%s: read %q", name, got)
		}
	}
}
