package utils

import "testing"

func TestFormatParsePendingTx(t *testing.T) {
	got := FormatPendingTx(12345, "abcd")
	if got != "12345:abcd" {
		t.Fatalf("format: %s", got)
	}
	h, hash := ParsePendingTx(got)
	if h != 12345 || hash != "abcd" {
		t.Fatalf("parse: %d %s", h, hash)
	}

	h, hash = ParsePendingTx("deadbeef")
	if h != 0 || hash != "deadbeef" {
		t.Fatalf("legacy parse: %d %s", h, hash)
	}

	h, hash = ParsePendingTx("0:nop")
	if h != 0 || hash != "0:nop" {
		t.Fatalf("zero height should stay legacy: %d %s", h, hash)
	}
}
