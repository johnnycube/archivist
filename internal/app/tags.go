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
var ErrBadTags = errors.New("tags: at most 20 per event, each 1 to 64 bytes of text without commas or control characters")

// TagCount is one of a user's tags with the number of their events that
// carry it.
type TagCount struct {
	Tag    string
	Events int
}

// NormalizeTags is the one definition of what a tag is. A tag is compared
// without regard to case and surrounding white space: it is trimmed and
// lower-cased, runs of white space inside become one space. It is 1 to
// MaxTagBytes bytes of valid UTF-8 without control characters and without a
// comma (the separator of the tag filter). The result has no duplicates and
// is sorted; more than MaxTagsPerEvent, or one bad tag, is ErrBadTags — a
// set is refused whole, never cut.
func NormalizeTags(tags []string) ([]string, error) {
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		if !utf8.ValidString(raw) {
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
	if len(out) > MaxTagsPerEvent {
		return nil, ErrBadTags
	}
	slices.Sort(out)
	return out, nil
}

func badTagRune(r rune) bool { return r == ',' || unicode.IsControl(r) || r == utf8.RuneError }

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
