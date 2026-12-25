package syncer

import (
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

// Konversi nilai antara kontrak API dan PostgreSQL. Tahun dibatasi 1 sampai
// 9999 supaya selalu bisa ditulis kembali sebagai JSON.

const localLayout = "2006-01-02T15:04"

func realYear(t time.Time) bool { return t.Year() >= 1 && t.Year() <= 9999 }

// instant menyamakan waktu dengan presisi PostgreSQL.
func instant(t time.Time) (time.Time, bool) {
	t = t.UTC().Truncate(time.Microsecond)
	return t, realYear(t)
}

func optionalInstant(t *time.Time) (*time.Time, bool) {
	if t == nil {
		return nil, true
	}
	v, ok := instant(*t)
	return &v, ok
}

// parseLocal menolak tanggal dan jam yang tidak nyata, mis. 2026-02-31 atau 25:61.
func parseLocal(s string) (time.Time, bool) {
	t, err := time.Parse(localLayout, s)
	return t, err == nil && realYear(t)
}

func timestamptz(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

func fromTimestamptz(v pgtype.Timestamptz) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time.UTC()
	return &t
}

func date(d openapi_types.Date) pgtype.Date { return pgtype.Date{Time: d.Time, Valid: true} }

func optionalDate(d *openapi_types.Date) pgtype.Date {
	if d == nil {
		return pgtype.Date{}
	}
	return date(*d)
}

func fromDate(v pgtype.Date) openapi_types.Date { return openapi_types.Date{Time: v.Time} }

func fromOptionalDate(v pgtype.Date) *openapi_types.Date {
	if !v.Valid {
		return nil
	}
	d := fromDate(v)
	return &d
}

// timeOfDay mengubah "08:00" menjadi tipe time PostgreSQL.
func timeOfDay(s string) (pgtype.Time, bool) {
	t, err := time.Parse("15:04", s)
	micros := int64(t.Hour()*60+t.Minute()) * time.Minute.Microseconds()
	return pgtype.Time{Microseconds: micros, Valid: true}, err == nil
}

func fromTimeOfDay(v pgtype.Time) string {
	minutes := v.Microseconds / time.Minute.Microseconds()
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

// Nilai sudah dibatasi skema, jadi konversi ke smallint tidak memotong.
func int2(v *int) pgtype.Int2 {
	if v == nil {
		return pgtype.Int2{}
	}
	return pgtype.Int2{Int16: int16(*v), Valid: true}
}

func fromInt2(v pgtype.Int2) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int16)
	return &n
}
