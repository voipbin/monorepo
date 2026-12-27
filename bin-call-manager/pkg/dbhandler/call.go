package dbhandler

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"time"

	"github.com/Masterminds/squirrel"
	uuid "github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	fmaction "monorepo/bin-flow-manager/models/action"
	rmroute "monorepo/bin-route-manager/models/route"

	"monorepo/bin-call-manager/models/call"
)

var (
	callTable = "call_calls"
)

// callGetFromRow gets the call from the row.
func (h *handler) callGetFromRow(row *sql.Rows) (*call.Call, error) {
	res := &call.Call{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. callGetFromRow. err: %w", err)
	}

	// Initialize nil slices/maps to empty
	if res.ChainedCallIDs == nil {
		res.ChainedCallIDs = []uuid.UUID{}
	}
	if res.RecordingIDs == nil {
		res.RecordingIDs = []uuid.UUID{}
	}
	if res.ExternalMediaIDs == nil {
		res.ExternalMediaIDs = []uuid.UUID{}
	}
	if res.Data == nil {
		res.Data = map[call.DataType]string{}
	}
	if res.Metadata == nil {
		res.Metadata = map[string]interface{}{}
	}
	if res.Dialroutes == nil {
		res.Dialroutes = []rmroute.Route{}
	}

	return res, nil
}

// CallCreate creates new call record.
func (h *handler) CallCreate(ctx context.Context, c *call.Call) error {
	now := h.utilHandler.TimeNow()

	// Set timestamps
	c.TMCreate = now
	c.TMUpdate = nil
	c.TMDelete = nil
	c.TMRinging = nil
	c.TMProgressing = nil
	c.TMHangup = nil

	// Initialize nil slices
	if c.ChainedCallIDs == nil {
		c.ChainedCallIDs = []uuid.UUID{}
	}
	if c.RecordingIDs == nil {
		c.RecordingIDs = []uuid.UUID{}
	}
	if c.ExternalMediaIDs == nil {
		c.ExternalMediaIDs = []uuid.UUID{}
	}
	if c.Metadata == nil {
		c.Metadata = map[string]interface{}{}
	}
	if c.Dialroutes == nil {
		c.Dialroutes = []rmroute.Route{}
	}

	// Use PrepareFields to get field map
	fields, err := commondatabasehandler.PrepareFields(c)
	if err != nil {
		return fmt.Errorf("could not prepare fields. CallCreate. err: %w", err)
	}

	// Add source_target and destination_target for indexed search
	fields["source_target"] = c.Source.Target
	fields["destination_target"] = c.Destination.Target

	// Use SetMap instead of Columns/Values
	sb := squirrel.
		Insert(callTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. CallCreate. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, query, args...); err != nil {
		return fmt.Errorf("could not execute query. CallCreate. err: %w", err)
	}

	// update the cache
	_ = h.callUpdateToCache(ctx, c.ID)

	return nil
}

// CallGet returns call.
func (h *handler) CallGet(ctx context.Context, id uuid.UUID) (*call.Call, error) {
	res, err := h.callGetFromCache(ctx, id)
	if err == nil {
		return res, nil
	}

	res, err = h.callGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	// set to the cache
	_ = h.callSetToCache(ctx, res)

	return res, nil
}

