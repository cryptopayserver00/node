package utils

import (
	"fmt"
	"strconv"
	"strings"
)

// FormatPendingTx encodes an optional known block/slot height with the tx hash.
// Block-based sweepers already know the height; detail fetchers (e.g. Tron
// gettransactionbyid) often omit it, so we carry height through the pending queue.
func FormatPendingTx(blockHeight int64, hash string) string {
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return ""
	}
	if blockHeight > 0 {
		return fmt.Sprintf("%d:%s", blockHeight, hash)
	}
	return hash
}

// ParsePendingTx splits a pending-queue payload into height + hash.
// Legacy payloads are bare hashes (height 0).
func ParsePendingTx(payload string) (blockHeight int64, hash string) {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return 0, ""
	}
	parts := strings.SplitN(payload, ":", 2)
	if len(parts) == 2 {
		if h, err := strconv.ParseInt(parts[0], 10, 64); err == nil && h > 0 && strings.TrimSpace(parts[1]) != "" {
			return h, strings.TrimSpace(parts[1])
		}
	}
	return 0, payload
}
