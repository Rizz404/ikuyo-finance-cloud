package server

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	openapi "github.com/Rizz404/ikuyo-finance-cloud/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
)

type obj = map[string]any

type change struct {
	Entity   string `json:"entity"`
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Deleted  bool   `json:"deleted"`
	Data     obj    `json:"data"`
}

type result struct {
	MutationID string  `json:"mutation_id"`
	Status     string  `json:"status"`
	Revision   *int64  `json:"revision"`
	Code       string  `json:"code"`
	Server     *change `json:"server"`
}

type page struct {
	SyncEpoch string   `json:"sync_epoch"`
	Changes   []change `json:"changes"`
	NextAfter int64    `json:"next_after"`
	HasMore   bool     `json:"has_more"`
}

var sequence atomic.Int64

func newID() string { return fmt.Sprintf("01%024d", sequence.Add(1)) }

func assetData(name string) obj {
	return obj{"name": name, "kind": "cash", "currency": "IDR", "opening_balance_minor": 0,
		"icon": nil, "created_at": "2026-12-24T00:31:10+07:00"}
}

func categoryData(name, kind string, parent any) obj {
	return obj{"parent_id": parent, "name": name, "kind": kind, "icon": nil, "color": "#FF8800",
		"created_at": "2026-12-24T00:31:10+07:00"}
}

func with(data obj, key string, value any) obj {
	out := maps.Clone(data)
	out[key] = value
	return out
}

func mutation(entity, id, operation string, base int64) obj {
	return obj{"mutation_id": uuid.NewString(), "entity": entity, "id": id, "operation": operation, "base_revision": base}
}

func upsert(entity, id string, base int64, data obj) obj {
	return with(mutation(entity, id, "upsert", base), "data", data)
}

func remove(entity, id string, base int64) obj { return mutation(entity, id, "delete", base) }