// CallGetByChannelID returns call by channelID.
func (h *handler) CallGetByChannelID(ctx context.Context, channelID string) (*call.Call, error) {
	fields := commondatabasehandler.GetDBFields(&call.Call{})
	query, args, err := squirrel.
		Select(fields...).
		From(callTable).
		Where(squirrel.Eq{string(call.FieldChannelID): channelID}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. CallGetByChannelID. err: %w", err)
	}

	row, err := queryContext(ctx, h.db, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. CallGetByChannelID. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. CallGetByChannelID. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.callGetFromRow(row)
	if err != nil {
		return nil, fmt.Errorf("could not get call. CallGetByChannelID, err: %w", err)
	}

	return res, nil
}

// CallGets returns a list of calls.
func (h *handler) CallList(ctx context.Context, size uint64, token string, filters map[call.Field]any) ([]*call.Call, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	dbFields := commondatabasehandler.GetDBFields(&call.Call{})
	sb := squirrel.
		Select(dbFields...).
		From(callTable).
		Where(squirrel.Lt{string(call.FieldTMCreate): token}).
		OrderBy(string(call.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. CallGets. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. CallGets. err: %w", err)
	}

	rows, err := queryContext(ctx, h.db, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. CallGets. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*call.Call{}
	for rows.Next() {
		u, err := h.callGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. CallGets, err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. CallGets. err: %w", err)
	}

	return res, nil
}

// CallUpdate updates call fields using a generic typed field map
func (h *handler) CallUpdate(ctx context.Context, id uuid.UUID, fields map[call.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	// Only set TMUpdate if it's not already provided
	if _, ok := fields[call.FieldTMUpdate]; !ok {
		fields[call.FieldTMUpdate] = h.utilHandler.TimeNow()
	}

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("CallUpdate: prepare fields failed: %w", err)
	}

	q := squirrel.Update(callTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("CallUpdate: build SQL failed: %w", err)
	}

	if _, err := execContext(ctx, h.db, sqlStr, args...); err != nil {
		return fmt.Errorf("CallUpdate: exec failed: %w", err)
	}

	_ = h.callUpdateToCache(ctx, id)
	return nil
}

// CallSetBridgeID sets the call bridge id
func (h *handler) CallSetBridgeID(ctx context.Context, id uuid.UUID, bridgeID string) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldBridgeID: bridgeID,
	})
}

// CallSetStatusRinging sets the call status to ringing
func (h *handler) CallSetStatusRinging(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldStatus:    call.StatusRinging,
		call.FieldTMRinging: ts,
		call.FieldTMUpdate:  ts,
	})
}

// CallSetStatusProgressing sets the call status to progressing
func (h *handler) CallSetStatusProgressing(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldStatus:        call.StatusProgressing,
		call.FieldTMProgressing: ts,
		call.FieldTMUpdate:      ts,
	})
}

// CallSetStatusRingingIfDialing sets the call status to ringing only while the call is dialing. It returns false,
// without touching the row, when the call has already left the dialing status (VOIP-1860). CallSetStatusRinging stays
// unconditional, because the operator CLI forces states through it.
func (h *handler) CallSetStatusRingingIfDialing(ctx context.Context, id uuid.UUID) (bool, error) {
	ts := h.utilHandler.TimeNow()
	fields := map[call.Field]any{
		call.FieldStatus:    call.StatusRinging,
		call.FieldTMRinging: ts,
		call.FieldTMUpdate:  ts,
	}

	res, err := h.callUpdateWhere(ctx, id, fields, squirrel.Eq{
		string(call.FieldStatus): call.StatusDialing,
	})
	if err != nil || !res {
		return res, err
	}

	// an answer can be written while this writer fills the cache.
	h.CallSettleCache(ctx, id)
	return true, nil
}

// CallSetStatusProgressingIfUnanswered sets the call status to progressing only while the call is dialing or ringing.
// Of several writers of one answer only one gets true (VOIP-1860).
func (h *handler) CallSetStatusProgressingIfUnanswered(ctx context.Context, id uuid.UUID) (bool, error) {
	ts := h.utilHandler.TimeNow()
	fields := map[call.Field]any{
		call.FieldStatus:        call.StatusProgressing,
		call.FieldTMProgressing: ts,
		call.FieldTMUpdate:      ts,
	}

	return h.callUpdateWhere(ctx, id, fields, squirrel.Eq{
		string(call.FieldStatus): []call.Status{call.StatusDialing, call.StatusRinging},
	})
}

// CallSettleCache fills the cache from the DB until the cached row is the row in the DB. The cache refresh of a
// write is a DB read followed by a cache write, so a writer which read before an answer can write the cache after it.
// The whole row is compared: the writes made here must not leave another writer's field (e.g. confbridge_id) behind.
// The processing of a ringing event calls this once it has written the call. A failure ends it and is only logged:
// the DB is already written and the caller goes on.
func (h *handler) CallSettleCache(ctx context.Context, id uuid.UUID) {
	var cached *call.Call
	for i := 0; i < cacheSettleReads; i++ {
		res, err := h.callGetFromDB(ctx, id)
		if err != nil {
			logrus.WithField("func", "CallSettleCache").Warnf("Could not get the call. call_id: %s, err: %v", id, err)
			return
		}
		if reflect.DeepEqual(res, cached) {
			return
		}
		if errSet := h.callSetToCache(ctx, res); errSet != nil {
			logrus.WithField("func", "CallSettleCache").Warnf("Could not set the call to the cache. call_id: %s, err: %v", id, errSet)
			return
		}
		cached = res
	}
}

