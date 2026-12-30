package google

import (
	"errors"
	"io"
	"slices"
	"strings"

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
	if name == "" && len(emails)+len(phones) == 0 {
		return nil, errors.New("a contact without a name, an address or a number")
	}
	ev := base
	ev.Type, ev.Category = "google.contacts.contact", domain.CategoryConnection
	ev.Title = firstNonEmpty(name, strings.Join(emails, ", "), strings.Join(phones, ", "))
	ev.Body = strings.Join(card.texts("NOTE"), "\n\n")
	metaList(ev, "emails", emails)
	metaList(ev, "phones", phones)
	metaList(ev, "urls", card.texts("URL"))
	metaList(ev, "chat", card.texts("IMPP"))
	metaList(ev, "addresses", addresses(card))
	metaList(ev, "labels", labels(card))
	meta(ev, "organization", org)
	meta(ev, "job_title", card.text("TITLE"))
	meta(ev, "nickname", card.text("NICKNAME"))
	meta(ev, "birthday", card.raw("BDAY"))
	if photo := card.text("PHOTO"); strings.HasPrefix(photo, "https://") {
		meta(ev, "photo", photo)
	} else if photo != "" {
		metaAny(ev, "photo_bytes", len(photo)) // the picture itself, in the archive only
	}
	ev.ExternalID = "g.contact:" + firstNonEmpty(card.raw("UID"), contactID(string(raw.Payload), name, emails, phones))
	return one(ev), nil
}

// contactID stands in for the id the file does not have: who the contact is, by
// what one would call them. A name alone is not enough — two contacts may have
// it — so the rest of the card counts then, but for the link to the picture,
// which is not the same in every export.
func contactID(card, name string, emails, phones []string) string {
	id := append([]string{name}, append(sorted(emails), sorted(phones)...)...)
	if len(emails)+len(phones) == 0 {
		for line := range strings.Lines(card) {
			if name, _, _ := parseProperty(line); name != "PHOTO" && name != "REV" && name != "PRODID" {
				id = append(id, line)
			}
		}
	}
	return short(strings.Join(id, "\x00"))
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

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}
