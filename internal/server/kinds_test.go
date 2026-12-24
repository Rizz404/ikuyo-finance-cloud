package server

import (
	"context"
	"fmt"
	"maps"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// kind adalah satu jenis data untuk skenario yang berlaku bagi semuanya.
type kind struct {
	entity string
	// field membedakan satu versi dari versi lain.
	field string
	// refs adalah field yang menunjuk ke data lain.
	refs []string
	// prepare membuat data yang dirujuk, lalu mengembalikan pembuat isi.
	prepare func(s *session) func(version int) obj
}

func versioned(data obj, field string) func(int) obj {
	return func(version int) obj { return with(data, field, fmt.Sprintf("versi %d", version)) }
}

var kinds = []kind{
	{entity: "asset", field: "name", prepare: func(*session) func(int) obj {
		return versioned(assetData(""), "name")
	}},
	{entity: "category", field: "name", refs: []string{"parent_id"}, prepare: func(s *session) func(int) obj {
		return versioned(categoryData("", "expense", s.newCategory("expense")), "name")
	}},
	{entity: "recurring_group", field: "name", prepare: func(*session) func(int) obj {
		return versioned(groupData(""), "name")
	}},
	{entity: "recurring_item", field: "description", refs: []string{"group_id", "asset_id", "category_id"}, prepare: func(s *session) func(int) obj {
		return versioned(itemData(s.newGroup(), s.newAsset(), s.newCategory("expense")), "description")
	}},
	{entity: "transaction", field: "description", refs: []string{"asset_id", "category_id"}, prepare: func(s *session) func(int) obj {
		return versioned(txData(s.newAsset(), s.newCategory("expense")), "description")
	}},
	{entity: "budget", field: "amount_minor", refs: []string{"category_id"}, prepare: func(s *session) func(int) obj {
		data := budgetData(s.newCategory("expense"))
		return func(version int) obj { return with(data, "amount_minor", 1000+version) }
	}},
}

func budgetData(category string) obj {
	return obj{"category_id": category, "currency": "IDR", "amount_minor": 500000, "period": "monthly",
		"start_on": nil, "end_on": nil, "created_at": "2026-12-24T00:31:10+07:00"}
}

// equalField membandingkan nilai kiriman dengan nilai hasil decode JSON.
func equalField(got, want any) bool { return fmt.Sprint(got) == fmt.Sprint(want) }

func txData(asset string, category any) obj {
	return obj{"kind": "expense", "asset_id": asset, "amount_minor": 15000, "to_asset_id": nil,
		"to_amount_minor": nil, "category_id": category, "is_adjustment": false,
		"occurred_at": "2026-12-24T00:30:00+07:00", "occurred_on": "2026-12-24", "description": nil,
		"recurring_item_id": nil, "scheduled_for": nil, "created_at": "2026-12-24T00:31:10+07:00"}
}

func (s *session) newAsset() string {
	s.t.Helper()
	id := newID()
	s.apply(upsert("asset", id, 0, assetData("A")))
	return id
}

func (s *session) newCategory(entryKind string) string {
	s.t.Helper()
	id := newID()
	s.apply(upsert("category", id, 0, categoryData("K", entryKind, nil)))
	return id
}

func (s *session) newGroup() string {
	s.t.Helper()
	id := newID()
	s.apply(upsert("recurring_group", id, 0, groupData("G")))
	return id
}

func groupData(name string) obj {
	return obj{"name": name, "description": nil, "is_active": true, "is_paused": false,
		"pause_start_at": nil, "pause_end_at": nil, "frequency": "monthly", "schedule_time": "08:00",
		"day_of_week": nil, "day_of_month": 25, "month_of_year": nil, "interval_days": 1,
		"active_days_mask": 0, "start_on": "2026-12-01", "end_on": nil,
		"effective_from": "2026-12-01T08:00", "created_at": "2026-12-24T00:31:10+07:00"}
}

func itemData(group, asset string, category any) obj {
	return obj{"group_id": group, "asset_id": asset, "category_id": category, "kind": "expense",
		"amount_minor": 15000, "description": nil, "is_active": true, "sort_order": 0,
		"created_at": "2026-12-24T00:31:10+07:00"}
}

// forEachKind menjalankan skenario pada pengguna baru untuk tiap jenis data.
func forEachKind(t *testing.T, run func(t *testing.T, s *session, k kind)) {
	for _, k := range kinds {
		t.Run(k.entity, func(t *testing.T) {
			run(t, newSession(t), k)
		})
	}
}

func TestEveryKindRetry(t *testing.T) {
	forEachKind(t, func(t *testing.T, s *session, k kind) {
		data := k.prepare(s)
		id := newID()
		base := s.revision()
		created := upsert(k.entity, id, 0, data(1))
		body := pushBody(t, created,
			upsert(k.entity, id, base+1, data(2)),
			remove(k.entity, id, base+2))

		responses := concurrently(8, func(int) *httptest.ResponseRecorder {
			return s.do("POST", "/v1/sync/push", s.bearer, body)
		})
		first := decode[results](t, responses[0])
		for i, r := range first.Results {
			if r.Status != "applied" || *r.Revision != base+int64(i)+1 {
				t.Fatalf("hasil %d: %s", i, describe(r))
			}
		}
		state := s.snapshot()
		for _, res := range append(responses, s.do("POST", "/v1/sync/push", s.bearer, body)) {
			if got := decode[results](t, res); !reflect.DeepEqual(got, first) {
				t.Fatalf("pengiriman ulang berbeda: %s", res.Body)
			}
		}
		if s.revision() != base+3 || !reflect.DeepEqual(state, s.snapshot()) {
			t.Fatal("data berubah karena pengiriman ulang")
		}
		s.reject(with(created, "data", data(9)), "mutation_reused")
	})
}

func TestEveryKindConflict(t *testing.T) {
	forEachKind(t, func(t *testing.T, s *session, k kind) {
		data := k.prepare(s)
		for range 3 {
			id := newID()
			base := s.apply(upsert(k.entity, id, 0, data(0)))
			bodies := []string{
				pushBody(t, upsert(k.entity, id, base, data(1))),
				pushBody(t, upsert(k.entity, id, base, data(2))),
			}
			responses := concurrently(2, func(i int) *httptest.ResponseRecorder {
				return s.do("POST", "/v1/sync/push", s.bearer, bodies[i])
			})
			a, b := decode[results](t, responses[0]).Results[0], decode[results](t, responses[1]).Results[0]
			winner := 1
			if a.Status != "applied" {
				a, b, winner = b, a, 2
			}
			if a.Status != "applied" || b.Status != "conflict" || b.Revision != nil || b.Server == nil {
				t.Fatalf("%s / %s", describe(a), describe(b))
			}
			server := *b.Server
			if server.Entity != k.entity || server.ID != id || server.Deleted || server.Revision != *a.Revision ||
				!equalField(server.Data[k.field], data(winner)[k.field]) {
				t.Fatalf("versi server: %s", describe(b))
			}
			if got := s.snapshot()[k.entity+"/"+id]; !reflect.DeepEqual(got, server) {
				t.Fatalf("versi server berbeda dari pull: %v != %v", got, server)
			}
			// "Pakai versi perangkat ini" memakai revisi server.
			s.apply(upsert(k.entity, id, server.Revision, data(3)))
		}
	})
}

func TestEveryKindEditVersusDelete(t *testing.T) {
	forEachKind(t, func(t *testing.T, s *session, k kind) {
		data := k.prepare(s)

		// Ubah dulu, lalu hapus dari perangkat yang belum tahu.
		id := newID()
		base := s.apply(upsert(k.entity, id, 0, data(0)))
		edited := s.apply(upsert(k.entity, id, base, data(1)))
		r := s.push(remove(k.entity, id, base))[0]
		if r.Status != "conflict" || r.Server.Deleted || r.Server.Revision != edited || !equalField(r.Server.Data[k.field], data(1)[k.field]) {
			t.Fatalf("hapus lawan ubah: %s", describe(r))
		}

		// Hapus dulu, lalu ubah dari perangkat yang belum tahu.
		id = newID()
		base = s.apply(upsert(k.entity, id, 0, data(0)))
		deleted := s.apply(remove(k.entity, id, base))
		r = s.push(upsert(k.entity, id, base, data(1)))[0]
		if r.Status != "conflict" || !r.Server.Deleted || r.Server.Data != nil || r.Server.Revision != deleted {
			t.Fatalf("ubah lawan hapus: %s", describe(r))
		}
		if r := s.push(remove(k.entity, id, base))[0]; r.Status != "conflict" {
			t.Fatalf("hapus lawan hapus: %s", describe(r))
		}
		if r := s.push(remove(k.entity, id, 0))[0]; r.Status != "already_exists" || !r.Server.Deleted {
			t.Fatalf("hapus ulang: %s", describe(r))
		}
		if r := s.push(upsert(k.entity, id, 0, data(0)))[0]; r.Status != "conflict" || !r.Server.Deleted {
			t.Fatalf("buat ulang: %s", describe(r))
		}

		restored := s.apply(upsert(k.entity, id, deleted, data(2)))
		if got := s.snapshot()[k.entity+"/"+id]; got.Deleted || got.Revision != restored || !equalField(got.Data[k.field], data(2)[k.field]) {
			t.Fatalf("pulihkan: %v", got)
		}
	})
}

func TestEveryKindExistingAndMissingIDs(t *testing.T) {
	forEachKind(t, func(t *testing.T, s *session, k kind) {
		data := k.prepare(s)
		id := newID()
		rev := s.apply(upsert(k.entity, id, 0, data(1)))

		r := s.push(upsert(k.entity, id, 0, with(data(1), "created_at", "2026-01-01T00:00:00Z")))[0]
		if r.Status != "already_exists" || r.Revision != nil || r.Server.Revision != rev {
			t.Fatalf("isi sama: %s", describe(r))
		}
		if r = s.push(upsert(k.entity, id, 0, data(2)))[0]; r.Status != "conflict" {
			t.Fatalf("isi beda: %s", describe(r))
		}
		if r = s.push(upsert(k.entity, id, rev+100, data(1)))[0]; r.Status != "conflict" {
			t.Fatalf("revisi masa depan: %s", describe(r))
		}
		if r = s.push(remove(k.entity, newID(), 7))[0]; r.Status != "applied" || r.Revision != nil {
			t.Fatalf("hapus yang tidak ada: %s", describe(r))
		}
		s.reject(upsert(k.entity, newID(), 7, data(1)), "invalid_data")
		if s.revision() != rev {
			t.Fatal("tidak boleh ada perubahan")
		}
	})
}

func TestEveryKindShape(t *testing.T) {
	forEachKind(t, func(t *testing.T, s *session, k kind) {
		data := k.prepare(s)(1)
		for field := range data {
			missing := maps.Clone(data)
			delete(missing, field)
			s.reject(upsert(k.entity, newID(), 0, missing), "invalid_data")
		}
		s.reject(upsert(k.entity, newID(), 0, with(data, "extra", 1)), "invalid_data")
		s.reject(upsert(k.entity, newID(), 0, with(data, "created_at", "2026-02-31T00:00:00Z")), "invalid_data")
		s.reject(upsert(k.entity, newID(), 0, with(data, k.field, "a\x00b")), "invalid_data")
		s.reject(with(mutation(k.entity, newID(), "delete", 0), "data", data), "invalid_data")
	})
}

func TestEveryKindIsolation(t *testing.T) {
	forEachKind(t, func(t *testing.T, a *session, k kind) {
		b := a.fixture.session()
		theirs := k.prepare(b)
		id := newID()
		rev := b.apply(upsert(k.entity, id, 0, theirs(1)))
		before := b.snapshot()

		if len(a.snapshot()) != 0 {
			t.Fatal("A membaca data B")
		}
		mine := k.prepare(a)
		for _, ref := range k.refs {
			a.reject(upsert(k.entity, newID(), 0, with(mine(1), ref, theirs(1)[ref])), "missing_reference")
		}
		a.reject(upsert(k.entity, id, rev, mine(2)), "invalid_data")
		if r := a.push(remove(k.entity, id, rev))[0]; r.Status != "applied" || r.Revision != nil {
			t.Fatalf("hapus milik B: %s", describe(r))
		}

		// ID sama, data tetap terpisah.
		own := a.apply(upsert(k.entity, id, 0, mine(2)))
		a.apply(remove(k.entity, id, own))
		if !reflect.DeepEqual(before, b.snapshot()) || b.revision() != rev {
			t.Fatalf("data B berubah: %v", b.snapshot())
		}
	})
}

func TestRecurringGroupRules(t *testing.T) {
	s := newSession(t)
	group, asset := newID(), s.newAsset()
	rev := s.apply(upsert("recurring_group", group, 0, groupData("G")))
	item := newID()
	itemRev := s.apply(upsert("recurring_item", item, 0, with(itemData(group, asset, nil), "is_active", false)))

	s.reject(remove("recurring_group", group, rev), "in_use")
	rev = s.apply(upsert("recurring_group", group, rev, with(groupData("G"), "is_active", false)))

	itemRev = s.apply(remove("recurring_item", item, itemRev))
	deleted := s.apply(remove("recurring_group", group, rev))
	s.reject(upsert("recurring_item", item, itemRev, itemData(group, asset, nil)), "deleted_reference")
	s.reject(upsert("recurring_item", newID(), 0, itemData(group, asset, nil)), "deleted_reference")
	s.reject(upsert("recurring_item", newID(), 0, itemData(newID(), asset, nil)), "missing_reference")

	s.apply(upsert("recurring_group", group, deleted, groupData("G")))
	s.apply(upsert("recurring_item", item, itemRev, itemData(group, asset, nil)))
}

func TestRecurringGroupValidation(t *testing.T) {
	s := newSession(t)
	for field, value := range map[string]any{
		"schedule_time":    "25:61",
		"effective_from":   "2026-02-31T08:00",
		"start_on":         "2026-02-31",
		"end_on":           "2026-11-30", // sebelum start_on
		"frequency":        "hourly",
		"day_of_week":      8,
		"day_of_month":     0,
		"month_of_year":    13,
		"interval_days":    366,
		"active_days_mask": 128,
		"pause_start_at":   "2026-12-24",
		"description":      strings.Repeat("a", 501),
	} {
		s.reject(upsert("recurring_group", newID(), 0, with(groupData("G"), field, value)), "invalid_data")
	}
	for field, value := range map[string]any{
		"schedule_time":  "24:00",
		"effective_from": "2026-12-01T25:00",
		"start_on":       "0000-01-01",
		"end_on":         "2026-02-31",
	} {
		s.reject(upsert("recurring_group", newID(), 0, with(groupData("G"), field, value)), "invalid_data")
	}

	// Semua field terisi harus kembali utuh.
	full := with(with(with(with(with(with(with(groupData("G"),
		"description", "catatan"), "pause_start_at", "2026-12-24T01:00:00Z"), "pause_end_at", "2026-12-25T01:00:00Z"),
		"day_of_week", 7), "month_of_year", 12), "end_on", "2026-12-01"), "schedule_time", "23:59")
	id := newID()
	s.apply(upsert("recurring_group", id, 0, full))
	got := s.snapshot()["recurring_group/"+id].Data
	want := with(full, "created_at", "2026-12-23T17:31:10Z")
	for field, value := range want {
		if fmt.Sprint(got[field]) != fmt.Sprint(value) {
			t.Fatalf("%s = %v, mau %v", field, got[field], value)
		}
	}
	if r := s.push(upsert("recurring_group", id, 0, full))[0]; r.Status != "already_exists" {
		t.Fatalf("isi sama: %s", describe(r))
	}
}

func TestRecurringItemRules(t *testing.T) {
	s := newSession(t)
	group, asset := s.newGroup(), s.newAsset()
	expense, income := s.newCategory("expense"), s.newCategory("income")
	data := itemData(group, asset, expense)

	s.reject(upsert("recurring_item", newID(), 0, with(data, "category_id", income)), "invalid_data")
	s.reject(upsert("recurring_item", newID(), 0, with(data, "kind", "income")), "invalid_data")
	s.reject(upsert("recurring_item", newID(), 0, with(data, "category_id", newID())), "missing_reference")
	s.reject(upsert("recurring_item", newID(), 0, with(data, "asset_id", newID())), "missing_reference")
	s.reject(upsert("recurring_item", newID(), 0, with(data, "amount_minor", 0)), "invalid_data")
	s.reject(upsert("recurring_item", newID(), 0, with(data, "sort_order", -1)), "invalid_data")
	s.reject(upsert("recurring_item", newID(), 0, with(data, "sort_order", 2147483648)), "invalid_data")

	gone := s.newCategory("expense")
	s.apply(remove("category", gone, s.snapshot()["category/"+gone].Revision))
	s.reject(upsert("recurring_item", newID(), 0, with(data, "category_id", gone)), "deleted_reference")
	goneAsset := s.newAsset()
	s.apply(remove("asset", goneAsset, s.snapshot()["asset/"+goneAsset].Revision))
	s.reject(upsert("recurring_item", newID(), 0, with(data, "asset_id", goneAsset)), "deleted_reference")

	s.apply(upsert("recurring_item", newID(), 0, with(with(data, "kind", "income"), "category_id", income)))
	s.apply(upsert("recurring_item", newID(), 0, with(data, "category_id", nil)))
}

func TestDeleteClearsRecurringText(t *testing.T) {
	s := newSession(t)
	group, item, asset := newID(), newID(), s.newAsset()
	rev := s.apply(upsert("recurring_group", group, 0, with(groupData("rahasia"), "description", "rahasia")))
	itemRev := s.apply(upsert("recurring_item", item, 0, with(itemData(group, asset, nil), "description", "rahasia")))
	s.apply(remove("recurring_item", item, itemRev))
	s.apply(remove("recurring_group", group, rev))

	var name, groupText, itemText *string
	err := testDB.QueryRow(context.Background(), `SELECT g.name, g.description, i.description
		FROM recurring_groups g JOIN recurring_items i ON i.user_id = g.user_id AND i.group_id = g.id
		WHERE g.user_id = $1`, s.id).Scan(&name, &groupText, &itemText)
	if err != nil {
		t.Fatal(err)
	}
	if *name != "-" || groupText != nil || itemText != nil {
		t.Fatalf("teks tersisa: %v %v %v", *name, groupText, itemText)
	}
}