// CallSetStatus sets the call status without update the timestamp for status
func (h *handler) CallSetStatus(ctx context.Context, id uuid.UUID, status call.Status) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldStatus: status,
	})
}

// CallSetHangup sets the call status to hangup
func (h *handler) CallSetHangup(ctx context.Context, id uuid.UUID, reason call.HangupReason, hangupBy call.HangupBy) error {
	ts := h.utilHandler.TimeNow()
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldStatus:       call.StatusHangup,
		call.FieldHangupBy:     hangupBy,
		call.FieldHangupReason: reason,
		call.FieldTMHangup:     ts,
		call.FieldTMUpdate:     ts,
	})
}

// CallSetFlowID sets the call's flow_id
func (h *handler) CallSetFlowID(ctx context.Context, id, flowID uuid.UUID) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldFlowID: flowID,
	})
}

// CallSetConfbridgeID sets the call's confbridge_id
func (h *handler) CallSetConfbridgeID(ctx context.Context, id, confbridgeID uuid.UUID) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldConfbridgeID: confbridgeID,
	})
}

// CallSetActionAndActionNextHold sets the call action and action_next_hold
func (h *handler) CallSetActionAndActionNextHold(ctx context.Context, id uuid.UUID, action *fmaction.Action, hold bool) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldAction:         action,
		call.FieldActionNextHold: hold,
	})
}

// callGetFromCache returns call from the cache.
func (h *handler) callGetFromCache(ctx context.Context, id uuid.UUID) (*call.Call, error) {
	res, err := h.cache.CallGet(ctx, id)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// callGetFromDB returns call from the DB.
func (h *handler) callGetFromDB(ctx context.Context, id uuid.UUID) (*call.Call, error) {
	fields := commondatabasehandler.GetDBFields(&call.Call{})
	query, args, err := squirrel.
		Select(fields...).
		From(callTable).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. callGetFromDB. err: %w", err)
	}

	row, err := queryContext(ctx, h.db, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. callGetFromDB. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. callGetFromDB. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.callGetFromRow(row)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get data from row. callGetFromDB. id: %s", id)
	}

	return res, nil
}

// callUpdateToCache gets the call from the DB and update the cache.
func (h *handler) callUpdateToCache(ctx context.Context, id uuid.UUID) error {
	res, err := h.callGetFromDB(ctx, id)
	if err != nil {
		return err
	}

	if err := h.callSetToCache(ctx, res); err != nil {
		return err
	}

	return nil
}

// callSetToCache sets the given call to the cache
func (h *handler) callSetToCache(ctx context.Context, c *call.Call) error {
	if err := h.cache.CallSet(ctx, c); err != nil {
		return err
	}
	return nil
}

// buildCallAddChainedCallID builds the statement shared by CallAddChainedCallID
// and CallTXAddChainedCallID (same SQL, different executor).
//
// WHY squirrel.Expr: MySQL json_array_append has no squirrel builder form; see
// the shared rationale and precedent citations in json_expr.go.
func buildCallAddChainedCallID(id, chainedCallID uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	return squirrel.
		Update(callTable).
		Set(string(call.FieldChainedCallIDs), exprJSONArrayAppend(string(call.FieldChainedCallIDs), chainedCallID.String())).
		Set(string(call.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// CallAddChainedCallID adds the call id to the given call's chained_call_ids.
func (h *handler) CallAddChainedCallID(ctx context.Context, id, chainedCallID uuid.UUID) error {
	q, args, err := buildCallAddChainedCallID(id, chainedCallID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. CallAddChainedCallID. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. CallAddChainedCallID. err: %w", err)
	}

	// update the cache
	_ = h.callUpdateToCache(ctx, id)

	return nil
}

// buildCallRemoveChainedCallID builds the statement shared by
// CallRemoveChainedCallID and CallTXRemoveChainedCallID.
//
// WHY squirrel.Expr: nested MySQL json_remove/replace/json_search has no
// squirrel builder form; see json_expr.go. The unguarded (non-IF) form is
// carried over from the pre-migration SQL as-is.
func buildCallRemoveChainedCallID(id, chainedCallID uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	return squirrel.
		Update(callTable).
		Set(string(call.FieldChainedCallIDs), exprJSONArrayRemoveByValue(string(call.FieldChainedCallIDs), chainedCallID.String())).
		Set(string(call.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// CallRemoveChainedCallID removes the call id from the given call's chained_call_ids.
func (h *handler) CallRemoveChainedCallID(ctx context.Context, id, chainedCallID uuid.UUID) error {
	q, args, err := buildCallRemoveChainedCallID(id, chainedCallID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. CallRemoveChainedCallID. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. CallRemoveChainedCallID. err: %w", err)
	}

	// update the cache
	_ = h.callUpdateToCache(ctx, id)

	return nil
}

// CallSetMasterCallID sets the call's master_call_id
func (h *handler) CallSetMasterCallID(ctx context.Context, id uuid.UUID, callID uuid.UUID) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldMasterCallID: callID,
	})
}

// CallSetRecordingID sets the given recordID to recording_id.
func (h *handler) CallSetRecordingID(ctx context.Context, id uuid.UUID, recordID uuid.UUID) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldRecordingID: recordID,
	})
}

