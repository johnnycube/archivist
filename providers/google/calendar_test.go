package google

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/provider"
)

func TestImportCalendar(t *testing.T) {
	events, _ := importFixture(t, "en")
	utc := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }

	w := byTitle(events, "google.calendar.event", "Wheel workshop")
	if w == nil || !w.OccurredAt.Equal(utc(2024, 3, 4, 17)) || w.Body != "Bring the truing stand, please.\nSecond line." ||
		w.Metadata["calendar"] != "Jane, private" || w.Metadata["location"] != "Bike shop, Main St 1" || w.Metadata["end"] != "2024-03-04T18:00:00Z" ||
		w.Metadata["organizer"] != "Jane Doe <jane@example.com>" || w.Metadata["conference"] != "https://meet.example.com/abc" ||
		fmt.Sprint(w.Metadata["attendees"]) != "[Bob Example <bob@example.com> eve@example.com]" || w.Metadata["created"] != "2024-03-01T09:00:00Z" {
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
		"emails": "[ada@example.com work@example.com]", "phones": "[+49 170 0000001]", "urls": "[https://ada.example.com]",
		"addresses": "[Main St 1, Berlin, 10115, Germany]", "organization": "Engines Ltd, Research", "job_title": "Analyst",
		"birthday": "1815-12-10", "photo": "https://lh3.example.com/photo.jpg",
	} {
		if got := fmt.Sprint(a.Metadata[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	if b := byTitle(events, "google.contacts.contact", "Dr. Bob Example"); b == nil || b.Metadata["photo"] != nil || b.Metadata["photo_bytes"] == nil {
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

// One entry is bounded, a file of many is not; a file cut off in an entry
// yields what there is of it.
func TestComponentsAreStreamed(t *testing.T) {
	one := "BEGIN:VCARD\r\nFN:x\r\nBEGIN:X-NESTED\r\nEND:X-NESTED\r\nEND:VCARD\r\n"
	count := func(in string, limit int64) (n int, last string, err error) {
		err = newComponentReader(limited{strings.NewReader(in), limit}, "", nil).each(func(_ string, data []byte) error {
			n, last = n+1, string(data)
			return nil
		})
		return n, last, err
	}
	if n, last, err := count(strings.Repeat(one, 1000), 200); n != 1000 || last != one || err != nil {
		t.Errorf("read %d entries, %v; last %q", n, err, last)
	}
	if n, last, err := count(one+"begin:vcard\nFN:cut", 200); n != 2 || last != "begin:vcard\nFN:cut" || err != nil {
		t.Errorf("read %d entries, %v; last %q", n, err, last)
	}
	for name, in := range map[string]string{
		"one long line":  "BEGIN:VCARD\r\nNOTE:" + strings.Repeat("x", 9000),
		"many lines":     "BEGIN:VCARD\r\n" + strings.Repeat("NOTE:x\r\n", 200),
		"outside of one": strings.Repeat("x", 9000),
	} {
		if _, _, err := count(in, 200); !errors.Is(err, bundle.ErrRecordTooLarge) {
			t.Errorf("%s: err = %v, want ErrRecordTooLarge", name, err)
		}
	}
	if evs, err := New().Normalize(context.Background(), provider.RawRecord{Kind: "contact", Payload: []byte("BEGIN:VCARD\nFN:cut")}); err != nil || len(evs) != 1 {
		t.Errorf("a cut card = %v, %v", evs, err)
	}
}
