package dbhandler

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commonaddress "monorepo/bin-common-handler/models/address"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-outdial-manager/models/outdial"
	"monorepo/bin-outdial-manager/models/outdialtarget"
)

const (
	outdialtargetsTable = "outdial_outdialtargets"

	// select query for available outdialtarget get.
	//
	// A destination slot exists only if its target is a non-empty string. A SQL
	// NULL column, a JSON null document, a missing key and an empty target are
	// all the same "no destination", as in the campaign's destination selection.
	// The targets of a deleted or missing outdial are not available.
	// The outer select returns the model columns only, in the model's order.
	outdialTargetSelectAvailable = `
	select
		id,
		outdial_id,

		name,
		detail,

		data,
		status,

		destination_0,
		destination_1,
		destination_2,
		destination_3,
		destination_4,

		try_count_0,
		try_count_1,
		try_count_2,
		try_count_3,
		try_count_4,

		tm_create,
		tm_update,
		tm_delete
	from (
		select
			id,
			outdial_id,

			name,
			detail,

			data,
			status,

			destination_0,
			destination_1,
			destination_2,
			destination_3,
			destination_4,

			try_count_0,
			try_count_1,
			try_count_2,
			try_count_3,
			try_count_4,

			tm_create,
			tm_update,
			tm_delete,

			case when json_type(json_extract(destination_0, '$.target')) = 'STRING'
				and length(json_unquote(json_extract(destination_0, '$.target'))) > 0
				and try_count_0 < ? then 1 else 0 end as des_0,
			case when json_type(json_extract(destination_1, '$.target')) = 'STRING'
				and length(json_unquote(json_extract(destination_1, '$.target'))) > 0
				and try_count_1 < ? then 1 else 0 end as des_1,
			case when json_type(json_extract(destination_2, '$.target')) = 'STRING'
				and length(json_unquote(json_extract(destination_2, '$.target'))) > 0
				and try_count_2 < ? then 1 else 0 end as des_2,
			case when json_type(json_extract(destination_3, '$.target')) = 'STRING'
				and length(json_unquote(json_extract(destination_3, '$.target'))) > 0
				and try_count_3 < ? then 1 else 0 end as des_3,
			case when json_type(json_extract(destination_4, '$.target')) = 'STRING'
				and length(json_unquote(json_extract(destination_4, '$.target'))) > 0
				and try_count_4 < ? then 1 else 0 end as des_4
		from
			outdial_outdialtargets
		where
			outdial_id = ?
			and tm_delete is null
			and exists (
				select 1 from outdial_outdials
				where outdial_outdials.id = outdial_outdialtargets.outdial_id
					and outdial_outdials.tm_delete is null
			)
	) as t
	where
		status = 'idle'
		and des_0 + des_1 + des_2 + des_3 + des_4 > 0
	order by tm_update asc
	limit ?
	`
)

// outdialTargetGetFromRow gets the outdialtarget from the row.
func (h *handler) outdialTargetGetFromRow(row *sql.Rows) (*outdialtarget.OutdialTarget, error) {
	res := &outdialtarget.OutdialTarget{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. outdialTargetGetFromRow. err: %w", err)
	}

	return res, nil
}

// OutdialTargetCreate insert a new outdialtarget record
func (h *handler) OutdialTargetCreate(ctx context.Context, t *outdialtarget.OutdialTarget) error {
	// Use PrepareFields to get field map
	fields, err := commondatabasehandler.PrepareFields(t)
	if err != nil {
		return fmt.Errorf("could not prepare fields. OutdialTargetCreate. err: %w", err)
	}

	// a destination without a target is stored as SQL NULL, not as an empty
	// object or the JSON literal null.
	for field, destination := range map[outdialtarget.Field]*commonaddress.Address{
		outdialtarget.FieldDestination0: t.Destination0,
		outdialtarget.FieldDestination1: t.Destination1,
		outdialtarget.FieldDestination2: t.Destination2,
		outdialtarget.FieldDestination3: t.Destination3,
		outdialtarget.FieldDestination4: t.Destination4,
	} {
		if destination == nil || destination.Target == "" {
			fields[string(field)] = nil
		}
	}

	// Use SetMap instead of Columns/Values
	sb := squirrel.
		Insert(outdialtargetsTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. OutdialTargetCreate. err: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. OutdialTargetCreate. err: %w", err)
	}

	_ = h.outdialTargetUpdateToCache(ctx, t.ID)

	return nil
}