// buildCallAddExternalMediaID builds the CallAddExternalMediaID statement.
//
// WHY squirrel.Expr: MySQL json_array_append has no squirrel builder form; see
// json_expr.go.
func buildCallAddExternalMediaID(id, externalMediaID uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	return squirrel.
		Update(callTable).
		Set(string(call.FieldExternalMediaIDs), exprJSONArrayAppend(string(call.FieldExternalMediaIDs), externalMediaID.String())).
		Set(string(call.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// CallAddExternalMediaID adds the external media id to the call's external_media_ids.
func (h *handler) CallAddExternalMediaID(ctx context.Context, id, externalMediaID uuid.UUID) error {
	q, args, err := buildCallAddExternalMediaID(id, externalMediaID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. CallAddExternalMediaID. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. CallAddExternalMediaID. err: %w", err)
	}

	_ = h.callUpdateToCache(ctx, id)

	return nil
}

// buildCallRemoveExternalMediaID builds the CallRemoveExternalMediaID statement.
//
// WHY squirrel.Expr: the guarded IF(json_search(...) IS NOT NULL, json_remove(...), col)
// form has no squirrel builder equivalent; see json_expr.go. The value is bound
// twice, matching the pre-migration argument list.
func buildCallRemoveExternalMediaID(id, externalMediaID uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	return squirrel.
		Update(callTable).
		Set(string(call.FieldExternalMediaIDs), exprJSONArrayRemoveByValueIfPresent(string(call.FieldExternalMediaIDs), externalMediaID.String())).
		Set(string(call.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// CallRemoveExternalMediaID removes the external media id from the call's external_media_ids.
func (h *handler) CallRemoveExternalMediaID(ctx context.Context, id, externalMediaID uuid.UUID) error {
	q, args, err := buildCallRemoveExternalMediaID(id, externalMediaID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. CallRemoveExternalMediaID. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. CallRemoveExternalMediaID. err: %w", err)
	}

	_ = h.callUpdateToCache(ctx, id)

	return nil
}

// CallSetForRouteFailover sets the call for route failover.
func (h *handler) CallSetForRouteFailover(ctx context.Context, id uuid.UUID, channelID string, dialrouteID uuid.UUID) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldBridgeID:    "",
		call.FieldChannelID:   channelID,
		call.FieldDialrouteID: dialrouteID,
	})
}

// buildCallAddRecordingIDs builds the CallAddRecordingIDs statement.
//
// WHY squirrel.Expr: MySQL json_array_append has no squirrel builder form; see
// json_expr.go.
func buildCallAddRecordingIDs(id, recordID uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	return squirrel.
		Update(callTable).
		Set(string(call.FieldRecordingIDs), exprJSONArrayAppend(string(call.FieldRecordingIDs), recordID.String())).
		Set(string(call.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// CallAddRecordingIDs adds the given recording_id into the recording_ids.
func (h *handler) CallAddRecordingIDs(ctx context.Context, id uuid.UUID, recordID uuid.UUID) error {
	q, args, err := buildCallAddRecordingIDs(id, recordID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. CallAddRecordingIDs. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. CallAddRecordingIDs. err: %w", err)
	}

	// update the cache
	_ = h.callUpdateToCache(ctx, id)

	return nil
}

func (h *handler) CallTXStart(ctx context.Context, id uuid.UUID) (*sql.Tx, *call.Call, error) {
	beginStart := time.Now()
	tx, err := h.db.BeginTx(ctx, nil)
	observeDB(opTxBegin, beginStart, err)
	if err != nil {
		return nil, nil, fmt.Errorf("could not get transaction. CallTXStart. err: %w", err)
	}

	fields := commondatabasehandler.GetDBFields(&call.Call{})
	sb := squirrel.
		Select(fields...).
		From(callTable).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		Suffix("FOR UPDATE").
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		txRollback(tx)
		return nil, nil, fmt.Errorf("could not build query. CallTXStart. err: %w", err)
	}

	row, err := queryContext(ctx, tx, query, args...)
	if err != nil {
		txRollback(tx)
		return nil, nil, fmt.Errorf("could not query. CallTXStart. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		// read the cause before the rollback closes the rows
		iterErr := row.Err()
		txRollback(tx)
		if iterErr != nil {
			return nil, nil, fmt.Errorf("could not iterate the rows. CallTXStart. err: %w", iterErr)
		}
		return nil, nil, ErrNotFound
	}

	res, err := h.callGetFromRow(row)
	if err != nil {
		txRollback(tx)
		return nil, nil, fmt.Errorf("could not get call. CallTXStart, err: %w", err)
	}

	return tx, res, nil
}

func (h *handler) CallTXFinish(tx *sql.Tx, commit bool) {
	if commit {
		if err := txCommit(tx); err != nil {
			logrus.WithField("func", "CallTXFinish").WithError(err).Error("Could not commit the transaction.")
		}
	} else {
		txRollback(tx)
	}
}

// CallTXAddChainedCallID adds the call id to the given call's chained_call_ids in a transaction mode.
func (h *handler) CallTXAddChainedCallID(ctx context.Context, tx *sql.Tx, id, chainedCallID uuid.UUID) error {
	q, args, err := buildCallAddChainedCallID(id, chainedCallID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. CallTXAddChainedCallID. err: %w", err)
	}

	if _, err := execContext(ctx, tx, q, args...); err != nil {
		return fmt.Errorf("could not execute. CallAddChainedCallID. err: %w", err)
	}

	// update the cache
	_ = h.callUpdateToCache(ctx, id)

	return nil
}

// CallTXRemoveChainedCallID removes the call id from the given call's chained_call_ids in a transaction mode.
func (h *handler) CallTXRemoveChainedCallID(ctx context.Context, tx *sql.Tx, id, chainedCallID uuid.UUID) error {
	q, args, err := buildCallRemoveChainedCallID(id, chainedCallID, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. CallTXRemoveChainedCallID. err: %w", err)
	}

	if _, err := execContext(ctx, tx, q, args...); err != nil {
		return fmt.Errorf("could not execute. CallRemoveChainedCallID. err: %w", err)
	}

	// update the cache
	_ = h.callUpdateToCache(ctx, id)

	return nil
}

// CallSetActionNextHold sets the action_next_hold.
func (h *handler) CallSetActionNextHold(ctx context.Context, id uuid.UUID, hold bool) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldActionNextHold: hold,
	})
}

// CallDelete deletes the call
func (h *handler) CallDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()

	fields := map[call.Field]any{
		call.FieldTMUpdate: ts,
		call.FieldTMDelete: ts,
	}

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("CallDelete: prepare fields failed: %w", err)
	}

	sb := squirrel.Update(callTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("CallDelete: build SQL failed: %w", err)
	}

	if _, err := execContext(ctx, h.db, sqlStr, args...); err != nil {
		return fmt.Errorf("CallDelete: exec failed: %w", err)
	}

	_ = h.callUpdateToCache(ctx, id)
	return nil
}

// CallSetData sets the call data
func (h *handler) CallSetData(ctx context.Context, id uuid.UUID, data map[call.DataType]string) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldData: data,
	})
}

