package google

import (
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

// Contacts exports a vCard file per label ("Contacts/All Contacts/All
// Contacts.vcf", "Contacts/My Contacts/…"), so most contacts are in several,
// byte for byte the same: the importer counts those as duplicates. A card has
// no date and no id.

var contactDirs = []string{"contacts", "kontakte", "contactos", "contatti", "contacten", "contatos", "google contacts", "google kontakte"}

type contactsEx struct{}

func (contactsEx) Match(member string) bool {
	return stem(member, ".vcf") != "" && productDirIs(member, contactDirs)
}

func (contactsEx) Extract(_ string, r io.Reader, emit func(provider.RawRecord) error) error {
	cards := 0
	cr := newComponentReader(r, "", nil)
	stray, err := cr.each(func(c component) error {
		cards++
		if !c.whole || c.name != "VCARD" {
			return emit(rec("contact_unread", unreadComponent(c.data)))
		}
		return emit(rec("contact", c.data))
	})
	if err != nil || (cards > 0 && stray == nil) {
		return err
	}
	return emit(rec("contact_unread", unreadComponent(stray)))
}

func normalizeContact(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	card, err := parseComponent(string(raw.Payload))
	if err != nil {
		return nil, err
	}
	emails, phones := card.texts("EMAIL"), card.texts("TEL")
	org := joinParts(card.first("ORG").value)
	name := firstNonEmpty(card.text("FN"), nameOf(card), card.text("NICKNAME"), org)
	places, notes := addresses(card), card.texts("NOTE")
	ev := base
	ev.Type, ev.Category = "google.contacts.contact", domain.CategoryConnection
	ev.Title = firstNonEmpty(name, strings.Join(emails, ", "), strings.Join(phones, ", "), strings.Join(places, "; "), "Unnamed contact")
	ev.Body = strings.Join(notes, "\n\n")
	kinds := kindsOf(card)
	for key, name := range map[string]string{"emails": "EMAIL", "phones": "TEL", "urls": "URL", "chat": "IMPP"} {
		metaList(ev, key, withKind(card[name], kinds, textValue))
	}
	metaList(ev, "addresses", withKind(card["ADR"], kinds, joinParts))
	metaList(ev, "labels", labels(card))
	metaList(ev, "other", otherLines(string(raw.Payload)))
	meta(ev, "organization", org)
	meta(ev, "job_title", card.text("TITLE"))
	meta(ev, "nickname", card.text("NICKNAME"))
	meta(ev, "birthday", card.raw("BDAY"))
	if photo := card.text("PHOTO"); strings.HasPrefix(photo, "https://") || strings.HasPrefix(photo, "http://") {
		meta(ev, "photo", photo)
	} else if photo != "" {
		metaAny(ev, "photo_in_archive", true) // the picture itself
	}
	if name+ev.Body == "" && len(ev.Metadata) == 0 {
		return nil, errors.New("a contact that says nothing")
	}
	uid := card.raw("UID")
	if uid == "" || !utf8.ValidString(uid) { // the store would make damaged ids alike
		uid = contactID(string(raw.Payload))
	}
	ev.ExternalID = "g.contact:" + uid
	return one(ev), nil
}

// contactID stands in for the id the file does not have: all the card says, as
// two contacts may share a name and a number. Left out is what may differ
// between exports, or between the files of one, while the contact is the same.
// (A contact that was edited between two exports is there twice for that:
// better than one that is missing.)
func contactID(card string) string {
	var id strings.Builder
	for line := range strings.Lines(card) {
		switch name, _, _ := parseProperty(line); name {
		case "PHOTO", "REV", "PRODID", "CATEGORIES":
		default:
			id.WriteString(line)
		}
	}
	return short(id.String())
}

// Of the fields an event shows, these with all their values (N only makes up for
// a missing FN), those only once.
var (
	listedContactFields = []string{"BEGIN", "END", "VERSION", "PRODID", "REV", "N", "EMAIL", "TEL", "IMPP", "URL", "ADR", "CATEGORIES", "NOTE"}
	singleContactFields = []string{"UID", "FN", "NICKNAME", "ORG", "TITLE", "BDAY", "PHOTO"}
)

// otherLines are the lines of a card nothing else shows (custom fields,
// relations), as they are written. The name of a number (kindsOf) is among
// them, as it may be that of a field only this list has.
func otherLines(card string) []string {
	var out []string
	shown := map[string]bool{}
	for line := range strings.Lines(card) {
		line = strings.TrimSpace(line)
		name, p, _ := parseProperty(line)
		switch {
		case line == "" || contains(listedContactFields, name):
		case contains(singleContactFields, name) && (!shown[name] || strings.TrimSpace(p.value) == ""):
			shown[name] = shown[name] || strings.TrimSpace(p.value) != ""
		default:
			out = append(out, clip(line, 1000)) // a key or a logo is no reason to lose the rest
		}
	}
	return out
}

// kindsOf are the names people gave to a number or an address of their own:
// "item1.X-ABLabel:Boat" is that of the "item1.TEL" beside it.
func kindsOf(card properties) map[string]string {
	kinds := map[string]string{}
	for _, p := range card["X-ABLABEL"] {
		if p.group != "" {
			// The names the app offers are written _$!<Home>!$_.
			// Bounded, as any number of lines may be in the group and each
			// gets the name.
			kinds[p.group] = clip(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(textValue(p.value)), "_$!<"), ">!$_"), 100)
		}
	}
	return kinds
}

// withKind are the values, each once, with what kind each is: "+49 30 1 (work)".
func withKind(ps []property, kinds map[string]string, text func(string) string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range ps {
		v := strings.TrimSpace(text(p.value))
		if v == "" {
			continue
		}
		if k := kindOf(p, kinds); k != "" {
			v += " (" + k + ")"
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func kindOf(p property, kinds map[string]string) string {
	var is []string
	for _, t := range strings.Split(strings.ToLower(strings.Join(append(p.all("TYPE"), p.all("X-SERVICE-TYPE")...), ",")), ",") {
		if t = strings.Trim(t, ` "`); t != "" && t != "internet" && t != "voice" { // every address, every number
			is = append(is, t)
		}
	}
	if k := kinds[p.group]; k != "" {
		is = append(is, k)
	}
	return strings.Join(is, ", ")
}

// nameOf puts the parts of N (family; given; further; prefix; suffix) in the
// order they are said.
func nameOf(card properties) string {
	parts := append(textParts(card.first("N").value, ';'), "", "", "", "", "")
	return strings.Join(strings.Fields(strings.Join([]string{parts[3], parts[1], parts[2], parts[0], parts[4]}, " ")), " ")
}

func labels(card properties) []string {
	var out []string
	for _, p := range card["CATEGORIES"] {
		for _, l := range textParts(p.value, ',') {
			if l != "" {
				out = append(out, l)
			}
		}
	}
	return out
}

func addresses(card properties) []string {
	var out []string
	for _, p := range card["ADR"] {
		if a := joinParts(p.value); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// joinParts writes a value of several parts (an address) in one line.
func joinParts(value string) string {
	var parts []string
	for _, p := range textParts(value, ';') {
		if p != "" {
			parts = append(parts, strings.ReplaceAll(p, "\n", " "))
		}
	}
	return strings.Join(parts, ", ")
}
