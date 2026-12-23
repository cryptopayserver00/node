package utils

import "errors"

// ErrNoMonitoredMatch marks a tx that parsed fine but moves no funds for any watched address.
// It is deterministic, so pending-tx workers ack it instead of retrying.
var ErrNoMonitoredMatch = errors.New("no monitored address matched")