// CallSetMuteDirection sets the call mute direction
func (h *handler) CallSetMuteDirection(ctx context.Context, id uuid.UUID, muteDirection call.MuteDirection) error {
	return h.CallUpdate(ctx, id, map[call.Field]any{
		call.FieldMuteDirection: muteDirection,
	})
}

// CallSetChannelIDAndBridgeIDIfOwned moves a progressing call from oldChannelID to newChannelID and sets its bridge_id
// in one conditional statement. It returns true only when the call was progressing and owned by oldChannelID, so
// of several concurrent writers at most one succeeds. Used by the call recovery switch (VOIP-1556).
func (h *handler) CallSetChannelIDAndBridgeIDIfOwned(ctx context.Context, id uuid.UUID, oldChannelID string, newChannelID string, bridgeID string) (bool, error) {
	fields := map[call.Field]any{
		call.FieldChannelID: newChannelID,
		call.FieldBridgeID:  bridgeID,
		call.FieldTMUpdate:  h.utilHandler.TimeNow(),
	}

	return h.callUpdateWhere(ctx, id, fields, squirrel.Eq{
		string(call.FieldChannelID): oldChannelID,
		string(call.FieldStatus):    call.StatusProgressing,
	})
}

// CallSetHangupIfChannel records the hangup like CallSetHangup, but only while the call is still owned by channelID.
// It returns false when the call has moved to another channel (VOIP-1556).
func (h *handler) CallSetHangupIfChannel(ctx context.Context, id uuid.UUID, channelID string, reason call.HangupReason, hangupBy call.HangupBy) (bool, error) {
	ts := h.utilHandler.TimeNow()
	fields := map[call.Field]any{
		call.FieldStatus:       call.StatusHangup,
		call.FieldHangupBy:     hangupBy,
		call.FieldHangupReason: reason,
		call.FieldTMHangup:     ts,
		call.FieldTMUpdate:     ts,
	}

	return h.callUpdateWhere(ctx, id, fields, squirrel.Eq{
		string(call.FieldChannelID): channelID,
	})
}

