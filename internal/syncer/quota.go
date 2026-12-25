package syncer

import "context"

// TransactionLimit adalah batas transaksi aktif per akun.
const TransactionLimit = 50_000

// quota menghitung transaksi aktif paling banyak sekali per push, lalu
// mengikuti perubahannya. Baris users terkunci, jadi tidak ada push lain yang
// mengubah jumlahnya.
type quota struct {
	limit   int64
	used    int64
	counted bool
}

// takeSlot mengambil satu tempat untuk transaksi baru atau yang dipulihkan.
func (s scope) takeSlot(ctx context.Context) (bool, error) {
	if !s.quota.counted {
		used, err := s.q.CountActiveTransactions(ctx, s.userID)
		if err != nil {
			return false, err
		}
		s.quota.used, s.quota.counted = used, true
	}
	if s.quota.used >= s.quota.limit {
		return false, nil
	}
	s.quota.used++
	return true, nil
}

// release dipanggil saat transaksi aktif dihapus.
func (q *quota) release() {
	// Kalau belum dihitung, penghitungan nanti sudah melihat penghapusannya.
	if q.counted {
		q.used--
	}
}
