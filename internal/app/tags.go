package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The bounds of tags: a tag is a word or two, and an event has a handful.
const (
	MaxTagBytes     = 64
	MaxTagsPerEvent = 20
)

// ErrBadTags is a set of tags that breaks the rules of NormalizeTags.
var ErrBadTags = errors.New("tags: at most 20 per event, each 1 to 64 bytes of text without commas, control characters or invisible formatting characters")

// TagCount is one of a user's tags with the number of their events that
// carry it.
type TagCount struct {
	Tag    string
	Events int
}

// NormalizeTags is the one definition of what a tag is. A tag is compared
// without regard to case and surrounding white space: it is trimmed and
// lower-cased, runs of white space inside become one space. It is 1 to
// MaxTagBytes bytes of valid UTF-8 without a comma (the separator of the
// tag filter) and without control characters or the invisible format
// characters that are not part of writing (badTagRune). The result has no
// duplicates and is sorted; more than MaxTagsPerEvent, or one bad tag, is
// ErrBadTags — a set is refused whole, never cut.
func NormalizeTags(tags []string) ([]string, error) { return normalizeTagSet(tags, MaxTagsPerEvent) }

// MaxFilterTags bounds the tags of one filter (Query.Tags): more than an
// event can have, since the filter asks for any of them.
const MaxFilterTags = 100

// NormalizeTagFilter is NormalizeTags for the tags of a filter: the same
// tags, up to MaxFilterTags of them.
func NormalizeTagFilter(tags []string) ([]string, error) { return normalizeTagSet(tags, MaxFilterTags) }

func normalizeTagSet(tags []string, limit int) ([]string, error) {
	out := make([]string, 0, min(len(tags), limit+1))
	for _, raw := range tags {
		// Both bounds are checked before any work on the tag: a request
		// body can carry a hundred thousand of them, or one of a megabyte.
		if len(out) > limit || len(raw) > maxRawTagBytes || !utf8.ValidString(raw) {
			return nil, ErrBadTags
		}
		tag := strings.ToLower(strings.Join(strings.Fields(raw), " "))
		if tag == "" || len(tag) > MaxTagBytes || strings.ContainsFunc(tag, badTagRune) {
			return nil, ErrBadTags
		}
		if !slices.Contains(out, tag) {
			out = append(out, tag)
		}
	}
	if len(out) > limit {
		return nil, ErrBadTags
	}
	slices.Sort(out)
	return out, nil
}

// maxRawTagBytes is the most a tag may measure before it is normalized:
// room for white space around and inside it, not for a megabyte of it.
const maxRawTagBytes = 4 * MaxTagBytes

// badTagRune: the separator, control characters, and format characters —
// but for those that writing needs: the zero-width joiner and non-joiner
// (emoji sequences, Persian, Indic scripts) and the tag characters of flag
// emoji. What stays refused is the zero-width space, the byte order mark,
// the direction controls and the like. This keeps the worst out; it does
// not make every tag visible or every two tags look different.
func badTagRune(r rune) bool {
	switch {
	case r == ',' || r == utf8.RuneError || unicode.IsControl(r):
		return true
	case r == '\u200c' || r == '\u200d' || (r >= 0xE0020 && r <= 0xE007F):
		return false
	}
	return unicode.Is(unicode.Cf, r)
}

// Tags returns the user's tags with their event counts, by tag.
func (s TimelineService) Tags(ctx context.Context, userID string) ([]TagCount, error) {
	if s.Annotations == nil {
		return []TagCount{}, nil
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	tags, err := s.Annotations.Tags(ctx, userID)
	return tags, timedOut(ctx, err)
}
