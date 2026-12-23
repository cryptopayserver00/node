package core

import (
	"testing"
	"time"
)

func TestAddressWatchStartAccepts(t *testing.T) {
	since := time.Unix(1_700_000_000, 0)

	cases := []struct {
		name      string
		start     addressWatchStart
		height    int64
		blockTime int64
		want      bool
	}{
		{"height window: before", addressWatchStart{Height: 100, Since: since}, 99, since.Unix() + 3600, false},
		{"height window: at start", addressWatchStart{Height: 100, Since: since}, 100, 0, true},
		{"time window: before", addressWatchStart{Since: since}, 1, since.Unix() - 1, false},
		{"time window: at start", addressWatchStart{Since: since}, 1, since.Unix(), true},
		{"time window: unknown block time", addressWatchStart{Since: since}, 1, 0, true},
	}

	for _, tc := range cases {
		if got := tc.start.accepts(tc.height, tc.blockTime); got != tc.want {
			t.Errorf("%s: accepts(%d, %d) = %v, want %v", tc.name, tc.height, tc.blockTime, got, tc.want)
		}
	}
}
