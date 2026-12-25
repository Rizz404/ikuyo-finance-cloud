package server

import (
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/auth"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/syncer"
)

func (s *session) revisionOf(entity, id string) int64 {
	s.t.Helper()
	c, ok := s.snapshot()[entity+"/"+id]
	if !ok {
		s.t.Fatalf("%s %s tidak ada", entity, id)
	}
	return c.Revision
}

func (s *session) delete(entity, id string) int64 {
	s.t.Helper()
	return s.apply(remove(entity, id, s.revisionOf(entity, id)))
}

func TestTransactionRules(t *testing.T) {
	s := newSession(t)
	asset := s.newAsset()
	expense, income := s.newCategory("expense"), s.newCategory("income")
	data := txData(asset, expense)
	reject := func(field string, value any, code string) {
		t.Helper()
		s.reject(upsert("transaction", newID(), 0, with(data, field, value)), code)
	}

	reject("kind", "income", "invalid_data")
	reject("category_id", income, "invalid_data")
	reject("category_id", newID(), "missing_reference")
	reject("asset_id", newID(), "missing_reference")
	reject("amount_minor", 0, "invalid_data")
	reject("amount_minor", 1_000_000_000_000_001, "invalid_data")
	reject("to_asset_id", s.newAsset(), "invalid_data")
	reject("to_amount_minor", 1, "invalid_data")
	reject("recurring_item_id", newID(), "invalid_data")
	reject("scheduled_for", "2026-12-24T08:00", "invalid_data")
	reject("occurred_on", "2026-02-31", "invalid_data")
	reject("occurred_on", "0000-01-01", "invalid_data")
	reject("occurred_at", "2026-02-31T00:00:00Z", "invalid_data")
	reject("occurred_at", "2026-12-24T25:61:00Z", "invalid_data")
	reject("description", strings.Repeat("a", 501), "invalid_data")

	transfer := with(with(with(with(data, "kind", "transfer"), "category_id", nil),
		"to_asset_id", s.newAsset()), "to_amount_minor", 1)
	s.reject(upsert("transaction", newID(), 0, transfer), "not_supported")

	goneCategory := s.newCategory("expense")
	s.delete("category", goneCategory)
	reject("category_id", goneCategory, "deleted_reference")
	goneAsset := s.newAsset()
	s.delete("asset", goneAsset)
	reject("asset_id", goneAsset, "deleted_reference")

	// Aset dan kategori tertahan selama transaksinya aktif.
	id := newID()
	rev := s.apply(upsert("transaction", id, 0, with(with(data, "is_adjustment", true), "description", "rahasia")))
	s.reject(remove("asset", asset, s.revisionOf("asset", asset)), "in_use")
	s.reject(remove("category", expense, s.revisionOf("category", expense)), "in_use")
	s.reject(upsert("category", expense, s.revisionOf("category", expense), categoryData("K", "income", nil)), "in_use")

	s.apply(remove("transaction", id, rev))
	var description *string
	err := testDB.QueryRow(t.Context(), "SELECT description FROM transactions WHERE user_id = $1 AND id = $2", s.id, id).Scan(&description)
	if err != nil || description != nil {
		t.Fatalf("description = %v, err = %v", description, err)
	}

	// Memulihkan transaksi yang asetnya sudah dihapus ditolak.
	s.delete("asset", asset)
	s.reject(upsert("transaction", id, s.revisionOf("transaction", id), data), "deleted_reference")
}

// recurring menyiapkan item otomatis beserta pembuat transaksinya.
func (s *session) recurring() (item string, data func(scheduledFor string) (string, obj)) {
	s.t.Helper()
	asset := s.newAsset()
	item = newID()
	s.apply(upsert("recurring_item", item, 0, itemData(s.newGroup(), asset, nil)))
	return item, func(scheduledFor string) (string, obj) {
		body := with(with(txData(asset, nil), "recurring_item_id", item), "scheduled_for", scheduledFor)
		return syncer.RecurringTransactionID(item, scheduledFor), body
	}
}

func TestRecurringTransactionIDVectors(t *testing.T) {
	// Sama dengan contoh di docs/api-sync.md. Nilainya dihitung dengan
	// implementasi Dart terpisah, bukan dari fungsi yang diuji.
	for _, v := range []struct{ item, scheduledFor, id string }{
		{"01KD8V4T9M3C6X2R7YQZ5W1ABE", "2026-12-24T08:00", "5VM98JDD6MA1J2V5YHM9VS10K7"},
		{"01KD8V4T9M3C6X2R7YQZ5W1ABE", "2026-12-25T08:00", "5EZT2M8XFHDE6B96NAMTDGJ9HV"},
		{"01KD8V1N5S7H2J4K6M8P0Q3RTV", "2026-12-24T08:00", "40XYBW534G9PMXA449XQ60GPHE"},
		{"00000000000000000000000000", "2028-02-29T23:59", "4PD8FY9C6Q0SD8X3PG9ZR3CRDZ"},
	} {
		if got := syncer.RecurringTransactionID(v.item, v.scheduledFor); got != v.id {
			t.Errorf("%s %s = %q, mau %q", v.item, v.scheduledFor, got, v.id)
		}
	}
}

