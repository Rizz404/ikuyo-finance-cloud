package syncer

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	openapi "github.com/Rizz404/ikuyo-finance-cloud/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
)

const maxMutations = 200

var schemas = loadSchemas()

func loadSchemas() openapi3.Schemas {
	doc, err := openapi3.NewLoader().LoadFromData(openapi.Spec)
	if err != nil {
		panic("openapi.yaml tertanam tidak bisa dibaca: " + err.Error())
	}
	return doc.Components.Schemas
}

// Error dari kin-openapi mengutip nilai yang salah, jadi tidak pernah diteruskan.
func matches(schema string, value any) bool {
	return schemas[schema].Value.VisitJSON(value, openapi3.FailFast()) == nil
}

// Mutation adalah satu perubahan yang amplopnya sudah sah. Isi data belum diperiksa.
type Mutation struct {
	ID           uuid.UUID
	Entity       api.EntityType
	EntityID     string
	Operation    api.Operation
	BaseRevision int64
	data         any
	hasData      bool
	hash         []byte
}

type PushRequest struct {
	Epoch     uuid.UUID
	Mutations []Mutation
}

// ParsePush memeriksa bentuk request. body harus hasil decode dengan UseNumber.
// false berarti seluruh request ditolak.
func ParsePush(body any) (PushRequest, bool) {
	var request PushRequest
	object, ok := body.(map[string]any)
	if !ok || len(object) != 2 {
		return request, false
	}
	if request.Epoch, ok = parseUUID(object["sync_epoch"]); !ok {
		return request, false
	}
	items, ok := object["mutations"].([]any)
	if !ok || len(items) == 0 || len(items) > maxMutations {
		return request, false
	}

	request.Mutations = make([]Mutation, len(items))
	for i, item := range items {
		if request.Mutations[i], ok = parseMutation(item); !ok {
			return request, false
		}
	}
	return request, true
}

// parseUUID hanya menerima bentuk baku 36 karakter.
func parseUUID(value any) (uuid.UUID, bool) {
	text, ok := value.(string)
	if !ok || len(text) != 36 {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(text)
	return id, err == nil
}

func parseMutation(item any) (Mutation, bool) {
	if !matches("MutationBase", item) {
		return Mutation{}, false
	}
	fields := item.(map[string]any)

	// Format uuid tidak diperiksa kin-openapi.
	id, ok := parseUUID(fields["mutation_id"])
	if !ok {
		return Mutation{}, false
	}
	base, err := fields["base_revision"].(json.Number).Int64()
	if err != nil {
		return Mutation{}, false
	}
	m := Mutation{
		ID:           id,
		Entity:       api.EntityType(fields["entity"].(string)),
		EntityID:     fields["id"].(string),
		Operation:    api.Operation(fields["operation"].(string)),
		BaseRevision: base,
	}
	m.data, m.hasData = fields["data"]

	// json.Marshal mengurutkan key, jadi urutan dan spasi tidak memengaruhi hash.
	content := map[string]any{}
	for _, key := range []string{"entity", "id", "operation", "base_revision", "data"} {
		if value, ok := fields[key]; ok {
			content[key] = value
		}
	}
	canonical, err := json.Marshal(content)
	if err != nil {
		return Mutation{}, false
	}
	sum := sha256.Sum256(canonical)
	m.hash = sum[:]
	return m, true
}

// decodeData memvalidasi data terhadap skema, lalu mengisinya ke into. Decode
// menolak angka yang lolos skema tetapi bukan integer, mis. 1.0.
func decodeData(schema string, data, into any) bool {
	if !matches(schema, data) {
		return false
	}
	// PostgreSQL tidak bisa menyimpan NUL di teks.
	for _, value := range data.(map[string]any) {
		if text, ok := value.(string); ok && strings.ContainsRune(text, 0) {
			return false
		}
	}
	raw, err := json.Marshal(data)
	return err == nil && json.Unmarshal(raw, into) == nil
}

// instant menyamakan waktu dengan presisi PostgreSQL dan menolak tahun yang
// tidak bisa ditulis kembali sebagai JSON.
func instant(t time.Time) (time.Time, bool) {
	t = t.UTC().Truncate(time.Microsecond)
	return t, t.Year() >= 1 && t.Year() <= 9999
}
