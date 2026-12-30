package observe

import "errors"

// ErrUnavailable reports that helper-backed observe data is unavailable.
var ErrUnavailable = errors.New("observe data is unavailable")
