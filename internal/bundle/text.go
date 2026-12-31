package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/johnnycube/archivist/internal/domain"
)

// maxRepeatedName bounds a name that each of many records repeats.
const maxRepeatedName = 512

// RepeatedName is the name of an array or a chat as each of its records repeats
// it. One that is too long for that keeps its beginning, and a hash of all of it
// to be another than those that begin the same.
func RepeatedName(name string) string {
	if len(name) <= maxRepeatedName {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return domain.TruncateUTF8(name, maxRepeatedName-2*8-1) + " " + hex.EncodeToString(sum[:8])
}

// maxTimeBytes is more than any way to write a time takes.
const maxTimeBytes = 128

var errNoTime = errors.New("too long for a time")

// ParseTime is time.Parse, but does not look at a text that is too long: the
// error of time.Parse holds several copies of it.
func ParseTime(layout, value string) (time.Time, error) {
	if len(value) > maxTimeBytes {
		return time.Time{}, errNoTime
	}
	return time.Parse(layout, value)
}