func epoch(t *testing.T) string {
	t.Helper()
	var id string
	if err := testDB.QueryRow(context.Background(), "SELECT id::text FROM sync_epoch").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func pushBody(t *testing.T, mutations ...obj) string {
	t.Helper()
	return pushBodyAt(t, epoch(t), mutations...)
}

func pushBodyAt(t *testing.T, syncEpoch string, mutations ...obj) string {
	t.Helper()
	body, err := json.Marshal(obj{"sync_epoch": syncEpoch, "mutations": mutations})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func decode[T any](t *testing.T, res *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if res.Code != http.StatusOK {
		t.Fatalf("status %d: %s", res.Code, res.Body)
	}
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

type results struct {
	Results []result `json:"results"`
}

// session adalah satu pengguna pada satu server.
type session struct {
	*fixture
	id     uuid.UUID
	bearer string
}

func newSession(t *testing.T) *session {
	f := newFixture(t)
	return f.session()
}

func (f *fixture) session() *session {
	f.t.Helper()
	s := &session{fixture: f, id: uuid.New()}
	s.bearer = f.token(s.id)
	f.me(f.do("GET", "/v1/me", s.bearer, ""))
	return s
}

func (s *session) push(mutations ...obj) []result {
	s.t.Helper()
	out := decode[results](s.t, s.do("POST", "/v1/sync/push", s.bearer, pushBody(s.t, mutations...))).Results
	if len(out) != len(mutations) {
		s.t.Fatalf("hasil = %d, mau %d", len(out), len(mutations))
	}
	for i, r := range out {
		if r.MutationID != mutations[i]["mutation_id"] {
			s.t.Fatalf("urutan hasil berbeda di %d", i)
		}
	}
	return out
}

// apply mengirim satu perubahan yang harus diterima.
func (s *session) apply(m obj) int64 {
	s.t.Helper()
	r := s.push(m)[0]
	if r.Status != "applied" || r.Revision == nil {
		s.t.Fatalf("harus applied: %s", describe(r))
	}
	return *r.Revision
}

func (s *session) reject(m obj, code string) {
	s.t.Helper()
	before := s.snapshot()
	r := s.push(m)[0]
	if r.Status != "rejected" || r.Code != code || r.Revision != nil || r.Server != nil {
		s.t.Fatalf("harus rejected %s: %s", code, describe(r))
	}
	if after := s.snapshot(); !reflect.DeepEqual(before, after) {
		s.t.Fatalf("penolakan %s mengubah data: %v -> %v", code, before, after)
	}
}

func describe(r result) string {
	out, _ := json.Marshal(r)
	return string(out)
}

func (s *session) pull(after int64, limit int) page {
	s.t.Helper()
	path := fmt.Sprintf("/v1/sync/pull?after=%d&limit=%d", after, limit)
	if after > 0 {
		path += "&sync_epoch=" + epoch(s.t)
	}
	return decode[page](s.t, s.do("GET", path, s.bearer, ""))
}

// snapshot menarik semua halaman dan menerapkannya seperti client.
func (s *session) snapshotBy(limit int) map[string]change {
	s.t.Helper()
	state := map[string]change{}
	after := int64(0)
	for {
		p := s.pull(after, limit)
		for _, c := range p.Changes {
			if c.Revision <= after {
				s.t.Fatalf("revisi %d tidak lebih besar dari %d", c.Revision, after)
			}
			after = c.Revision
			state[c.Entity+"/"+c.ID] = c
		}
		if p.NextAfter != after {
			s.t.Fatalf("next_after = %d, mau %d", p.NextAfter, after)
		}
		if !p.HasMore {
			return state
		}
		if len(p.Changes) != limit {
			s.t.Fatalf("has_more dengan halaman %d dari %d", len(p.Changes), limit)
		}
	}
}

func (s *session) snapshot() map[string]change {
	s.t.Helper()
	return s.snapshotBy(1000)
}

func (s *session) revision() int64 {
	s.t.Helper()
	return s.me(s.do("GET", "/v1/me", s.bearer, "")).Revision
}

func count(t *testing.T, table string, user uuid.UUID) int {
	t.Helper()
	var n int
	if err := testDB.QueryRow(context.Background(), "SELECT count(*) FROM "+table+" WHERE user_id = $1", user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := testDB.Exec(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func addTransaction(t *testing.T, user uuid.UUID, asset string, toAsset, category *string, deleted bool) {
	t.Helper()
	kind, toAmount := "expense", (*int)(nil)
	if toAsset != nil {
		one := 1
		kind, toAmount = "transfer", &one
	}
	exec(t, `INSERT INTO transactions (user_id, id, kind, asset_id, amount_minor, to_asset_id, to_amount_minor,
		category_id, occurred_at, occurred_on, revision, created_at, deleted_at)
		VALUES ($1, $2, $3, $4, 1, $5, $6, $7, now(), current_date, $8, now(), CASE WHEN $9::boolean THEN now() END)`,
		user, newID(), kind, asset, toAsset, toAmount, category, 1_000_000+sequence.Add(1), deleted)
}

func addRecurringItem(t *testing.T, user uuid.UUID, asset string, category *string) {
	t.Helper()
	group := newID()
	exec(t, `INSERT INTO recurring_groups (user_id, id, name, frequency, schedule_time, start_on, effective_from, revision, created_at)
		VALUES ($1, $2, 'g', 'daily', '08:00', current_date, now(), $3, now())`, user, group, 1_000_000+sequence.Add(1))
	exec(t, `INSERT INTO recurring_items (user_id, id, group_id, asset_id, category_id, kind, amount_minor, revision, created_at)
		VALUES ($1, $2, $3, $4, $5, 'expense', 1, $6, now())`, user, newID(), group, asset, category, 1_000_000+sequence.Add(1))
}

func addBudget(t *testing.T, user uuid.UUID, category string) {
	t.Helper()
	exec(t, `INSERT INTO budgets (user_id, id, category_id, currency, amount_minor, period, revision, created_at)
		VALUES ($1, $2, $3, 'IDR', 1, 'monthly', $4, now())`, user, newID(), category, 1_000_000+sequence.Add(1))
}

func matchesContract(t *testing.T, changes map[string]change) {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData(openapi.Spec)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{"asset": "AssetData", "category": "CategoryData",
		"recurring_group": "RecurringGroupData", "recurring_item": "RecurringItemData",
		"transaction": "TransactionData", "budget": "BudgetData"}
	for key, c := range changes {
		if c.Deleted {
			if c.Data != nil {
				t.Fatalf("%s terhapus tetapi membawa data", key)
			}
			continue
		}
		if err := doc.Components.Schemas[names[c.Entity]].Value.VisitJSON(c.Data, openapi3.EnableFormatValidation()); err != nil {
			t.Fatalf("%s tidak sesuai kontrak: %v", key, err)
		}
	}
}

func TestPushThenPull(t *testing.T) {
	s := newSession(t)
	assetID, categoryID := newID(), newID()

	out := s.push(
		upsert("asset", assetID, 0, with(assetData("Dompet"), "opening_balance_minor", -1_000_000_000_000_000)),
		upsert("category", categoryID, 0, categoryData("Makan", "expense", nil)),
	)
	for i, r := range out {
		if r.Status != "applied" || r.Revision == nil || *r.Revision != int64(i+1) || r.Server != nil {
			t.Fatalf("hasil %d: %s", i, describe(r))
		}
	}

	res := s.do("GET", "/v1/sync/pull", s.bearer, "")
	p := decode[page](t, res)
	if p.NextAfter != 2 || p.HasMore || len(p.Changes) != 2 {
		t.Fatalf("page = %s", res.Body)
	}
	// Angka besar dan null harus keluar utuh.
	for _, want := range []string{`"opening_balance_minor":-1000000000000000`, `"icon":null`, `"parent_id":null`, `"created_at":"2026-12-23T17:31:10Z"`} {
		if !strings.Contains(res.Body.String(), want) {
			t.Fatalf("respons tanpa %s: %s", want, res.Body)
		}
	}
	matchesContract(t, s.snapshot())
	if got := s.revision(); got != 2 {
		t.Fatalf("revision = %d", got)
	}

	empty := s.do("GET", "/v1/sync/pull?after=2&sync_epoch="+epoch(t), s.bearer, "")
	want := `{"sync_epoch":"` + epoch(t) + `","changes":[],"next_after":2,"has_more":false}`
	if strings.TrimSpace(empty.Body.String()) != want {
		t.Fatalf("pull kosong = %s", empty.Body)
	}
}

func concurrently(n int, request func(i int) *httptest.ResponseRecorder) []*httptest.ResponseRecorder {
	out := make([]*httptest.ResponseRecorder, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			out[i] = request(i)
		})
	}
	close(start)
	wg.Wait()
	return out
}

func TestRetryDoesNotDuplicate(t *testing.T) {
	s := newSession(t)
	assetID, categoryID := newID(), newID()
	created := upsert("asset", assetID, 0, assetData("Dompet"))
	body := pushBody(t, created,
		upsert("category", categoryID, 0, categoryData("Makan", "expense", nil)),
		upsert("asset", assetID, 1, assetData("Dompet baru")),
		remove("category", categoryID, 2))

	// Pengiriman pertama pun sudah serentak.
	responses := concurrently(16, func(int) *httptest.ResponseRecorder {
		return s.do("POST", "/v1/sync/push", s.bearer, body)
	})
	first := decode[results](t, responses[0])
	for i, r := range first.Results {
		if r.Status != "applied" || *r.Revision != int64(i+1) {
			t.Fatalf("hasil %d: %s", i, describe(r))
		}
	}
	state := s.snapshot()
	for _, res := range append(responses, s.do("POST", "/v1/sync/push", s.bearer, body)) {
		if got := decode[results](t, res); !reflect.DeepEqual(got, first) {
			t.Fatalf("pengiriman ulang berbeda: %s", res.Body)
		}
	}

	if got := s.revision(); got != 4 {
		t.Fatalf("revision = %d", got)
	}
	if n := count(t, "applied_mutations", s.id); n != 4 {
		t.Fatalf("applied_mutations = %d", n)
	}
	if count(t, "assets", s.id) != 1 || count(t, "categories", s.id) != 1 || !reflect.DeepEqual(state, s.snapshot()) {
		t.Fatal("data berubah karena pengiriman ulang")
	}

	// Urutan key tidak membuat isinya berbeda.
	id := created["mutation_id"].(string)
	reordered := fmt.Sprintf(`{"mutations":[ {"data":{"created_at":"2026-12-24T00:31:10+07:00","icon":null,"opening_balance_minor":0,
		"currency":"IDR","kind":"cash","name":"Dompet"},"base_revision":0,"operation":"upsert","id":%q,"entity":"asset","mutation_id":%q}],
		"sync_epoch":%q}`, assetID, id, epoch(t))
	r := decode[results](t, s.do("POST", "/v1/sync/push", s.bearer, reordered)).Results[0]
	if r.Status != "applied" || *r.Revision != 1 {
		t.Fatalf("hasil: %s", describe(r))
	}
}

func TestMutationReused(t *testing.T) {
	s := newSession(t)
	assetID := newID()
	original := upsert("asset", assetID, 0, assetData("Dompet"))
	s.apply(original)

	for name, changed := range map[string]obj{
		"data":       with(original, "data", assetData("Lain")),
		"base":       with(original, "base_revision", 1),
		"id":         with(original, "id", newID()),
		"entity":     with(original, "entity", "category"),
		"operation":  with(with(remove("asset", assetID, 1), "mutation_id", original["mutation_id"]), "base_revision", 1),
		"data buruk": with(original, "data", obj{"name": ""}),
	} {
		t.Run(name, func(t *testing.T) {
			s.t = t
			s.reject(changed, "mutation_reused")
		})
	}
	s.t = t

	// Dalam satu request yang sama.
	twice := upsert("asset", newID(), 0, assetData("A"))
	out := s.push(twice, twice, with(twice, "data", assetData("B")))
	if out[0].Status != "applied" || out[1].Status != "applied" || *out[1].Revision != *out[0].Revision || out[2].Code != "mutation_reused" {
		t.Fatalf("hasil: %s %s %s", describe(out[0]), describe(out[1]), describe(out[2]))
	}

	// mutation_id hanya berlaku per pengguna.
	other := s.fixture.session()
	if r := other.push(with(original, "data", assetData("Milik B")))[0]; r.Status != "applied" {
		t.Fatalf("pengguna lain: %s", describe(r))
	}
}

func TestTwoDevicesConflict(t *testing.T) {
	s := newSession(t)
	for _, entity := range []string{"asset", "category"} {
		data := func(name string) obj {
			if entity == "asset" {
				return assetData(name)
			}
			return categoryData(name, "expense", nil)
		}
		for range 5 {
			id := newID()
			base := s.apply(upsert(entity, id, 0, data("awal")))
			bodies := []string{
				pushBody(t, upsert(entity, id, base, data("perangkat 0"))),
				pushBody(t, upsert(entity, id, base, data("perangkat 1"))),
			}
			responses := concurrently(2, func(i int) *httptest.ResponseRecorder {
				return s.do("POST", "/v1/sync/push", s.bearer, bodies[i])
			})
			a, b := decode[results](t, responses[0]).Results[0], decode[results](t, responses[1]).Results[0]
			winner := "perangkat 0"
			if a.Status != "applied" {
				a, b, winner = b, a, "perangkat 1"
			}
			if a.Status != "applied" || b.Status != "conflict" || b.Revision != nil || b.Server == nil {
				t.Fatalf("%s / %s", describe(a), describe(b))
			}
			server := *b.Server
			if server.Entity != entity || server.ID != id || server.Deleted || server.Revision != *a.Revision || server.Data["name"] != winner {
				t.Fatalf("versi server: %s", describe(b))
			}
			if got := s.snapshot()[entity+"/"+id]; !reflect.DeepEqual(got, server) {
				t.Fatalf("versi server berbeda dari pull: %v != %v", got, server)
			}

			// "Pakai versi perangkat ini" memakai revisi server.
			s.apply(upsert(entity, id, server.Revision, data("pilihan")))
		}
	}
}

func TestEditVersusDelete(t *testing.T) {
	s := newSession(t)
	for _, entity := range []string{"asset", "category"} {
		data := assetData
		if entity == "category" {
			data = func(name string) obj { return categoryData(name, "expense", nil) }
		}

		// Ubah dulu, lalu hapus dari perangkat yang belum tahu.
		id := newID()
		base := s.apply(upsert(entity, id, 0, data("awal")))
		edited := s.apply(upsert(entity, id, base, data("diubah")))
		r := s.push(remove(entity, id, base))[0]
		if r.Status != "conflict" || r.Server.Deleted || r.Server.Revision != edited || r.Server.Data["name"] != "diubah" {
			t.Fatalf("hapus lawan ubah: %s", describe(r))
		}

		// Hapus dulu, lalu ubah dari perangkat yang belum tahu.
		id = newID()
		base = s.apply(upsert(entity, id, 0, data("awal")))
		deleted := s.apply(remove(entity, id, base))
		r = s.push(upsert(entity, id, base, data("diubah")))[0]
		if r.Status != "conflict" || !r.Server.Deleted || r.Server.Data != nil || r.Server.Revision != deleted {
			t.Fatalf("ubah lawan hapus: %s", describe(r))
		}
		if r := s.push(remove(entity, id, base))[0]; r.Status != "conflict" {
			t.Fatalf("hapus lawan hapus: %s", describe(r))
		}
		for _, m := range []obj{remove(entity, id, 0), upsert(entity, id, 0, data("awal"))} {
			r := s.push(m)[0]
			want := map[string]string{"delete": "already_exists", "upsert": "conflict"}[m["operation"].(string)]
			if r.Status != want || !r.Server.Deleted {
				t.Fatalf("base 0 pada data terhapus: %s", describe(r))
			}
		}

		// Pulihkan.
		restored := s.apply(upsert(entity, id, deleted, data("pulih")))
		if got := s.snapshot()[entity+"/"+id]; got.Deleted || got.Revision != restored || got.Data["name"] != "pulih" {
			t.Fatalf("pulihkan: %v", got)
		}
	}
}

func TestDeleteClearsFreeText(t *testing.T) {
	s := newSession(t)
	assetID, categoryID := newID(), newID()
	s.apply(upsert("asset", assetID, 0, with(assetData("rahasia"), "icon", "rahasia")))
	s.apply(upsert("category", categoryID, 0, with(categoryData("rahasia", "income", nil), "icon", "rahasia")))
	s.apply(remove("asset", assetID, 1))
	s.apply(remove("category", categoryID, 2))

	for _, table := range []string{"assets", "categories"} {
		var name string
		var icon *string
		var deleted bool
		if err := testDB.QueryRow(context.Background(), "SELECT name, icon, deleted_at IS NOT NULL FROM "+table+" WHERE user_id = $1", s.id).Scan(&name, &icon, &deleted); err != nil {
			t.Fatal(err)
		}
		if name != "-" || icon != nil || !deleted {
			t.Fatalf("%s: name=%q icon=%v deleted=%v", table, name, icon, deleted)
		}
	}
}

func TestExistingAndMissingIDs(t *testing.T) {
	s := newSession(t)
	id := newID()
	data := assetData("Dompet")
	s.apply(upsert("asset", id, 0, data))

	same := with(data, "created_at", "2026-01-01T00:00:00Z")
	r := s.push(upsert("asset", id, 0, same))[0]
	if r.Status != "already_exists" || r.Revision != nil || r.Server.Revision != 1 || r.Server.Data["created_at"] != "2026-12-23T17:31:10Z" {
		t.Fatalf("isi sama: %s", describe(r))
	}
	r = s.push(upsert("asset", id, 0, assetData("Lain")))[0]
	if r.Status != "conflict" || r.Server.Data["name"] != "Dompet" {
		t.Fatalf("isi beda: %s", describe(r))
	}
	r = s.push(upsert("asset", id, 99, data))[0]
	if r.Status != "conflict" {
		t.Fatalf("revisi masa depan: %s", describe(r))
	}

	for _, base := range []int64{0, 7} {
		r = s.push(remove("asset", newID(), base))[0]
		if r.Status != "applied" || r.Revision != nil || r.Server != nil {
			t.Fatalf("hapus yang tidak ada: %s", describe(r))
		}
	}
	s.reject(upsert("asset", newID(), 7, data), "invalid_data")
	if s.revision() != 1 || count(t, "assets", s.id) != 1 || count(t, "applied_mutations", s.id) != 1 {
		t.Fatal("tidak boleh ada perubahan")
	}
}

func TestMixedRequest(t *testing.T) {
	s := newSession(t)
	assetID, categoryID := newID(), newID()
	out := s.push(
		upsert("asset", assetID, 0, assetData("A")),
		upsert("asset", newID(), 0, assetData("")),
		upsert("transaction", newID(), 0, obj{"apa saja": 1}),
		upsert("category", newID(), 0, categoryData("yatim", "expense", newID())),
		upsert("category", categoryID, 0, categoryData("Makan", "expense", nil)),
		upsert("transaction", newID(), 0, with(with(with(with(txData(assetID, nil), "kind", "transfer"),
			"to_asset_id", newID()), "to_amount_minor", 1), "description", "transfer")),
		upsert("recurring_group", newID(), 0, obj{}),
		upsert("recurring_item", newID(), 0, obj{}),
		with(remove("asset", assetID, 1), "data", assetData("A")),
		upsert("asset", newID(), 0, assetData("B")),
	)
	want := []string{"applied 1", "invalid_data", "invalid_data", "missing_reference", "applied 2",
		"not_supported", "invalid_data", "invalid_data", "invalid_data", "applied 3"}
	for i, r := range out {
		got := r.Code
		if r.Status == "applied" {
			got = fmt.Sprintf("applied %d", *r.Revision)
		}
		if got != want[i] {
			t.Fatalf("hasil %d = %q, mau %q", i, got, want[i])
		}
	}
	if len(s.snapshot()) != 3 || s.revision() != 3 || count(t, "applied_mutations", s.id) != 3 {
		t.Fatal("hanya tiga perubahan yang boleh tersimpan")
	}
}

func TestInvalidData(t *testing.T) {
	s := newSession(t)
	asset := assetData("A")
	category := categoryData("K", "expense", nil)
	without := func(data obj, key string) obj {
		out := maps.Clone(data)
		delete(out, key)
		return out
	}

	cases := []struct {
		entity string
		data   any
	}{
		{"asset", nil},
		{"asset", "teks"},
		{"asset", []any{}},
		{"asset", obj{}},
		{"asset", without(asset, "icon")},
		{"asset", with(asset, "extra", 1)},
		{"asset", with(asset, "NAME", "x")},
		{"asset", with(asset, "name", "")},
		{"asset", with(asset, "name", strings.Repeat("a", 101))},
		{"asset", with(asset, "name", "a\x00b")},
		{"asset", with(asset, "name", nil)},
		{"asset", with(asset, "kind", "emas")},
		{"asset", with(asset, "currency", "XXX")},
		{"asset", with(asset, "opening_balance_minor", json.Number("1000000000000001"))},
		{"asset", with(asset, "opening_balance_minor", json.Number("-1000000000000001"))},
		{"asset", with(asset, "opening_balance_minor", json.Number("1.5"))},
		{"asset", with(asset, "opening_balance_minor", json.Number("1.0"))},
		{"asset", with(asset, "opening_balance_minor", json.Number("1000000000000000.01"))},
		{"asset", with(asset, "opening_balance_minor", json.Number("1e999"))},
		{"asset", with(asset, "opening_balance_minor", "1")},
		{"asset", with(asset, "icon", strings.Repeat("a", 201))},
		{"asset", with(asset, "created_at", "2026-02-30T00:00:00Z")},
		{"asset", with(asset, "created_at", "2026-12-24T00:00:00")},
		{"asset", with(asset, "created_at", "2026-12-24")},
		{"asset", with(asset, "created_at", "9999-12-31T23:00:00-07:00")},
		{"asset", with(asset, "created_at", "0000-01-01T00:00:00Z")},
		{"category", category["name"]},
		{"category", without(category, "parent_id")},
		{"category", with(category, "parent_id", "pendek")},
		{"category", with(category, "kind", "transfer")},
		{"category", with(category, "color", "merah")},
		{"category", with(category, "color", "#FF8800\n")},
		{"category", with(category, "name", strings.Repeat("a", 101))},
	}
	for i, c := range cases {
		m := mutation(c.entity, newID(), "upsert", 0)
		if c.data != nil {
			m["data"] = c.data
		}
		r := s.push(m)[0]
		if r.Status != "rejected" || r.Code != "invalid_data" {
			t.Fatalf("kasus %d (%v): %s", i, c.data, describe(r))
		}
	}
	if len(s.snapshot()) != 0 || s.revision() != 0 {
		t.Fatal("tidak boleh ada yang tersimpan")
	}

	// Batas yang masih sah, termasuk karakter di luar BMP.
	s.apply(upsert("asset", newID(), 0, with(with(asset, "name", strings.Repeat("\U0001F600", 100)),
		"opening_balance_minor", 1_000_000_000_000_000)))
}

func TestMalformedRequest(t *testing.T) {
	s := newSession(t)
	good := upsert("asset", newID(), 0, assetData("A"))
	without := func(key string) obj {
		out := maps.Clone(good)
		delete(out, key)
		return out
	}

	bodies := []string{
		"", "null", "[]", "1", "{}", "bukan json",
		`{"mutations":null}`, `{"mutations":{}}`, `{"mutations":[]}`, `{"mutations":[null]}`, `{"mutations":["x"]}`,
		`{"MUTATIONS":[]}`,
		pushBody(t, good) + "{}",
		strings.Replace(pushBody(t, good), `{"mutations"`, `{"extra":1,"mutations"`, 1),
		// Tanpa sync_epoch, atau bentuknya salah.
		strings.Replace(pushBody(t, good), `"sync_epoch"`, `"lain"`, 1),
		pushBodyAt(t, "", good),
		pushBodyAt(t, "bukan-uuid", good),
		pushBodyAt(t, strings.ReplaceAll(epoch(t), "-", ""), good),
	}
	for _, broken := range []obj{
		without("mutation_id"), without("entity"), without("id"), without("operation"), without("base_revision"),
		with(good, "mutation_id", "bukan-uuid"),
		with(good, "mutation_id", strings.ReplaceAll(uuid.NewString(), "-", "")),
		with(good, "mutation_id", "urn:uuid:"+uuid.NewString()),
		with(good, "entity", "dompet"),
		with(good, "id", "pendek"),
		with(good, "id", newID()+"\n"),
		with(good, "id", nil),
		with(good, "operation", "insert"),
		with(good, "base_revision", -1),
		with(good, "base_revision", json.Number("1.5")),
		with(good, "base_revision", json.Number("1.0")),
		with(good, "base_revision", json.Number("9223372036854775808")),
		with(good, "base_revision", "0"),
	} {
		// Satu amplop rusak menggagalkan seluruh request, termasuk yang sah.
		bodies = append(bodies, pushBody(t, upsert("asset", newID(), 0, assetData("sah")), broken))
	}
	for i, body := range bodies {
		res := s.do("POST", "/v1/sync/push", s.bearer, body)
		if res.Code != http.StatusBadRequest {
			t.Fatalf("kasus %d: %d %s", i, res.Code, res.Body)
		}
		s.problem(res, http.StatusBadRequest, api.InvalidRequest)
	}
	if count(t, "assets", s.id) != 0 || s.revision() != 0 {
		t.Fatal("tidak boleh ada yang tersimpan")
	}
}

func TestPushLimits(t *testing.T) {
	s := newSession(t)
	batch := func(n int) []obj {
		out := make([]obj, n)
		for i := range out {
			out[i] = upsert("asset", newID(), 0, assetData("A"))
		}
		return out
	}

	s.problem(s.do("POST", "/v1/sync/push", s.bearer, pushBody(t, batch(201)...)), http.StatusBadRequest, api.InvalidRequest)
	if count(t, "assets", s.id) != 0 {
		t.Fatal("201 perubahan tidak boleh tersimpan sebagian")
	}
	for _, r := range s.push(batch(200)...) {
		if r.Status != "applied" {
			t.Fatalf("hasil: %s", describe(r))
		}
	}

	body := pushBody(t, upsert("asset", newID(), 0, assetData("A")))
	padded := body + strings.Repeat(" ", maxBodyBytes-len(body))
	decode[results](t, s.do("POST", "/v1/sync/push", s.bearer, padded))
	s.problem(s.do("POST", "/v1/sync/push", s.bearer, padded+" "), http.StatusRequestEntityTooLarge, api.PayloadTooLarge)
	if got := s.revision(); got != 201 {
		t.Fatalf("revision = %d", got)
	}
}

func TestPullPaging(t *testing.T) {
	s := newSession(t)
	var ids []string
	for i := range 12 {
		id := newID()
		ids = append(ids, id)
		if i%2 == 0 {
			s.apply(upsert("asset", id, 0, assetData("A")))
		} else {
			s.apply(upsert("category", id, 0, categoryData("K", "expense", nil)))
		}
	}
	s.apply(upsert("asset", ids[0], 1, assetData("diubah")))
	s.apply(remove("category", ids[1], 2))
	s.apply(upsert("category", ids[5], 6, categoryData("diubah", "income", nil)))
	s.apply(remove("asset", ids[2], 3))

	whole := s.snapshot()
	if len(whole) != 12 {
		t.Fatalf("data = %d", len(whole))
	}
	matchesContract(t, whole)
	for _, limit := range []int{1, 2, 3, 5, 11, 12, 13} {
		if got := s.snapshotBy(limit); !reflect.DeepEqual(got, whole) {
			t.Fatalf("limit %d berbeda: %v", limit, got)
		}
	}
	if p := s.pull(0, 12); p.HasMore || len(p.Changes) != 12 {
		t.Fatalf("halaman pas: has_more=%v n=%d", p.HasMore, len(p.Changes))
	}

	for _, query := range []string{"after=-1", "limit=0", "limit=1001", "limit=-1", "after=abc", "limit=1.5", "after=99999999999999999999"} {
		s.problem(s.do("GET", "/v1/sync/pull?"+query, s.bearer, ""), http.StatusBadRequest, api.InvalidRequest)
	}
}

func TestPullDefaultLimit(t *testing.T) {
	s := newSession(t)
	for range 3 {
		batch := make([]obj, 200)
		for i := range batch {
			batch[i] = upsert("asset", newID(), 0, assetData("A"))
		}
		s.push(batch...)
	}
	p := decode[page](t, s.do("GET", "/v1/sync/pull", s.bearer, ""))
	if len(p.Changes) != 500 || !p.HasMore || p.NextAfter != 500 {
		t.Fatalf("n=%d has_more=%v next=%d", len(p.Changes), p.HasMore, p.NextAfter)
	}
}

// Push hanya membuat data baru, jadi revisi 1..N harus diterima tanpa celah.
func TestPullDuringPushes(t *testing.T) {
	s := newSession(t)
	const writers, rounds = 4, 15
	batch := len(kinds)
	makers := make([]func(int) obj, batch)
	for i, k := range kinds {
		makers[i] = k.prepare(s)
	}
	prepared := s.revision()

	var wg sync.WaitGroup
	failures := make(chan string, writers*rounds)
	for range writers {
		bodies := make([]string, rounds)
		for r := range bodies {
			mutations := make([]obj, batch)
			for i := range mutations {
				mutations[i] = upsert(kinds[i].entity, newID(), 0, makers[i](r))
			}
			bodies[r] = pushBody(t, mutations...)
		}
		wg.Go(func() {
			for _, body := range bodies {
				if res := s.do("POST", "/v1/sync/push", s.bearer, body); res.Code != http.StatusOK {
					failures <- res.Body.String()
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()

	after := int64(0)
	for finished := false; ; {
		select {
		case <-done:
			finished = true
		default:
		}
		p := s.pull(after, 7)
		for _, c := range p.Changes {
			if c.Revision != after+1 {
				t.Fatalf("revisi %d terlewat, menerima %d", after+1, c.Revision)
			}
			after = c.Revision
		}
		if finished && !p.HasMore {
			break
		}
	}
	close(failures)
	for f := range failures {
		t.Fatal(f)
	}
	if after != prepared+int64(writers*rounds*batch) {
		t.Fatalf("revisi terakhir = %d", after)
	}
}

// Perubahan yang selesai di tengah pull tidak boleh muncul sebagian.
func TestPullUsesOneSnapshot(t *testing.T) {
	s := newSession(t)
	s.apply(upsert("asset", newID(), 0, assetData("A")))

	ctx := context.Background()
	tx, err := testDB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Menahan pull setelah tabel assets terbaca.
	run("LOCK TABLE categories IN ACCESS EXCLUSIVE MODE")

	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- s.do("GET", "/v1/sync/pull", s.bearer, "") }()

	deadline := time.Now().Add(5 * time.Second)
	for waiting := false; !waiting; {
		if time.Now().After(deadline) {
			t.Fatal("pull tidak menunggu kunci")
		}
		err := testDB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE wait_event_type = 'Lock' AND query LIKE '%ListCategoryChanges%' AND pid <> pg_backend_pid())`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	run(`INSERT INTO assets (user_id, id, name, kind, currency, revision, created_at) VALUES ($1, $2, 'x', 'cash', 'IDR', 2, now())`, s.id, newID())
	run(`INSERT INTO categories (user_id, id, name, kind, revision, created_at) VALUES ($1, $2, 'x', 'expense', 3, now())`, s.id, newID())
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	p := decode[page](t, <-response)
	if len(p.Changes) != 1 || p.NextAfter != 1 {
		t.Fatalf("pull membaca lebih dari satu snapshot: %+v", p)
	}
}

func TestSyncIsolation(t *testing.T) {
	a := newSession(t)
	b := a.fixture.session()

	assetID, parentID, childID := newID(), newID(), newID()
	b.apply(upsert("asset", assetID, 0, assetData("milik B")))
	b.apply(upsert("category", parentID, 0, categoryData("induk B", "expense", nil)))
	b.apply(upsert("category", childID, 0, categoryData("anak B", "expense", parentID)))
	addTransaction(t, b.id, assetID, nil, &parentID, false)
	before := b.snapshot()

	if len(a.snapshot()) != 0 {
		t.Fatal("A membaca data B")
	}
	a.reject(upsert("category", newID(), 0, categoryData("anak A", "expense", parentID)), "missing_reference")
	a.reject(upsert("asset", assetID, 1, assetData("diambil A")), "invalid_data")
	if r := a.push(remove("asset", assetID, 1))[0]; r.Status != "applied" || r.Revision != nil {
		t.Fatalf("hapus milik B: %s", describe(r))
	}

	// ID sama, data terpisah, dan aturan "dipakai" milik B tidak berlaku untuk A.
	a.apply(upsert("asset", assetID, 0, assetData("milik A")))
	a.apply(upsert("category", parentID, 0, categoryData("induk A", "income", nil)))
	a.apply(upsert("asset", assetID, 1, with(assetData("milik A"), "currency", "USD")))
	a.apply(upsert("category", parentID, 2, categoryData("induk A", "expense", nil)))
	a.apply(remove("asset", assetID, 3))
	a.apply(remove("category", parentID, 4))

	if !reflect.DeepEqual(before, b.snapshot()) || b.revision() != 3 {
		t.Fatalf("data B berubah: %v", b.snapshot())
	}
	for _, c := range a.snapshot() {
		if !c.Deleted {
			t.Fatalf("A menerima data B: %v", c)
		}
	}
}

func replaceEpoch(t *testing.T) {
	t.Helper()
	exec(t, "UPDATE sync_epoch SET id = gen_random_uuid()")
}

func TestSyncEpochAfterRestore(t *testing.T) {
	s := newSession(t)
	assetID := newID()
	create := upsert("asset", assetID, 0, assetData("sebelum restore"))
	s.apply(create)
	before := s.snapshot()
	old := epoch(t)
	replaceEpoch(t)

	pushes := []string{
		pushBodyAt(t, old, create),
		pushBodyAt(t, old, upsert("asset", assetID, 1, assetData("menimpa"))),
		pushBodyAt(t, old, remove("asset", assetID, 1)),
		pushBodyAt(t, old, upsert("asset", newID(), 0, assetData("baru"))),
		pushBodyAt(t, uuid.NewString(), upsert("asset", newID(), 0, assetData("baru"))),
	}
	for _, body := range pushes {
		s.problem(s.do("POST", "/v1/sync/push", s.bearer, body), http.StatusConflict, api.SyncEpochMismatch)
	}
	for _, query := range []string{"after=1&sync_epoch=" + old, "after=0&sync_epoch=" + old} {
		s.problem(s.do("GET", "/v1/sync/pull?"+query, s.bearer, ""), http.StatusConflict, api.SyncEpochMismatch)
	}
	for _, query := range []string{"after=1", "after=1&sync_epoch=", "after=1&sync_epoch=abc"} {
		s.problem(s.do("GET", "/v1/sync/pull?"+query, s.bearer, ""), http.StatusBadRequest, api.InvalidRequest)
	}
	if !reflect.DeepEqual(before, s.snapshot()) || s.revision() != 1 ||
		count(t, "assets", s.id) != 1 || count(t, "applied_mutations", s.id) != 1 {
		t.Fatal("request dengan penanda lama mengubah data")
	}

	// Tanpa penanda dan after=0 adalah awal sync ulang.
	p := decode[page](t, s.do("GET", "/v1/sync/pull", s.bearer, ""))
	if p.SyncEpoch != epoch(t) || p.SyncEpoch == old || len(p.Changes) != 1 {
		t.Fatalf("page = %+v", p)
	}
}

// Sync ulang dengan penanda baru: data lokal yang dikirim dengan base_revision 0
// tidak menimpa apa pun di server.
func TestResyncAfterRestore(t *testing.T) {
	s := newSession(t)
	same, edited, lost, removed := newID(), newID(), newID(), newID()
	s.apply(upsert("asset", same, 0, assetData("sama")))
	s.apply(upsert("asset", edited, 0, assetData("versi backup")))
	s.apply(upsert("asset", removed, 0, assetData("dihapus lokal")))
	replaceEpoch(t)

	out := s.push(
		upsert("asset", same, 0, assetData("sama")),
		upsert("asset", edited, 0, assetData("diubah setelah backup")),
		upsert("asset", lost, 0, assetData("dibuat setelah backup")),
		remove("asset", removed, 0),
	)
	for i, want := range []string{"already_exists", "conflict", "applied", "conflict"} {
		if out[i].Status != want {
			t.Fatalf("hasil %d: %s", i, describe(out[i]))
		}
	}
	state := s.snapshot()
	for id, name := range map[string]string{same: "sama", edited: "versi backup", lost: "dibuat setelah backup", removed: "dihapus lokal"} {
		if got := state["asset/"+id]; got.Deleted || got.Data["name"] != name {
			t.Fatalf("%s: %v", name, got)
		}
	}
}

func TestCategoryKindLockedWhileUsed(t *testing.T) {
	s := newSession(t)
	asset := newID()
	s.apply(upsert("asset", asset, 0, assetData("A")))

	uses := map[string]struct {
		add     func(category string)
		release string
	}{
		"transaksi": {func(id string) { addTransaction(t, s.id, asset, nil, &id, false) }, "transactions"},
		"otomatis":  {func(id string) { addRecurringItem(t, s.id, asset, &id) }, "recurring_items"},
		"anggaran":  {func(id string) { addBudget(t, s.id, id) }, "budgets"},
	}
	for name, use := range uses {
		t.Run(name, func(t *testing.T) {
			s.t = t
			id := newID()
			rev := s.apply(upsert("category", id, 0, categoryData("K", "expense", nil)))
			use.add(id)
			s.reject(upsert("category", id, rev, categoryData("K", "income", nil)), "in_use")
			rev = s.apply(upsert("category", id, rev, categoryData("ganti nama", "expense", nil)))

			// Yang sudah dihapus tidak menahan.
			exec(t, "UPDATE "+use.release+" SET deleted_at = now() WHERE user_id = $1 AND category_id = $2", s.id, id)
			s.apply(upsert("category", id, rev, categoryData("K", "income", nil)))
		})
	}
}

func TestAssetCurrencyLockedByRecurringItem(t *testing.T) {
	s := newSession(t)
	id := newID()
	rev := s.apply(upsert("asset", id, 0, assetData("A")))
	addRecurringItem(t, s.id, id, nil)
	usd := with(assetData("A"), "currency", "USD")
	s.reject(upsert("asset", id, rev, usd), "in_use")
	rev = s.apply(upsert("asset", id, rev, assetData("ganti nama")))

	exec(t, "UPDATE recurring_items SET deleted_at = now() WHERE user_id = $1", s.id)
	s.reject(upsert("asset", id, rev, usd), "in_use")
}

func TestAssetRules(t *testing.T) {
	s := newSession(t)
	create := func() (string, int64) {
		id := newID()
		return id, s.apply(upsert("asset", id, 0, assetData("A")))
	}
	usd := with(assetData("A"), "currency", "USD")
	other, _ := create()

	id, rev := create()
	addTransaction(t, s.id, id, nil, nil, false)
	s.reject(remove("asset", id, rev), "in_use")
	s.reject(upsert("asset", id, rev, usd), "in_use")
	s.apply(upsert("asset", id, rev, assetData("ganti nama")))

	id, rev = create()
	addTransaction(t, s.id, other, &id, nil, false) // tujuan transfer
	s.reject(remove("asset", id, rev), "in_use")
	s.reject(upsert("asset", id, rev, usd), "in_use")

	id, rev = create()
	addRecurringItem(t, s.id, id, nil)
	s.reject(remove("asset", id, rev), "in_use")

	// Transaksi terhapus tidak menahan penghapusan, tetapi tetap mengunci mata uang.
	id, rev = create()
	addTransaction(t, s.id, id, nil, nil, true)
	s.reject(upsert("asset", id, rev, usd), "in_use")
	deleted := s.apply(remove("asset", id, rev))
	s.reject(upsert("asset", id, deleted, usd), "in_use")
	s.apply(upsert("asset", id, deleted, assetData("pulih")))

	id, rev = create()
	rev = s.apply(upsert("asset", id, rev, usd))
	s.apply(remove("asset", id, rev))
}

func TestCategoryRules(t *testing.T) {
	s := newSession(t)
	create := func(kind string, parent any) (string, int64) {
		id := newID()
		return id, s.apply(upsert("category", id, 0, categoryData("K", kind, parent)))
	}

	parent, parentRev := create("expense", nil)
	child, childRev := create("expense", parent)
	other, otherRev := create("expense", nil)

	s.reject(upsert("category", newID(), 0, categoryData("cucu", "expense", child)), "invalid_data")
	s.reject(upsert("category", newID(), 0, categoryData("beda jenis", "income", parent)), "invalid_data")
	s.reject(upsert("category", child, childRev, categoryData("K", "income", parent)), "invalid_data")
	self := newID()
	s.reject(upsert("category", self, 0, categoryData("diri", "expense", self)), "invalid_data")
	s.reject(upsert("category", other, otherRev, categoryData("diri", "expense", other)), "invalid_data")
	s.reject(upsert("category", newID(), 0, categoryData("yatim", "expense", newID())), "missing_reference")

	// Induk yang punya anak.
	s.reject(upsert("category", parent, parentRev, categoryData("K", "income", nil)), "in_use")
	s.reject(upsert("category", parent, parentRev, categoryData("K", "expense", other)), "in_use")
	s.reject(upsert("category", parent, parentRev, categoryData("K", "expense", child)), "invalid_data") // lingkaran
	s.reject(remove("category", parent, parentRev), "in_use")
	parentRev = s.apply(upsert("category", parent, parentRev, categoryData("ganti nama", "expense", nil)))

	// Setelah anaknya dihapus, induk bebas lagi.
	childRev = s.apply(remove("category", child, childRev))
	parentRev = s.apply(upsert("category", parent, parentRev, categoryData("K", "income", nil)))
	s.reject(upsert("category", child, childRev, categoryData("pulih", "expense", parent)), "invalid_data")
	parentRev = s.apply(remove("category", parent, parentRev))
	s.reject(upsert("category", child, childRev, categoryData("pulih", "expense", parent)), "deleted_reference")
	s.reject(upsert("category", newID(), 0, categoryData("baru", "income", parent)), "deleted_reference")
	s.apply(upsert("category", child, childRev, categoryData("pulih", "expense", nil)))

	asset := newID()
	s.apply(upsert("asset", asset, 0, assetData("A")))
	for name, use := range map[string]func(id string){
		"transaksi": func(id string) { addTransaction(t, s.id, asset, nil, &id, false) },
		"otomatis":  func(id string) { addRecurringItem(t, s.id, asset, &id) },
		"anggaran":  func(id string) { addBudget(t, s.id, id) },
	} {
		t.Run(name, func(t *testing.T) {
			s.t = t
			id, rev := create("expense", nil)
			use(id)
			s.reject(remove("category", id, rev), "in_use")
		})
	}
	s.t = t

	id, rev := create("expense", nil)
	addTransaction(t, s.id, asset, nil, &id, true)
	s.apply(remove("category", id, rev))
}

// Urutan aset, induk, anak dalam satu request harus bisa diterapkan.
func TestReferencesWithinOneRequest(t *testing.T) {
	s := newSession(t)
	parent, child := newID(), newID()
	out := s.push(
		upsert("category", parent, 0, categoryData("induk", "expense", nil)),
		upsert("category", child, 0, categoryData("anak", "expense", parent)),
	)
	if out[0].Status != "applied" || out[1].Status != "applied" {
		t.Fatalf("%s %s", describe(out[0]), describe(out[1]))
	}
	out = s.push(remove("category", child, 2), remove("category", parent, 1))
	if out[0].Status != "applied" || out[1].Status != "applied" {
		t.Fatalf("%s %s", describe(out[0]), describe(out[1]))
	}
}

func TestSyncPendingDeletion(t *testing.T) {
	s := newSession(t)
	m := upsert("asset", newID(), 0, assetData("A"))
	s.apply(m)
	exec(t, "UPDATE users SET deletion_requested_at = now() WHERE id = $1", s.id)

	for _, body := range []string{pushBody(t, m), pushBody(t, upsert("asset", newID(), 0, assetData("B")))} {
		s.problem(s.do("POST", "/v1/sync/push", s.bearer, body), http.StatusForbidden, api.AccountPendingDeletion)
	}
	if p := s.pull(0, 10); len(p.Changes) != 1 {
		t.Fatalf("pull = %+v", p)
	}
	if count(t, "assets", s.id) != 1 || s.revision() != 1 {
		t.Fatal("data berubah saat akun menunggu dihapus")
	}
}

func TestUnexpectedDatabaseErrorRollsBack(t *testing.T) {
	exec(t, `CREATE FUNCTION test_boom() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'gagal untuk %', NEW.name USING DETAIL = NEW.name; END $$`)
	exec(t, `CREATE TRIGGER test_boom BEFORE INSERT ON categories FOR EACH ROW
		WHEN (NEW.name LIKE 'rahasia%') EXECUTE FUNCTION test_boom()`)
	t.Cleanup(func() {
		exec(t, "DROP TRIGGER test_boom ON categories")
		exec(t, "DROP FUNCTION test_boom()")
	})

	s := newSession(t)
	body := pushBody(t,
		upsert("asset", newID(), 0, with(assetData("rahasia-aset"), "opening_balance_minor", 987654321)),
		upsert("category", newID(), 0, categoryData("rahasia-kategori", "expense", nil)),
	)
	s.problem(s.do("POST", "/v1/sync/push", s.bearer, body), http.StatusInternalServerError, api.InternalError)

	if count(t, "assets", s.id) != 0 || count(t, "applied_mutations", s.id) != 0 || s.revision() != 0 {
		t.Fatal("seluruh request harus dibatalkan")
	}
	logs := s.logs.String()
	if !strings.Contains(logs, "postgres P0001") {
		t.Fatalf("kode error tidak tercatat: %s", logs)
	}
	for _, secret := range []string{"rahasia", "987654321", s.bearer} {
		if strings.Contains(logs, secret) {
			t.Fatalf("log memuat %q: %s", secret, logs)
		}
	}
}

func TestSyncKeepsDataOutOfLogsAndErrors(t *testing.T) {
	s := newSession(t)
	secret := with(assetData("rahasia"), "opening_balance_minor", 987654321)
	responses := []*httptest.ResponseRecorder{
		s.do("POST", "/v1/sync/push", s.bearer, pushBody(t, upsert("asset", newID(), 0, secret))),
		s.do("POST", "/v1/sync/push", s.bearer, pushBody(t, upsert("asset", newID(), 0, with(secret, "kind", "rahasia")))),
		s.do("POST", "/v1/sync/push", s.bearer, pushBody(t, with(upsert("asset", newID(), 0, secret), "entity", "rahasia"))),
		s.do("GET", "/v1/sync/pull?after=rahasia", s.bearer, ""),
	}
	for i, res := range responses {
		if strings.Contains(res.Body.String(), "rahasia") || strings.Contains(res.Body.String(), "987654321") {
			t.Fatalf("respons %d mengutip input: %s", i, res.Body)
		}
	}
	s.pull(0, 10)
	logs := s.logs.String()
	for _, value := range []string{"rahasia", "987654321"} {
		if strings.Contains(logs, value) {
			t.Fatalf("log memuat %q: %s", value, logs)
		}
	}
	if !slices.ContainsFunc(strings.Split(logs, "\n"), func(line string) bool { return strings.Contains(line, `"route":"/v1/sync/push"`) }) {
		t.Fatal("push tidak tercatat")
	}
}
