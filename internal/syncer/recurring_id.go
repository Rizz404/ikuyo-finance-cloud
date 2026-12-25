package syncer

import (
	"crypto/sha256"
	"encoding/binary"
)

const (
	recurringIDPrefix = "ikuyo-recurring-v1:"
	crockford         = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

// RecurringTransactionID adalah ID tetap transaksi otomatis, sehingga dua
// perangkat yang menjalankan jadwal yang sama membuat ID yang sama. Rumusnya
// ada di docs/api-sync.md dan harus sama persis dengan client.
func RecurringTransactionID(itemID, scheduledFor string) string {
	sum := sha256.Sum256([]byte(recurringIDPrefix + itemID + ":" + scheduledFor))
	// 128 bit pertama, ditulis seperti ULID: 26 karakter Crockford base32.
	high, low := binary.BigEndian.Uint64(sum[:8]), binary.BigEndian.Uint64(sum[8:16])
	var id [26]byte
	for i := len(id) - 1; i >= 0; i-- {
		id[i] = crockford[low&31]
		low = low>>5 | high<<59
		high >>= 5
	}
	return string(id[:])
}