// outdialTargetUpdateToCache gets the outdial from the DB and update the cache.
func (h *handler) outdialTargetUpdateToCache(ctx context.Context, id uuid.UUID) error {

	res, err := h.outdialTargetGetFromDB(ctx, id)
	if err != nil {
		return err
	}

	if err := h.outdialTargetSetToCache(ctx, res); err != nil {
		return err
	}

	return nil
}

// outdialTargetSetToCache sets the given outdialTarget to the cache
func (h *handler) outdialTargetSetToCache(ctx context.Context, t *outdialtarget.OutdialTarget) error {
	if err := h.cache.OutdialTargetSet(ctx, t); err != nil {
		return err
	}

	return nil
}

// outdialTargetGetFromCache returns outdialTarget from the cache if possible.
func (h *handler) outdialTargetGetFromCache(ctx context.Context, id uuid.UUID) (*outdialtarget.OutdialTarget, error) {

	// get from cache
	res, err := h.cache.OutdialTargetGet(ctx, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// outdialTargetGetFromDB gets the outdialTarget info from the db.
func (h *handler) outdialTargetGetFromDB(ctx context.Context, id uuid.UUID) (*outdialtarget.OutdialTarget, error) {
	fields := commondatabasehandler.GetDBFields(&outdialtarget.OutdialTarget{})
	query, args, err := squirrel.
		Select(fields...).
		From(outdialtargetsTable).
		Where(squirrel.Eq{string(outdialtarget.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. outdialTargetGetFromDB. err: %w", err)
	}

	row, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. outdialTargetGetFromDB. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. outdialTargetGetFromDB. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.outdialTargetGetFromRow(row)
	if err != nil {
		return nil, fmt.Errorf("could not get data from row. outdialTargetGetFromDB. id: %s, err: %w", id, err)
	}

	return res, nil
}

// OutdialTargetGet returns outdialtarget.
func (h *handler) OutdialTargetGet(ctx context.Context, id uuid.UUID) (*outdialtarget.OutdialTarget, error) {

	res, err := h.outdialTargetGetFromCache(ctx, id)
	if err == nil {
		return res, nil
	}

	res, err = h.outdialTargetGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	_ = h.outdialTargetUpdateToCache(ctx, id)

	return res, nil
}

// OutdialTargetList returns list of outdialtargets.
func (h *handler) OutdialTargetList(ctx context.Context, token string, size uint64, filters map[outdialtarget.Field]any) ([]*outdialtarget.OutdialTarget, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	fields := commondatabasehandler.GetDBFields(&outdialtarget.OutdialTarget{})
	sb := squirrel.
		Select(fields...).
		From(outdialtargetsTable).
		Where(squirrel.Lt{string(outdialtarget.FieldTMCreate): token}).
		OrderBy(string(outdialtarget.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. OutdialTargetList. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. OutdialTargetList. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. OutdialTargetList. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*outdialtarget.OutdialTarget{}
	for rows.Next() {
		u, err := h.outdialTargetGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. OutdialTargetList, err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. OutdialTargetList. err: %w", err)
	}

	return res, nil
}

// OutdialTargetUpdate updates the outdialtarget with given fields.
func (h *handler) OutdialTargetUpdate(ctx context.Context, id uuid.UUID, fields map[outdialtarget.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	fields[outdialtarget.FieldTMUpdate] = h.utilHandler.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("OutdialTargetUpdate: prepare fields failed: %w", err)
	}

	q := squirrel.Update(outdialtargetsTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(outdialtarget.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("OutdialTargetUpdate: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, sqlStr, args...); err != nil {
		return fmt.Errorf("OutdialTargetUpdate: exec failed: %w", err)
	}

	_ = h.outdialTargetUpdateToCache(ctx, id)
	return nil
}

// OutdialTargetDelete deletes the outdialtarget.
func (h *handler) OutdialTargetDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()

	fields := map[outdialtarget.Field]any{
		outdialtarget.FieldTMUpdate: ts,
		outdialtarget.FieldTMDelete: ts,
	}

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("OutdialTargetDelete: prepare fields failed: %w", err)
	}

	sb := squirrel.Update(outdialtargetsTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(outdialtarget.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("OutdialTargetDelete: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, sqlStr, args...); err != nil {
		return fmt.Errorf("could not execute. OutdialTargetDelete. err: %w", err)
	}

	_ = h.outdialTargetUpdateToCache(ctx, id)

	return nil
}

// OutdialTargetUpdateProgressing updates outdialtarget's basic info.
func (h *handler) OutdialTargetUpdateProgressing(ctx context.Context, id uuid.UUID, destinationIndex int) error {
	q := fmt.Sprintf(`
	update outdial_outdialtargets set
		try_count_%d = try_count_%d + 1,
		status = ?,
		tm_update = ?
	where
		id = ?
	`, destinationIndex, destinationIndex)

	if _, err := h.db.ExecContext(ctx, q, outdialtarget.StatusProgressing, h.utilHandler.TimeNow(), id.Bytes()); err != nil {
		return fmt.Errorf("could not execute the query. OutdialTargetUpdateProgressing. err: %w", err)
	}

	// set to the cache
	_ = h.outdialTargetUpdateToCache(ctx, id)

	return nil
}

// OutdialTargetCountByOutdialIDs returns the number of not deleted targets by status for every
// given outdial id, with one query. An outdial without targets has zeros.
func (h *handler) OutdialTargetCountByOutdialIDs(ctx context.Context, outdialIDs []uuid.UUID) (map[uuid.UUID]*outdial.TargetCounts, error) {
	res := map[uuid.UUID]*outdial.TargetCounts{}
	ids := [][]byte{}
	for _, id := range outdialIDs {
		res[id] = &outdial.TargetCounts{}
		ids = append(ids, id.Bytes())
	}
	if len(ids) == 0 {
		return res, nil
	}

	query, args, err := squirrel.
		Select(string(outdialtarget.FieldOutdialID), string(outdialtarget.FieldStatus), "count(*)").
		From(outdialtargetsTable).
		Where(squirrel.Eq{string(outdialtarget.FieldOutdialID): ids}).
		Where(squirrel.Eq{string(outdialtarget.FieldTMDelete): nil}).
		GroupBy(string(outdialtarget.FieldOutdialID), string(outdialtarget.FieldStatus)).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. OutdialTargetCountByOutdialIDs. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. OutdialTargetCountByOutdialIDs. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	for rows.Next() {
		var outdialID []byte
		var status sql.NullString
		var count int
		if err := rows.Scan(&outdialID, &status, &count); err != nil {
			return nil, fmt.Errorf("could not scan the row. OutdialTargetCountByOutdialIDs. err: %w", err)
		}

		counts, ok := res[uuid.FromBytesOrNil(outdialID)]
		if !ok {
			return nil, fmt.Errorf("unexpected outdial id. OutdialTargetCountByOutdialIDs. outdial_id: %x", outdialID)
		}

		// a row with any other status is not counted
		switch outdialtarget.Status(status.String) {
		case outdialtarget.StatusIdle:
			counts.Idle += count
		case outdialtarget.StatusProgressing:
			counts.Progressing += count
		case outdialtarget.StatusDone:
			counts.Done += count
		default:
			continue
		}
		counts.Total += count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("could not iterate the rows. OutdialTargetCountByOutdialIDs. err: %w", err)
	}

	return res, nil
}

// OutdialTargetGetAvailable returns available outdialtargets.
func (h *handler) OutdialTargetGetAvailable(
	ctx context.Context,
	outdialID uuid.UUID,
	tryCount0 int,
	tryCount1 int,
	tryCount2 int,
	tryCount3 int,
	tryCount4 int,
	limit uint64,
) ([]*outdialtarget.OutdialTarget, error) {

	// prepare
	stmt, err := h.db.PrepareContext(ctx, outdialTargetSelectAvailable)
	if err != nil {
		return nil, fmt.Errorf("could not prepare. OutdialTargetGetAvailable. err: %w", err)
	}
	defer func() {
		_ = stmt.Close()
	}()

	// query
	rows, err := stmt.QueryContext(ctx, tryCount0, tryCount1, tryCount2, tryCount3, tryCount4, outdialID.Bytes(), limit)
	if err != nil {
		return nil, fmt.Errorf("could not query. OutdialTargetGetAvailable. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*outdialtarget.OutdialTarget{}
	for rows.Next() {
		u, err := h.outdialTargetGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not scan the row. OutdialTargetGetAvailable. err: %w", err)
		}

		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("could not iterate the rows. OutdialTargetGetAvailable. err: %w", err)
	}

	return res, nil
}
