package google

import (
	"bytes"
	"encoding/json"
	"io"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

// Calendar exports one iCalendar file per calendar ("Calendar/<name>.ics"):
// X-WR-CALNAME and X-WR-TIMEZONE, the time zones, then a VEVENT per
// appointment. A recurring one is a single VEVENT with an RRULE, dated at its
// first occurrence, plus one with a RECURRENCE-ID for every occurrence that was
// changed. Occurrences are not expanded: a rule may have no end.

var calendarDirs = []string{"calendar", "kalender", "agenda", "calendario", "calendário", "google calendar", "google kalender"}

type calendarEx struct{}

func (calendarEx) Match(member string) bool {
	return stem(member, ".ics") != "" && productDirIs(member, calendarDirs)
}

// calendarEntry is a component of a calendar with what the file says about all.
type calendarEntry struct {
	Calendar string `json:"calendar,omitempty"`
	Zone     string `json:"zone,omitempty"`
	Name     string `json:"name"`
	Data     string `json:"data"`
}

func (calendarEx) Extract(_ string, r io.Reader, emit func(provider.RawRecord) error) error {
	var calendar, zone string
	entries := 0
	cr := newComponentReader(r, "VCALENDAR", func(line []byte) bool {
		switch name, p, _ := parseProperty(string(line)); name {
		case "BEGIN":
			calendar, zone = "", ""
		case "X-WR-CALNAME":
			calendar = calendarName(textValue(p.value))
		case "X-WR-TIMEZONE":
			zone = clip(strings.TrimSpace(p.value), 100) // no zone has a longer name
		case "VERSION", "PRODID", "CALSCALE", "METHOD":
		default: // a description of the calendar, the rest of a damaged entry
			return false
		}
		return true
	})
	stray, err := cr.each(func(c component) error {
		if c.whole && onlyZone(c) { // the rules of a zone the events name
			return nil
		}
		entries++
		if !c.whole {
			return emit(rec("calendar_unread", unreadComponent(c.data)))
		}
		payload, err := json.Marshal(calendarEntry{Calendar: calendar, Zone: zone, Name: c.name, Data: string(c.data)})
		if err != nil {
			return err
		}
		return emit(rec("calendar_entry", payload))
	})
	if err != nil {
		return err
	}
	if entries == 0 { // not a calendar, or an empty one
		stray = cr.head
	} else if stray == nil {
		return nil
	}
	return emit(rec("calendar_unread", unreadComponent(stray)))
}

// onlyZone reports whether the component is a time zone with nothing in it that
// is none.
func onlyZone(c component) bool {
	if c.name != "VTIMEZONE" {
		return false
	}
	for line := range bytes.Lines(c.data) {
		if kind, name := delimiter(bytes.TrimSpace(line)); kind != "" && name != "VTIMEZONE" && name != "STANDARD" && name != "DAYLIGHT" {
			return false
		}
	}
	return true
}

// calendarName bounds the name, which every appointment carries: a long one
// would be stored as often as there are appointments.
func calendarName(s string) string {
	return strings.TrimSpace(clip(s, 200))
}

func normalizeCalendarEntry(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	var e calendarEntry
	if err := json.Unmarshal(raw.Payload, &e); err != nil {
		return nil, err
	}
	if e.Name != "VEVENT" {
		return one(unknown(base, raw, "", map[string]string{"content": string(unreadComponent([]byte(e.Data)))})), nil
	}
	props, err := parseComponent(e.Data)
	if err != nil {
		return nil, err
	}
	zone, ok := location(e.Zone)
	if !ok {
		zone = time.UTC
	}

	ev := base
	ev.Type, ev.Category = "google.calendar.event", domain.CategoryOther
	ev.Title = firstNonEmpty(props.text("SUMMARY"), "Untitled event")
	ev.Body = props.text("DESCRIPTION")
	start, allDay := calendarTime(props.first("DTSTART"), zone)
	ev.OccurredAt = start
	if allDay {
		ev.Metadata["all_day"] = true
	}
	if tz := firstNonEmpty(props.first("DTSTART").param("TZID"), e.Zone); tz != "" {
		if _, ok := location(tz); !ok { // read as the calendar's, or as UTC
			meta(ev, "unknown_time_zone", tz)
		}
	}
	if start.IsZero() {
		meta(ev, "start", props.raw("DTSTART"))
	}
	if end, _ := calendarTime(props.first("DTEND"), zone); !end.IsZero() {
		meta(ev, "end", end.Format(time.RFC3339))
	} else {
		meta(ev, "end", props.raw("DTEND"))
	}
	meta(ev, "duration", props.raw("DURATION"))
	calendar := firstNonEmpty(e.Calendar, calendarName(strings.TrimSuffix(path.Base(raw.Member), path.Ext(raw.Member))))
	meta(ev, "calendar", calendar)
	calendarDetails(ev, props, zone)

	// The same appointment lies in every calendar it was put into; the changed
	// occurrences of a recurring one share its UID.
	uid := props.raw("UID")
	if uid == "" || strings.ContainsRune(uid, utf8.RuneError) { // damaged ids may be alike
		uid = short(withoutStamp(e.Data))
	}
	ev.ExternalID = "g.calendar:" + short(calendar) + ":" + uid
	if occurrence := props.raw("RECURRENCE-ID"); occurrence != "" {
		ev.ExternalID += ":" + occurrence
		meta(ev, "occurrence_of", uid)
	}
	return one(ev), nil
}

// withoutStamp is the entry without the time it was exported at.
func withoutStamp(data string) string {
	var b strings.Builder
	for line := range strings.Lines(data) {
		if name, _, _ := parseProperty(line); name != "DTSTAMP" {
			b.WriteString(line)
		}
	}
	return b.String()
}

// calendarDetails adds where an appointment is, with whom and how often.
func calendarDetails(ev domain.Event, props properties, zone *time.Location) {
	meta(ev, "location", props.text("LOCATION"))
	meta(ev, "status", strings.ToLower(props.text("STATUS")))
	meta(ev, "recurrence", props.raw("RRULE"))
	meta(ev, "url", props.raw("URL"))
	meta(ev, "conference", props.raw("X-GOOGLE-CONFERENCE"))
	if t, _ := calendarTime(props.first("CREATED"), zone); !t.IsZero() {
		meta(ev, "created", t.Format(time.RFC3339))
	}
	meta(ev, "organizer", person(props.first("ORGANIZER")))
	var attendees []string
	for _, p := range props["ATTENDEE"] {
		who := person(p)
		if answer := p.param("PARTSTAT"); who != "" && answer != "" && !strings.EqualFold(answer, "ACCEPTED") {
			who += " (" + strings.ToLower(strings.ReplaceAll(answer, "-", " ")) + ")" // declined, tentative, needs action
		}
		if who != "" {
			attendees = append(attendees, who)
		}
	}
	metaList(ev, "attendees", attendees)
	metaList(ev, "also_on", dates(props["RDATE"]))
	metaList(ev, "not_on", dates(props["EXDATE"])) // occurrences that were deleted
	metaList(ev, "attachments", props.texts("ATTACH"))
}

// dates are the values as they are written, with the zone they are in.
func dates(ps []property) []string {
	var out []string
	for _, p := range ps {
		v := strings.TrimSpace(p.value)
		if tz := p.param("TZID"); tz != "" && v != "" {
			v += " " + tz
		}
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func metaList(ev domain.Event, k string, values []string) {
	if len(values) > 0 {
		ev.Metadata[k] = values
	}
}

// calendarTime reads a DATE or DATE-TIME. A time in a zone nobody knows is
// taken to be in the calendar's; a day begins at the calendar's midnight.
func calendarTime(p property, zone *time.Location) (t time.Time, allDay bool) {
	v := strings.TrimSpace(p.value)
	layout := "20060102T150405"
	switch {
	case len(v) == len("20060102"):
		layout, allDay = "20060102", true
	case strings.HasSuffix(v, "Z"):
		v, zone = strings.TrimSuffix(v, "Z"), time.UTC
	default:
		if l, ok := location(p.param("TZID")); ok {
			zone = l
		}
	}
	t, err := time.ParseInLocation(layout, v, zone)
	if err != nil {
		return time.Time{}, false
	}
	// Where the clocks change, a time comes twice (the first is meant) or not
	// at all (then it is counted on from before the change, which also makes a
	// day without a midnight begin with its first hour): both are the time by
	// the clock of the day before.
	_, before := t.Add(-24 * time.Hour).Zone()
	naive, _ := time.Parse(layout, v) // it parsed above
	if byOld := naive.Add(-time.Duration(before) * time.Second).In(zone); byOld.Format(layout) == v || t.Format(layout) != v {
		t = byOld
	}
	if t = t.UTC(); t.Year() < 1 || t.Year() > 9999 {
		return time.Time{}, false // no date the timeline has
	}
	return t, allDay
}

// location is the time zone of the name; "Local" would be the server's.
func location(name string) (*time.Location, bool) {
	if name == "" || name == "Local" {
		return nil, false
	}
	l, err := time.LoadLocation(name)
	return l, err == nil
}

// person is "Name <address>" of an organizer or attendee, or the one there is.
func person(p property) string {
	addr := strings.TrimSpace(p.value)
	if len(addr) > len("mailto:") && strings.EqualFold(addr[:len("mailto:")], "mailto:") {
		addr = addr[len("mailto:"):]
	}
	name := p.param("CN")
	switch {
	case name == "" || name == addr:
		return addr
	case addr == "":
		return name
	}
	return name + " <" + addr + ">"
}