func TestRecurringTransactions(t *testing.T) {
	s := newSession(t)
	item, data := s.recurring()
	id, body := data("2026-12-24T08:00")

	s.reject(upsert("transaction", newID(), 0, body), "invalid_data")
	s.reject(upsert("transaction", id, 0, with(body, "scheduled_for", "2026-12-25T08:00")), "invalid_data")
	for _, broken := range []string{"2026-02-31T08:00", "2026-12-24T25:61", "2026-12-24T24:00"} {
		badID, bad := data(broken)
		s.reject(upsert("transaction", badID, 0, bad), "invalid_data")
	}
	missing := newID()
	s.reject(upsert("transaction", syncer.RecurringTransactionID(missing, "2026-12-24T08:00"), 0,
		with(body, "recurring_item_id", missing)), "missing_reference")

	// Item milik pengguna lain tidak bisa dirujuk.
	other := s.fixture.session()
	otherAsset := other.newAsset()
	other.reject(upsert("transaction", id, 0, with(body, "asset_id", otherAsset)), "missing_reference")

	rev := s.apply(upsert("transaction", id, 0, body))
	if got := s.snapshot()["transaction/"+id].Data; got["scheduled_for"] != "2026-12-24T08:00" || got["recurring_item_id"] != item {
		t.Fatalf("data = %v", got)
	}

	// Perangkat lain dengan isi berbeda, baik sebelum maupun sesudah dihapus.
	changed := with(with(body, "amount_minor", 999), "occurred_at", "2026-12-24T08:00:00+09:00")
	r := s.push(upsert("transaction", id, 0, changed))[0]
	if r.Status != "already_exists" || r.Server.Revision != rev || r.Server.Deleted {
		t.Fatalf("isi beda: %s", describe(r))
	}

	// Isi boleh diubah, asal jadwalnya tetap.
	rev = s.apply(upsert("transaction", id, rev, changed))
	s.reject(upsert("transaction", id, rev, with(with(body, "recurring_item_id", nil), "scheduled_for", nil)), "invalid_data")

	rev = s.apply(remove("transaction", id, rev))
	for _, content := range []obj{body, changed} {
		r = s.push(upsert("transaction", id, 0, content))[0]
		if r.Status != "already_exists" || !r.Server.Deleted || r.Server.Revision != rev {
			t.Fatalf("sudah dihapus: %s", describe(r))
		}
	}

	// Transaksi biasa tidak bisa dijadikan transaksi otomatis belakangan.
	lateID, late := data("2026-12-26T08:00")
	lateRev := s.apply(upsert("transaction", lateID, 0, with(with(late, "recurring_item_id", nil), "scheduled_for", nil)))
	s.reject(upsert("transaction", lateID, lateRev, late), "invalid_data")

	// Item dihapus: transaksi dari perangkat offline tetap diterima.
	s.delete("recurring_item", item)
	offlineID, offline := data("2026-12-27T08:00")
	offlineRev := s.apply(upsert("transaction", offlineID, 0, offline))
	s.apply(upsert("transaction", offlineID, offlineRev, with(offline, "amount_minor", 1)))
}

func TestSameScheduleFromTwoDevices(t *testing.T) {
	s := newSession(t)
	_, data := s.recurring()
	for day := 1; day <= 8; day++ {
		id, body := data(fmt.Sprintf("2027-01-%02dT08:00", day))
		requests := []string{
			pushBody(t, upsert("transaction", id, 0, body)),
			pushBody(t, upsert("transaction", id, 0, with(body, "amount_minor", 777))),
		}
		responses := concurrently(2, func(i int) *httptest.ResponseRecorder {
			return s.do("POST", "/v1/sync/push", s.bearer, requests[i])
		})
		a, b := decode[results](t, responses[0]).Results[0], decode[results](t, responses[1]).Results[0]
		if a.Status != "applied" {
			a, b = b, a
		}
		if a.Status != "applied" || b.Status != "already_exists" || b.Server.Revision != *a.Revision {
			t.Fatalf("%s / %s", describe(a), describe(b))
		}
	}
	if n := count(t, "transactions", s.id); n != 8 {
		t.Fatalf("transaksi = %d", n)
	}
}

