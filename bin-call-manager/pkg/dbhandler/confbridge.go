package dbhandler

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Masterminds/squirrel"
	uuid "github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-call-manager/models/confbridge"
)

var (
	confbridgeTable = "call_confbridges"
)

// confbridgeGetFromRow gets the confbridge from the row.
func (h *handler) confbridgeGetFromRow(row *sql.Rows) (*confbridge.Confbridge, error) {
	res := &confbridge.Confbridge{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. confbridgeGetFromRow. err: %w", err)
	}

	// Initialize nil slices/maps to empty
	if res.ChannelCallIDs == nil {
		res.ChannelCallIDs = map[string]uuid.UUID{}
	}
	if res.RecordingIDs == nil {
		res.RecordingIDs = []uuid.UUID{}
	}
	if res.ExternalMediaIDs == nil {
		res.ExternalMediaIDs = []uuid.UUID{}
	}
	if res.Flags == nil {
		res.Flags = []confbridge.Flag{}
	}

	return res, nil
}

// ConfbridgeCreate creates a new confbridge record.
func (h *handler) ConfbridgeCreate(ctx context.Context, cb *confbridge.Confbridge) error {
	now := h.utilHandler.TimeNow()

	// Set timestamps
	cb.TMCreate = now
	cb.TMUpdate = nil
	cb.TMDelete = nil

	// Initialize nil slices/maps
	if cb.Flags == nil {
		cb.Flags = []confbridge.Flag{}
	}
	if cb.ChannelCallIDs == nil {
		cb.ChannelCallIDs = map[string]uuid.UUID{}
	}
	if cb.RecordingIDs == nil {
		cb.RecordingIDs = []uuid.UUID{}
	}
	if cb.ExternalMediaIDs == nil {
		cb.ExternalMediaIDs = []uuid.UUID{}
	}

	// Use PrepareFields to get field map
	fields, err := commondatabasehandler.PrepareFields(cb)
	if err != nil {
		return fmt.Errorf("could not prepare fields. ConfbridgeCreate. err: %w", err)
	}

	// Use SetMap instead of Columns/Values
	sb := squirrel.
		Insert(confbridgeTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. ConfbridgeCreate. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, query, args...); err != nil {
		return fmt.Errorf("could not execute. ConfbridgeCreate. err: %w", err)
	}

	// update the cache
	_ = h.confbridgeUpdateToCache(ctx, cb.ID)

	return nil
}

