package syncer

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

type recurringGroups struct{}

func recurringGroupRecord(row database.RecurringGroup) record {
	return record{
		id:       row.ID,
		revision: row.Revision,
		deleted:  row.DeletedAt.Valid,
		data: api.RecurringGroupData{
			Name:           row.Name,
			Description:    row.Description,
			IsActive:       row.IsActive,
			IsPaused:       row.IsPaused,
			PauseStartAt:   fromTimestamptz(row.PauseStartAt),
			PauseEndAt:     fromTimestamptz(row.PauseEndAt),
			Frequency:      api.RecurringGroupDataFrequency(row.Frequency),
			ScheduleTime:   fromTimeOfDay(row.ScheduleTime),
			DayOfWeek:      fromInt2(row.DayOfWeek),
			DayOfMonth:     fromInt2(row.DayOfMonth),
			MonthOfYear:    fromInt2(row.MonthOfYear),
			IntervalDays:   int(row.IntervalDays),
			ActiveDaysMask: int(row.ActiveDaysMask),
			StartOn:        fromDate(row.StartOn),
			EndOn:          fromOptionalDate(row.EndOn),
			EffectiveFrom:  row.EffectiveFrom.Time.Format(localLayout),
			CreatedAt:      row.CreatedAt.UTC(),
		},
	}
}

func (recurringGroups) find(ctx context.Context, s scope, id string) (*record, error) {
	row, err := s.q.GetRecurringGroup(ctx, database.GetRecurringGroupParams{UserID: s.userID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := recurringGroupRecord(row)
	return &r, nil
}

func (recurringGroups) changes(ctx context.Context, s scope, after int64, limit int32) ([]record, error) {
	rows, err := s.q.ListRecurringGroupChanges(ctx, database.ListRecurringGroupChangesParams{UserID: s.userID, After: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	records := make([]record, len(rows))
	for i, row := range rows {
		records[i] = recurringGroupRecord(row)
	}
	return records, nil
}

func (recurringGroups) decode(_ string, data any) (payload, api.MutationResultCode) {
	var g recurringGroupPayload
	if !decodeData("RecurringGroupData", data, &g.data) {
		return nil, api.InvalidData
	}
	d := &g.data
	var ok [6]bool
	d.CreatedAt, ok[0] = instant(d.CreatedAt)
	d.PauseStartAt, ok[1] = optionalInstant(d.PauseStartAt)
	d.PauseEndAt, ok[2] = optionalInstant(d.PauseEndAt)
	g.scheduleTime, ok[3] = timeOfDay(d.ScheduleTime)
	g.effectiveFrom, ok[4] = parseLocal(d.EffectiveFrom)
	ok[5] = realYear(d.StartOn.Time) &&
		(d.EndOn == nil || realYear(d.EndOn.Time) && !d.EndOn.Time.Before(d.StartOn.Time))
	if ok != [6]bool{true, true, true, true, true, true} {
		return nil, api.InvalidData
	}
	return g, ""
}

func (recurringGroups) inUse(ctx context.Context, s scope, id string) (bool, error) {
	return s.q.RecurringGroupHasItems(ctx, database.RecurringGroupHasItemsParams{UserID: s.userID, ID: id})
}

func (recurringGroups) remove(ctx context.Context, s scope, current record, revision int64) error {
	return s.q.DeleteRecurringGroup(ctx, database.DeleteRecurringGroupParams{UserID: s.userID, ID: current.id, Revision: revision})
}

type recurringGroupPayload struct {
	data          api.RecurringGroupData
	scheduleTime  pgtype.Time
	effectiveFrom time.Time
}

func (g recurringGroupPayload) duplicates(current record) bool {
	mine, theirs := g.data, current.data.(api.RecurringGroupData)
	mine.CreatedAt, theirs.CreatedAt = time.Time{}, time.Time{}
	return !current.deleted && sameJSON(mine, theirs)
}

func (recurringGroupPayload) check(context.Context, scope, string, *record) (api.MutationResultCode, error) {
	return "", nil
}

func (g recurringGroupPayload) save(ctx context.Context, s scope, id string, revision int64) error {
	d := g.data
	return s.q.UpsertRecurringGroup(ctx, database.UpsertRecurringGroupParams{
		UserID:         s.userID,
		ID:             id,
		Name:           d.Name,
		Description:    d.Description,
		IsActive:       d.IsActive,
		IsPaused:       d.IsPaused,
		PauseStartAt:   timestamptz(d.PauseStartAt),
		PauseEndAt:     timestamptz(d.PauseEndAt),
		Frequency:      string(d.Frequency),
		ScheduleTime:   g.scheduleTime,
		DayOfWeek:      int2(d.DayOfWeek),
		DayOfMonth:     int2(d.DayOfMonth),
		MonthOfYear:    int2(d.MonthOfYear),
		IntervalDays:   int16(d.IntervalDays),
		ActiveDaysMask: int16(d.ActiveDaysMask),
		StartOn:        date(d.StartOn),
		EndOn:          optionalDate(d.EndOn),
		EffectiveFrom:  pgtype.Timestamp{Time: g.effectiveFrom, Valid: true},
		Revision:       revision,
		CreatedAt:      d.CreatedAt,
	})
}