func limitedSession(t *testing.T, limit int) *session {
	t.Helper()
	f := newFixture(t)
	logger := slog.New(slog.NewJSONHandler(f.logs, nil))
	f.handler = newWithLimit(testDB, auth.NewVerifier(f.project.Issuer, logger), logger, limit)
	return f.session()
}

func statuses(out []result) []string {
	got := make([]string, len(out))
	for i, r := range out {
		got[i] = r.Status
		if r.Status == "rejected" {
			got[i] = r.Code
		}
	}
	return got
}

func TestTransactionQuota(t *testing.T) {
	s := limitedSession(t, 3)
	asset := s.newAsset()
	data := txData(asset, nil)
	ids := []string{newID(), newID(), newID(), newID(), newID()}
	expect := func(out []result, want ...string) {
		t.Helper()
		if fmt.Sprint(statuses(out)) != fmt.Sprint(want) {
			t.Fatalf("hasil = %v, mau %v", statuses(out), want)
		}
	}
	used := func() int {
		t.Helper()
		me := s.me(s.do("GET", "/v1/me", s.bearer, ""))
		if me.TransactionLimit != 3 {
			t.Fatalf("limit = %d", me.TransactionLimit)
		}
		return me.TransactionCount
	}

	var batch []obj
	for _, id := range ids {
		batch = append(batch, upsert("transaction", id, 0, data))
	}
	first := s.push(batch...)
	expect(first, "applied", "applied", "applied", "quota_exceeded", "quota_exceeded")
	if used() != 3 || s.revision() != 4 {
		t.Fatalf("used=%d revision=%d", used(), s.revision())
	}

	// Saat penuh: pengiriman ulang, duplikat, dan ubah tetap jalan.
	expect(s.push(batch[0]), "applied")
	expect(s.push(upsert("transaction", ids[0], 0, data)), "already_exists")
	s.apply(upsert("transaction", ids[0], s.revisionOf("transaction", ids[0]), with(data, "amount_minor", 1)))
	s.reject(upsert("transaction", newID(), 0, data), "quota_exceeded")

	// Jenis data lain tidak ikut dibatasi.
	s.newAsset()

	// Hapus membuka tempat, pemulihan memakainya lagi.
	deleted := s.delete("transaction", ids[0])
	s.apply(upsert("transaction", ids[3], 0, data))
	s.reject(upsert("transaction", ids[0], deleted, data), "quota_exceeded")
	s.delete("transaction", ids[1])
	s.apply(upsert("transaction", ids[0], deleted, data))
	if used() != 3 {
		t.Fatalf("used = %d", used())
	}

	// Menghapus yang sudah dihapus tidak membuka tempat.
	out := s.push(
		remove("transaction", ids[1], s.revisionOf("transaction", ids[1])),
		upsert("transaction", newID(), 0, data),
	)
	expect(out, "applied", "quota_exceeded")

	// Dalam satu push: hitungan mengikuti hapus, tambah, dan penolakan lain.
	rev2, rev3 := s.revisionOf("transaction", ids[2]), s.revisionOf("transaction", ids[3])
	expect(s.push(
		remove("transaction", ids[2], rev2), // sebelum jumlah dihitung
		upsert("transaction", newID(), 0, with(data, "asset_id", newID())),
		upsert("transaction", newID(), 0, data),
		upsert("transaction", newID(), 0, data),
		remove("transaction", ids[3], rev3), // setelah jumlah dihitung
		upsert("transaction", newID(), 0, data),
		upsert("transaction", newID(), 0, data),
	), "applied", "missing_reference", "applied", "quota_exceeded", "applied", "applied", "quota_exceeded")
	if used() != 3 {
		t.Fatalf("used = %d", used())
	}
}

func TestTransactionQuotaConcurrentPushes(t *testing.T) {
	for range 5 {
		s := limitedSession(t, 3)
		data := txData(s.newAsset(), nil)
		bodies := make([]string, 4)
		for i := range bodies {
			bodies[i] = pushBody(t, upsert("transaction", newID(), 0, data), upsert("transaction", newID(), 0, data))
		}
		responses := concurrently(len(bodies), func(i int) *httptest.ResponseRecorder {
			return s.do("POST", "/v1/sync/push", s.bearer, bodies[i])
		})
		applied, refused := 0, 0
		for _, res := range responses {
			for _, r := range decode[results](t, res).Results {
				switch {
				case r.Status == "applied":
					applied++
				case r.Code == "quota_exceeded":
					refused++
				}
			}
		}
		if applied != 3 || refused != 5 || count(t, "transactions", s.id) != 3 {
			t.Fatalf("applied=%d refused=%d", applied, refused)
		}
	}
}