// confbridgeGetFromCache returns conference from the cache if possible.
func (h *handler) confbridgeGetFromCache(ctx context.Context, id uuid.UUID) (*confbridge.Confbridge, error) {
	res, err := h.cache.ConfbridgeGet(ctx, id)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// confbridgeGetFromDB gets confbridge.
func (h *handler) confbridgeGetFromDB(ctx context.Context, id uuid.UUID) (*confbridge.Confbridge, error) {
	fields := commondatabasehandler.GetDBFields(&confbridge.Confbridge{})
	query, args, err := squirrel.
		Select(fields...).
		From(confbridgeTable).
		Where(squirrel.Eq{string(confbridge.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. confbridgeGetFromDB. err: %w", err)
	}

	row, err := queryContext(ctx, h.db, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. ConfbridgeGetFromDB. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. confbridgeGetFromDB. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.confbridgeGetFromRow(row)
	if err != nil {
		return nil, fmt.Errorf("could not get confbridge. ConfbridgeGetFromDB, err: %w", err)
	}

	return res, nil
}

// confbridgeUpdateToCache gets the confbridge from the DB and update the cache.
func (h *handler) confbridgeUpdateToCache(ctx context.Context, id uuid.UUID) error {
	res, err := h.confbridgeGetFromDB(ctx, id)
	if err != nil {
		logrus.Errorf("Could not get confbridge from the DB. err: %v", err)
		return err
	}

	if err := h.confbridgeSetToCache(ctx, res); err != nil {
		logrus.Errorf("Could not set confbridge to the cache. err: %v", err)
		return err
	}

	return nil
}

// confbridgeSetToCache sets the given conference to the cache
func (h *handler) confbridgeSetToCache(ctx context.Context, data *confbridge.Confbridge) error {
	if err := h.cache.ConfbridgeSet(ctx, data); err != nil {
		return err
	}
	return nil
}

// ConfbridgeGetFromDB returns the confbridge read from the database. It neither reads nor writes the cache, so it is
// the read for a decision that must not use a stale value, e.g. which bridge the confbridge has.
func (h *handler) ConfbridgeGetFromDB(ctx context.Context, id uuid.UUID) (*confbridge.Confbridge, error) {
	return h.confbridgeGetFromDB(ctx, id)
}

// ConfbridgeGet gets conference.
func (h *handler) ConfbridgeGet(ctx context.Context, id uuid.UUID) (*confbridge.Confbridge, error) {
	res, err := h.confbridgeGetFromCache(ctx, id)
	if err == nil {
		return res, nil
	}

	res, err = h.confbridgeGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	// set to the cache
	_ = h.confbridgeSetToCache(ctx, res)

	return res, nil
}

// ConfbridgeGetByBridgeID gets confbridge by the bridgeID.
func (h *handler) ConfbridgeGetByBridgeID(ctx context.Context, bridgeID string) (*confbridge.Confbridge, error) {
	fields := commondatabasehandler.GetDBFields(&confbridge.Confbridge{})
	query, args, err := squirrel.
		Select(fields...).
		From(confbridgeTable).
		Where(squirrel.Eq{string(confbridge.FieldBridgeID): bridgeID}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. ConfbridgeGetByBridgeID. err: %w", err)
	}

	row, err := queryContext(ctx, h.db, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. ConfbridgeGetByBridgeID. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. ConfbridgeGetByBridgeID. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.confbridgeGetFromRow(row)
	if err != nil {
		return nil, fmt.Errorf("could not get call. ConfbridgeGetByBridgeID, err: %w", err)
	}

	return res, nil
}

// ConfbridgeGets returns a list of confbridges.
func (h *handler) ConfbridgeList(ctx context.Context, size uint64, token string, filters map[confbridge.Field]any) ([]*confbridge.Confbridge, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	dbFields := commondatabasehandler.GetDBFields(&confbridge.Confbridge{})
	sb := squirrel.
		Select(dbFields...).
		From(confbridgeTable).
		Where(squirrel.Lt{string(confbridge.FieldTMCreate): token}).
		OrderBy(string(confbridge.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. ConfbridgeGets. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. ConfbridgeGets. err: %w", err)
	}

	rows, err := queryContext(ctx, h.db, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. ConfbridgeGets. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*confbridge.Confbridge{}
	for rows.Next() {
		u, err := h.confbridgeGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. confbridgeGetFromRow, err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. ConfbridgeGets. err: %w", err)
	}

	return res, nil
}

// ConfbridgeUpdate updates confbridge fields using a generic typed field map
func (h *handler) ConfbridgeUpdate(ctx context.Context, id uuid.UUID, fields map[confbridge.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	fields[confbridge.FieldTMUpdate] = h.utilHandler.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("ConfbridgeUpdate: prepare fields failed: %w", err)
	}

	q := squirrel.Update(confbridgeTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(confbridge.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("ConfbridgeUpdate: build SQL failed: %w", err)
	}

	if _, err := execContext(ctx, h.db, sqlStr, args...); err != nil {
		return fmt.Errorf("ConfbridgeUpdate: exec failed: %w", err)
	}

	_ = h.confbridgeUpdateToCache(ctx, id)
	return nil
}

// ConfbridgeSetBridgeIDIfOpen records the bridge id only when the confbridge is not ending and still has the expected
// bridge id. An empty expected value matches a NULL and an empty bridge id. It returns true only when this call recorded the id.
//
// bridgeID must differ from expectBridgeID, so that every matched row really changes and RowsAffected is reliable.
// The status condition keeps the rows that have no status (NULL or empty). The cache is refreshed from the database
// whether or not this call recorded the id, so a stale entry heals.
func (h *handler) ConfbridgeSetBridgeIDIfOpen(ctx context.Context, id uuid.UUID, expectBridgeID string, bridgeID string) (bool, error) {
	var condBridge squirrel.Sqlizer = squirrel.Eq{string(confbridge.FieldBridgeID): expectBridgeID}
	if expectBridgeID == "" {
		condBridge = squirrel.Or{
			squirrel.Eq{string(confbridge.FieldBridgeID): nil},
			squirrel.Eq{string(confbridge.FieldBridgeID): ""},
		}
	}

	q, args, err := squirrel.
		Update(confbridgeTable).
		Set(string(confbridge.FieldBridgeID), bridgeID).
		Set(string(confbridge.FieldTMUpdate), h.utilHandler.TimeNow()).
		Where(squirrel.Eq{string(confbridge.FieldID): id.Bytes()}).
		Where(condBridge).
		Where(squirrel.Eq{string(confbridge.FieldTMDelete): nil}).
		Where(squirrel.Or{
			squirrel.Eq{string(confbridge.FieldStatus): nil},
			squirrel.NotEq{string(confbridge.FieldStatus): []string{
				string(confbridge.StatusTerminating),
				string(confbridge.StatusTerminated),
			}},
		}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return false, fmt.Errorf("could not build query. ConfbridgeSetBridgeIDIfOpen. err: %w", err)
	}

	res, err := execContext(ctx, h.db, q, args...)
	if err != nil {
		return false, fmt.Errorf("could not execute. ConfbridgeSetBridgeIDIfOpen. err: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("could not get the affected rows. ConfbridgeSetBridgeIDIfOpen. err: %w", err)
	}

	_ = h.confbridgeUpdateToCache(ctx, id)

	return n > 0, nil
}

// ConfbridgeDelete ends the conference
func (h *handler) ConfbridgeDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()
	return h.ConfbridgeUpdate(ctx, id, map[confbridge.Field]any{
		confbridge.FieldTMDelete: ts,
	})
}

// ConfbridgeSetRecordingID sets the conference's recording_id.
func (h *handler) ConfbridgeSetRecordingID(ctx context.Context, id uuid.UUID, recordingID uuid.UUID) error {
	return h.ConfbridgeUpdate(ctx, id, map[confbridge.Field]any{
		confbridge.FieldRecordingID: recordingID,
	})
}

// buildConfbridgeAddRecordingIDs builds the ConfbridgeAddRecordingIDs statement.
//
// WHY squirrel.Expr: MySQL json_array_append has no squirrel builder form; see
// json_expr.go.
//
// recordingID.String(): fixed in VOIP-1305 (historically bound .Bytes(), which
// stored malformed elements; see the backfill migration in bin-dbscheme-manager).
func buildConfbridgeAddRecordingIDs(id, recordingID uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	return squirrel.
		Update(confbridgeTable).
		Set(string(confbridge.FieldRecordingIDs), exprJSONArrayAppend(string(confbridge.FieldRecordingIDs), recordingID.String())).
		Set(string(confbridge.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(confbridge.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// ConfbridgeAddRecordingIDs adds the record file to the bridge's record_files.
func (h *handler) ConfbridgeAddRecordingIDs(ctx context.Context, id uuid.UUID, recordingID uuid.UUID) error {
	q, args, err := buildConfbridgeAddRecordingIDs(id, recordingID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. ConfbridgeAddRecordingIDs. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. ConfbridgeAddRecordingIDs. err: %w", err)
	}

	_ = h.confbridgeUpdateToCache(ctx, id)
	return nil
}

// buildConfbridgeAddExternalMediaID builds the ConfbridgeAddExternalMediaID statement.
//
// WHY squirrel.Expr: MySQL json_array_append has no squirrel builder form; see
// json_expr.go.
func buildConfbridgeAddExternalMediaID(id, externalMediaID uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	return squirrel.
		Update(confbridgeTable).
		Set(string(confbridge.FieldExternalMediaIDs), exprJSONArrayAppend(string(confbridge.FieldExternalMediaIDs), externalMediaID.String())).
		Set(string(confbridge.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(confbridge.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// ConfbridgeAddExternalMediaID adds the external media id to the confbridge's external_media_ids.
func (h *handler) ConfbridgeAddExternalMediaID(ctx context.Context, id, externalMediaID uuid.UUID) error {
	q, args, err := buildConfbridgeAddExternalMediaID(id, externalMediaID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. ConfbridgeAddExternalMediaID. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. ConfbridgeAddExternalMediaID. err: %w", err)
	}

	_ = h.confbridgeUpdateToCache(ctx, id)
	return nil
}

// buildConfbridgeRemoveExternalMediaID builds the ConfbridgeRemoveExternalMediaID statement.
//
// WHY squirrel.Expr: the guarded IF(json_search(...) IS NOT NULL, json_remove(...), col)
// form has no squirrel builder equivalent; see json_expr.go. The value is bound
// twice, matching the pre-migration argument list.
func buildConfbridgeRemoveExternalMediaID(id, externalMediaID uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	return squirrel.
		Update(confbridgeTable).
		Set(string(confbridge.FieldExternalMediaIDs), exprJSONArrayRemoveByValueIfPresent(string(confbridge.FieldExternalMediaIDs), externalMediaID.String())).
		Set(string(confbridge.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(confbridge.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// ConfbridgeRemoveExternalMediaID removes the external media id from the confbridge's external_media_ids.
func (h *handler) ConfbridgeRemoveExternalMediaID(ctx context.Context, id, externalMediaID uuid.UUID) error {
	q, args, err := buildConfbridgeRemoveExternalMediaID(id, externalMediaID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. ConfbridgeRemoveExternalMediaID. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. ConfbridgeRemoveExternalMediaID. err: %w", err)
	}

	_ = h.confbridgeUpdateToCache(ctx, id)
	return nil
}

// buildConfbridgeAddChannelCallID builds the ConfbridgeAddChannelCallID statement.
//
// WHY squirrel.Expr: MySQL json_insert has no squirrel builder form; see
// json_expr.go. Both the JSON path and the value stay bound as query arguments
// (never interpolated), which is the pattern channel.go's ChannelSetDataItem is
// also converted to.
func buildConfbridgeAddChannelCallID(id uuid.UUID, channelID string, callID uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	key := fmt.Sprintf("$.\"%s\"", channelID)
	return squirrel.
		Update(confbridgeTable).
		Set(
			string(confbridge.FieldChannelCallIDs),
			squirrel.Expr("json_insert("+string(confbridge.FieldChannelCallIDs)+", ?, ?)", key, callID.String()),
		).
		Set(string(confbridge.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(confbridge.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// ConfbridgeAddChannelCallID adds the call/channel id info
func (h *handler) ConfbridgeAddChannelCallID(ctx context.Context, id uuid.UUID, channelID string, callID uuid.UUID) error {
	q, args, err := buildConfbridgeAddChannelCallID(id, channelID, callID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. ConfbridgeAddChannelCallID. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. ConfbridgeAddChannelCallID. err: %w", err)
	}

	_ = h.confbridgeUpdateToCache(ctx, id)
	return nil
}

// buildConfbridgeRemoveChannelCallID builds the ConfbridgeRemoveChannelCallID statement.
//
// WHY squirrel.Expr: MySQL json_remove has no squirrel builder form; see
// json_expr.go. This is the remove-by-path form (one bound path argument), not
// the remove-by-value form used for the array columns.
func buildConfbridgeRemoveChannelCallID(id uuid.UUID, channelID string, tmUpdate any) squirrel.UpdateBuilder {
	key := fmt.Sprintf("$.\"%s\"", channelID)
	return squirrel.
		Update(confbridgeTable).
		Set(
			string(confbridge.FieldChannelCallIDs),
			squirrel.Expr("json_remove("+string(confbridge.FieldChannelCallIDs)+", ?)", key),
		).
		Set(string(confbridge.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(confbridge.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// ConfbridgeRemoveChannelCallID removes the channel/call id info
func (h *handler) ConfbridgeRemoveChannelCallID(ctx context.Context, id uuid.UUID, channelID string) error {
	q, args, err := buildConfbridgeRemoveChannelCallID(id, channelID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. ConfbridgeRemoveChannelCallID. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. ConfbridgeRemoveChannelCallID. err: %w", err)
	}

	_ = h.confbridgeUpdateToCache(ctx, id)
	return nil
}

// ConfbridgeSetFlags sets the confbridge's flags
func (h *handler) ConfbridgeSetFlags(ctx context.Context, id uuid.UUID, flags []confbridge.Flag) error {
	// normalizeSlice preserves this site's pre-migration behavior: a nil flags
	// slice must be stored as the JSON literal "[]", not "null". See the R-A
	// write table in normalization.go ("confbridge.Flags | ConfbridgeSetFlags |
	// YES nil->[]"). Without it, the map-based PrepareFields path would
	// json.Marshal the nil slice to "null".
	return h.ConfbridgeUpdate(ctx, id, map[confbridge.Field]any{
		confbridge.FieldFlags: normalizeSlice(flags),
	})
}

// ConfbridgeSetStatus sets the status
func (h *handler) ConfbridgeSetStatus(ctx context.Context, id uuid.UUID, status confbridge.Status) error {
	return h.ConfbridgeUpdate(ctx, id, map[confbridge.Field]any{
		confbridge.FieldStatus: status,
	})
}
