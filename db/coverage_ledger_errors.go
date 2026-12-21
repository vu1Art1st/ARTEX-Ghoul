package db

import "errors"

// ErrCoverageInvalid rejects malformed record_coverage input.
var ErrCoverageInvalid = errors.New("invalid coverage ledger entry")
