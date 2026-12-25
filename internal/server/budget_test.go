package server

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/syncer"
)

func TestBudgetRules(t *testing.T) {
	s := newSession(t)
	category := s.newCategory("expense")
	data := budgetData(category)
	reject := func(body obj, code string) {
		t.Helper()
		s.reject(upsert("budget", newID(), 0, body), code)
	}
	custom := with(data, "period", "custom")

	reject(custom, "invalid_data")
	reject(with(custom, "start_on", "2026-12-01"), "invalid_data")
	reject(with(custom, "end_on", "2026-12-31"), "invalid_data")
	reject(with(with(custom, "start_on", "2026-12-31"), "end_on", "2026-12-01"), "invalid_data")
	reject(with(with(data, "start_on", "2026-12-31"), "end_on", "2026-12-01"), "invalid_data")
	reject(with(with(custom, "start_on", "2026-02-31"), "end_on", "2026-12-01"), "invalid_data")
	reject(with(data, "start_on", "0000-01-01"), "invalid_data")
	reject(with(data, "end_on", "2026-13-01"), "invalid_data")
	reject(with(data, "amount_minor", 0), "invalid_data")
	reject(with(data, "currency", "XXX"), "invalid_data")
	reject(with(data, "period", "daily"), "invalid_data")
	reject(with(data, "category_id", newID()), "missing_reference")
	income := s.newCategory("income")
	reject(with(data, "category_id", income), "invalid_data")

	id := newID()
	full := with(with(custom, "start_on", "2026-12-01"), "end_on", "2026-12-01")
	rev := s.apply(upsert("budget", id, 0, full))
	got := s.snapshot()["budget/"+id].Data
	if got["start_on"] != "2026-12-01" || got["end_on"] != "2026-12-01" || got["period"] != "custom" {
		t.Fatalf("data = %v", got)
	}

	// Anggaran yang sudah ada juga tidak bisa dipindah ke kategori pemasukan.
	s.reject(upsert("budget", id, rev, with(full, "category_id", income)), "invalid_data")

	// Anggaran aktif menahan kategorinya.
	categoryRev := s.revisionOf("category", category)
	s.reject(remove("category", category, categoryRev), "in_use")
	s.reject(upsert("category", category, categoryRev, categoryData("K", "income", nil)), "in_use")

	rev = s.apply(remove("budget", id, rev))
	s.apply(remove("category", category, categoryRev))
	reject(data, "deleted_reference")
	s.reject(upsert("budget", id, rev, full), "deleted_reference")
}

// Semua jenis data tercampur, dengan sebagian diubah dan dihapus.
func TestPullPagingAllKinds(t *testing.T) {
	s := newSession(t)
	type saved struct {
		kind kind
		id   string
		data func(int) obj
		rev  int64
	}
	var all []saved
	for round := range 3 {
		for _, k := range kinds {
			data := k.prepare(s)
			id := newID()
			all = append(all, saved{k, id, data, s.apply(upsert(k.entity, id, 0, data(round)))})
		}
	}
	for i, item := range all {
		switch i % 3 {
		case 0:
			s.apply(upsert(item.kind.entity, item.id, item.rev, item.data(9)))
		case 1:
			s.apply(remove(item.kind.entity, item.id, item.rev))
		}
	}

	whole := s.snapshot()
	matchesContract(t, whole)
	seen := map[string]int{}
	for _, c := range whole {
		seen[c.Entity]++
	}
	if len(seen) != 6 {
		t.Fatalf("jenis = %v", seen)
	}
	for _, limit := range []int{1, 2, 3, 7, len(whole) - 1, len(whole), len(whole) + 1} {
		if got := s.snapshotBy(limit); !reflect.DeepEqual(got, whole) {
			t.Fatalf("limit %d berbeda", limit)
		}
	}
}

// Apa pun isinya, satu perubahan hanya boleh diterima atau ditolak sendiri.
// Kalau ada CHECK, UNIQUE, atau foreign key yang tidak diperiksa di Go, seluruh
// request akan dibalas 500.
func TestNoValueAbortsTheRequest(t *testing.T) {
	s := newSession(t)
	asset, category := s.newAsset(), s.newCategory("expense")
	parent := s.newCategory("expense")
	group := s.newGroup()
	item := newID()
	s.apply(upsert("recurring_item", item, 0, itemData(group, asset, category)))

	values := []any{
		nil, "", " ", "x", "a\x00b", strings.Repeat("a", 101), strings.Repeat("a", 501),
		0, -1, 1, 2, 13, 1.5, json.Number("1e3"), json.Number("1000000000000001"), json.Number("9223372036854775807"),
		true, []any{}, obj{},
		"0000-01-01", "2026-02-31", "9999-12-31", "9999-12-31T23:59:59-12:00", "2026-12-24T25:61", "2026-12-24T08:00",
		newID(), asset, category, parent, group, item,
		"transfer", "income", "custom", "XXX",
	}
	bases := []struct {
		entity string
		data   obj
	}{
		{"asset", assetData("A")},
		{"category", categoryData("K", "expense", parent)},
		{"recurring_group", with(with(groupData("G"), "start_on", "2026-12-01"), "end_on", "2026-12-31")},
		{"recurring_item", itemData(group, asset, category)},
		{"transaction", txData(asset, category)},
		{"transaction", with(with(txData(asset, category), "recurring_item_id", item), "scheduled_for", "2027-01-01T08:00")},
		{"budget", budgetData(category)},
		{"budget", with(with(with(budgetData(category), "period", "custom"), "start_on", "2026-12-01"), "end_on", "2026-12-31")},
	}
	// ID transaksi otomatis mengikuti rumus supaya lolos sampai database.
	idFor := func(data obj) string {
		from, okItem := data["recurring_item_id"].(string)
		at, okAt := data["scheduled_for"].(string)
		if okItem && okAt {
			return syncer.RecurringTransactionID(from, at)
		}
		return newID()
	}

	for _, base := range bases {
		var created []obj
		for field := range base.data {
			for _, value := range values {
				data := with(base.data, field, value)
				created = append(created, upsert(base.entity, idFor(data), 0, data))
			}
		}
		for len(created) > 0 {
			n := min(len(created), 100)
			s.push(created[:n]...)
			created = created[n:]
		}

		// Jalur ubah: satu baris yang sama diubah berkali-kali.
		data := base.data
		if base.data["scheduled_for"] != nil {
			data = with(data, "scheduled_for", "2028-01-01T08:00")
		}
		id := idFor(data)
		rev := s.apply(upsert(base.entity, id, 0, data))
		for field := range data {
			for _, value := range append(values, id) {
				r := s.push(upsert(base.entity, id, rev, with(data, field, value)))[0]
				switch r.Status {
				case "applied":
					rev = *r.Revision
				case "rejected":
				default:
					t.Fatalf("%s %s=%v: %s", base.entity, field, value, describe(r))
				}
			}
		}
		s.apply(remove(base.entity, id, rev))
	}
}