// CallGetFromDB returns the call read from the DB, bypassing the cache.
// Use it where a decision depends on the latest committed channel_id or status.
func (h *handler) CallGetFromDB(ctx context.Context, id uuid.UUID) (*call.Call, error) {
	return h.callGetFromDB(ctx, id)
}

// callUpdateWhere updates the given fields of the call only when the extra condition matches.
// It returns whether a row was changed, and refreshes the cache when it was.
func (h *handler) callUpdateWhere(ctx context.Context, id uuid.UUID, fields map[call.Field]any, cond squirrel.Eq) (bool, error) {
	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return false, fmt.Errorf("callUpdateWhere: prepare fields failed: %w", err)
	}

	sqlStr, args, err := squirrel.Update(callTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(call.FieldID): id.Bytes()}).
		Where(cond).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return false, fmt.Errorf("callUpdateWhere: build SQL failed: %w", err)
	}

	result, err := execContext(ctx, h.db, sqlStr, args...)
	if err != nil {
		return false, fmt.Errorf("callUpdateWhere: exec failed: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("callUpdateWhere: rows affected failed: %w", err)
	}
	if affected == 0 {
		return false, nil
	}

	_ = h.callUpdateToCache(ctx, id)
	return true, nil
}

// CallUnsetRecordingIDIfMatch clears the call's recording_id only when it still equals the
// given recordingID. It returns false, without touching the row, when the call holds another
// (or no) recording id, so a late event of an older recording cannot clear a newer one.
func (h *handler) CallUnsetRecordingIDIfMatch(ctx context.Context, id uuid.UUID, recordingID uuid.UUID) (bool, error) {
	if recordingID == uuid.Nil {
		return false, nil
	}

	fields, err := commondatabasehandler.PrepareFields(map[call.Field]any{
		call.FieldRecordingID: uuid.Nil,
		call.FieldTMUpdate:    h.utilHandler.TimeNow(),
	})
	if err != nil {
		return false, fmt.Errorf("CallUnsetRecordingIDIfMatch: prepare fields failed: %w", err)
	}

	q := squirrel.Update(callTable).
		SetMap(fields).
		Where(squirrel.And{
			squirrel.Eq{string(call.FieldID): id.Bytes()},
			squirrel.Eq{string(call.FieldRecordingID): recordingID.Bytes()},
		}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return false, fmt.Errorf("CallUnsetRecordingIDIfMatch: build SQL failed: %w", err)
	}

	result, err := execContext(ctx, h.db, sqlStr, args...)
	if err != nil {
		return false, fmt.Errorf("CallUnsetRecordingIDIfMatch: exec failed: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("CallUnsetRecordingIDIfMatch: could not get the affected rows: %w", err)
	}
	if affected == 0 {
		return false, nil
	}

	_ = h.callUpdateToCache(ctx, id)
	return true, nil
}
