package google

import (
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/emersion/go-vcard"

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
	return stem(member, ".vcf") != "" && anyDirIs(member, contactDirs) && !inChatGroup(member)
}

func (contactsEx) Extract(_ string, r io.Reader, emit func(provider.RawRecord) error) error {
	return newComponentReader(r, "", nil).each(func(_ string, data []byte) error {
		return emit(rec("contact", data))
	})
}

func normalizeContact(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	card, err := vcard.NewDecoder(strings.NewReader(string(raw.Payload) + "\r\n")).Decode()
	if err != nil {
		return nil, err
	}
	emails, phones := cardValues(card, vcard.FieldEmail), cardValues(card, vcard.FieldTelephone)
	org := strings.Trim(strings.ReplaceAll(card.PreferredValue(vcard.FieldOrganization), ";", ", "), ", ")
	name := firstNonEmpty(strings.TrimSpace(card.PreferredValue(vcard.FieldFormattedName)), nameOf(card), card.PreferredValue(vcard.FieldNickname), org)
	if name == "" && len(emails)+len(phones) == 0 {
		return nil, errors.New("a contact without a name, an address or a number")
	}
	ev := base
	ev.Type, ev.Category = "google.contacts.contact", domain.CategoryConnection
	ev.Title = firstNonEmpty(name, strings.Join(emails, ", "), strings.Join(phones, ", "))
	ev.Body = strings.Join(cardValues(card, vcard.FieldNote), "\n\n")
	for key, values := range map[string][]string{
		"emails": emails, "phones": phones, "urls": cardValues(card, vcard.FieldURL), "labels": cardValues(card, vcard.FieldCategories),
		"addresses": addresses(card),
	} {
		if len(values) > 0 {
			metaAny(ev, key, values)
		}
	}
	meta(ev, "organization", org)
	meta(ev, "job_title", card.PreferredValue(vcard.FieldTitle))
	meta(ev, "nickname", card.PreferredValue(vcard.FieldNickname))
	meta(ev, "birthday", card.PreferredValue(vcard.FieldBirthday))
	if photo := card.PreferredValue(vcard.FieldPhoto); strings.HasPrefix(photo, "https://") {
		meta(ev, "photo", photo)
	} else if photo != "" {
		metaAny(ev, "photo_bytes", len(photo)) // the picture itself, in the archive only
	}

	// No id in the file: who the contact is, by what one would call them.
	id := []string{name}
	id = append(id, sorted(emails)...)
	id = append(id, sorted(phones)...)
	ev.ExternalID = "g.contact:" + firstNonEmpty(card.Value(vcard.FieldUID), short(strings.Join(id, "\x00")))
	return one(ev), nil
}

func cardValues(card vcard.Card, field string) []string {
	var out []string
	for _, v := range card.Values(field) {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func nameOf(card vcard.Card) string {
	n := card.Name()
	if n == nil {
		return ""
	}
	return strings.Join(strings.Fields(strings.Join([]string{n.HonorificPrefix, n.GivenName, n.AdditionalName, n.FamilyName, n.HonorificSuffix}, " ")), " ")
}

func addresses(card vcard.Card) []string {
	var out []string
	for _, v := range cardValues(card, vcard.FieldAddress) {
		var parts []string
		for _, p := range strings.Split(v, ";") {
			if p = strings.TrimSpace(strings.ReplaceAll(p, "\n", " ")); p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) > 0 {
			out = append(out, strings.Join(parts, ", "))
		}
	}
	return out
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}
