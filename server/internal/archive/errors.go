package archive

import (
	"errors"
	"fmt"
	"strconv"
)

// Rejection is returned when an archive breaks one of the validation rules,
// as opposed to an I/O or cancellation error. Its message names the rule and,
// when one entry is at fault, that entry, so uploaders can fix the archive.
type Rejection struct {
	Entry  string
	Reason string
}

func (r *Rejection) Error() string {
	if r.Entry == "" {
		return r.Reason
	}
	entry := `"` + r.Entry + `"`
	if !strconv.CanBackquote(r.Entry) {
		entry = strconv.Quote(r.Entry)
	}
	return entry + ": " + r.Reason
}

// AsRejection reports whether err is a validation rejection.
func AsRejection(err error) (*Rejection, bool) {
	var rejection *Rejection
	ok := errors.As(err, &rejection)
	return rejection, ok
}

func invalid(reason string) error {
	return &Rejection{Reason: reason}
}

func rejectEntry(entry, format string, args ...any) error {
	return &Rejection{Entry: entry, Reason: fmt.Sprintf(format, args...)}
}
