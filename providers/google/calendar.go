package google

import (
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

// Calendar exports one iCalendar file per calendar ("Calendar/<name>.ics"):
// X-WR-CALNAME and X-WR-TIMEZONE, the time zones, then a VEVENT per
// appointment. A recurring one is a single VEVENT with an RRULE, dated at its
// first occurrence, plus one with a RECURRENCE-ID for every occurrence that was
// changed. Occurrences are not expanded: a rule may have no end.

var calendarDirs = []string{"calendar", "kalender", "agenda", "calendario", "google calendar", "google kalender"}

type calendarEx struct{}

func (calendarEx) Match(member string) bool {
	return stem(member, ".ics") != "" && anyDirIs(member, calendarDirs) && !inChatGroup(member)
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
	cr := newComponentReader(r, "VCALENDAR", func(line []byte) {
		if v, ok := propertyValue(line, "X-WR-CALNAME"); ok {
			calendar = v
		} else if v, ok := propertyValue(line, "X-WR-TIMEZONE"); ok {
			zone = v
		}
	})
	return cr.each(func(name string, data []byte) error {
		if name == "VTIMEZONE" { // the rules of a zone the events name
			return nil
		}
		payload, err := json.Marshal(calendarEntry{Calendar: calendar, Zone: zone, Name: name, Data: string(data)})
		if err != nil {
			return err
		}
		return emit(rec("calendar_entry", payload))
	})
}

// propertyValue is the value of a property without parameters.
func propertyValue(line []byte, name string) (string, bool) {
	k, v, ok := strings.Cut(strings.TrimRight(string(line), "\r\n"), ":")
	if !ok || !strings.EqualFold(k, name) {
		return "", false
	}
	return strings.NewReplacer(`\,`, ",", `\;`, ";", `\\`, `\`).Replace(v), true
}

func normalizeCalendarEntry(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	var e calendarEntry
	if err := json.Unmarshal(raw.Payload, &e); err != nil {
		return nil, err
	}
	if e.Name != "VEVENT" {
		return one(unknown(base, raw, "", nil)), nil
	}
	cal, err := ical.NewDecoder(strings.NewReader("BEGIN:VCALENDAR\r\n" + e.Data + "\r\nEND:VCALENDAR\r\n")).Decode()
	if err != nil {
		return nil, err
	}
	if len(cal.Children) != 1 {
		return nil, errors.New("not one calendar entry")
	}
	props := cal.Children[0].Props
	zone, err := time.LoadLocation(e.Zone)
	if err != nil {
		zone = time.UTC
	}

	ev := base
	ev.Type, ev.Category = "google.calendar.event", domain.CategoryOther
	ev.Title = firstNonEmpty(propText(props, ical.PropSummary), "Untitled event")
	ev.Body = propText(props, ical.PropDescription)
	start, allDay := calendarTime(props.Get(ical.PropDateTimeStart), zone)
	ev.OccurredAt = start
	if allDay {
		ev.Metadata["all_day"] = true
	}
	if start.IsZero() {
		meta(ev, "start", rawValue(props, ical.PropDateTimeStart))
	}
	if end, _ := calendarTime(props.Get(ical.PropDateTimeEnd), zone); !end.IsZero() {
		meta(ev, "end", end.Format(time.RFC3339))
	}
	calendar := firstNonEmpty(e.Calendar, strings.TrimSuffix(path.Base(raw.Member), path.Ext(raw.Member)))
	meta(ev, "calendar", calendar)
	calendarDetails(ev, props, zone)

	// The same appointment lies in every calendar it was put into; the changed
	// occurrences of a recurring one share its UID.
	uid := rawValue(props, ical.PropUID)
	if uid == "" {
		uid = short(e.Data)
	}
	ev.ExternalID = "g.calendar:" + short(calendar) + ":" + uid
	if occurrence := rawValue(props, ical.PropRecurrenceID); occurrence != "" {
		ev.ExternalID += ":" + occurrence
		meta(ev, "occurrence_of", uid)
	}
	return one(ev), nil
}

// calendarDetails adds where an appointment is, with whom and how often.
func calendarDetails(ev domain.Event, props ical.Props, zone *time.Location) {
	meta(ev, "location", propText(props, ical.PropLocation))
	meta(ev, "status", strings.ToLower(propText(props, ical.PropStatus)))
	meta(ev, "recurrence", rawValue(props, ical.PropRecurrenceRule))
	meta(ev, "url", rawValue(props, ical.PropURL))
	meta(ev, "conference", rawValue(props, "X-GOOGLE-CONFERENCE"))
	if t, _ := calendarTime(props.Get(ical.PropCreated), zone); !t.IsZero() {
		meta(ev, "created", t.Format(time.RFC3339))
	}
	if p := props.Get(ical.PropOrganizer); p != nil {
		meta(ev, "organizer", person(*p))
	}
	var attendees []string
	for _, p := range props.Values(ical.PropAttendee) {
		if who := person(p); who != "" {
			attendees = append(attendees, who)
		}
	}
	if len(attendees) > 0 {
		metaAny(ev, "attendees", attendees)
	}
}

// calendarTime reads a DATE or DATE-TIME. A time in a zone nobody knows is
// taken to be in the calendar's; a day begins at the calendar's midnight.
func calendarTime(p *ical.Prop, zone *time.Location) (t time.Time, allDay bool) {
	if p == nil {
		return time.Time{}, false
	}
	allDay = len(p.Value) == len("20060102")
	t, err := p.DateTime(zone)
	if err != nil {
		if t, err = time.ParseInLocation("20060102T150405", p.Value, zone); err != nil {
			return time.Time{}, false
		}
	}
	return t.UTC(), allDay
}

func propText(props ical.Props, name string) string {
	p := props.Get(name)
	if p == nil {
		return ""
	}
	if s, err := p.Text(); err == nil {
		return s
	}
	return p.Value
}

func rawValue(props ical.Props, name string) string {
	if p := props.Get(name); p != nil {
		return p.Value
	}
	return ""
}

// person is "Name <address>" of an organizer or attendee, or the one there is.
func person(p ical.Prop) string {
	addr := p.Value
	if len(addr) > len("mailto:") && strings.EqualFold(addr[:len("mailto:")], "mailto:") {
		addr = addr[len("mailto:"):]
	}
	name := p.Params.Get(ical.ParamCommonName)
	switch {
	case name == "" || name == addr:
		return addr
	case addr == "":
		return name
	}
	return name + " <" + addr + ">"
}
