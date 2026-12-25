package dbhandler

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-campaign-manager/models/campaigncall"
)

const (
	campaigncallsTable = "campaign_campaigncalls"
)

// campaigncallGetFromRow gets the campaigncall from the row.
func (h *handler) campaigncallGetFromRow(row *sql.Rows) (*campaigncall.Campaigncall, error) {
	res := &campaigncall.Campaigncall{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. campaigncallGetFromRow. err: %w", err)
	}

	return res, nil
}

// CampaigncallCreate insert a new campaigncall record
func (h *handler) CampaigncallCreate(ctx context.Context, c *campaigncall.Campaigncall) error {
	now := h.util.TimeNow()

	// Set timestamps
	c.TMCreate = now
	c.TMUpdate = nil
	c.TMDelete = nil

	// Use PrepareFields to get field map
	fields, err := commondatabasehandler.PrepareFields(c)
	if err != nil {
		return fmt.Errorf("could not prepare fields. CampaigncallCreate. err: %w", err)
	}

	// Use SetMap instead of Columns/Values
	sb := squirrel.
		Insert(campaigncallsTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. CampaigncallCreate. err: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. CampaigncallCreate. err: %w", err)
	}

	_ = h.campaigncallUpdateToCache(ctx, c.ID)

	return nil
}

// campaigncallUpdateToCache gets the campaigncall from the DB and update the cache.
func (h *handler) campaigncallUpdateToCache(ctx context.Context, id uuid.UUID) error {

	res, err := h.campaigncallGetFromDB(ctx, id)
	if err != nil {
		return err
	}

	if err := h.campaigncallSetToCache(ctx, res); err != nil {
		return err
	}

	return nil
}

// campaigncallSetToCache sets the given campaigncall to the cache
func (h *handler) campaigncallSetToCache(ctx context.Context, f *campaigncall.Campaigncall) error {
	if err := h.cache.CampaigncallSet(ctx, f); err != nil {
		return err
	}

	return nil
}

// campaigncallGetFromCache returns campaigncall from the cache if possible.
func (h *handler) campaigncallGetFromCache(ctx context.Context, id uuid.UUID) (*campaigncall.Campaigncall, error) {

	// get from cache
	res, err := h.cache.CampaigncallGet(ctx, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// campaigncallGetFromDB gets the campaigncall info from the db.
func (h *handler) campaigncallGetFromDB(ctx context.Context, id uuid.UUID) (*campaigncall.Campaigncall, error) {
	fields := commondatabasehandler.GetDBFields(&campaigncall.Campaigncall{})
	query, args, err := squirrel.
		Select(fields...).
		From(campaigncallsTable).
		Where(squirrel.Eq{string(campaigncall.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. campaigncallGetFromDB. err: %w", err)
	}

	row, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. campaigncallGetFromDB. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. campaigncallGetFromDB. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.campaigncallGetFromRow(row)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// CampaigncallGet returns campaigncall.
func (h *handler) CampaigncallGet(ctx context.Context, id uuid.UUID) (*campaigncall.Campaigncall, error) {

	res, err := h.campaigncallGetFromCache(ctx, id)
	if err == nil {
		return res, nil
	}

	res, err = h.campaigncallGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	_ = h.campaigncallSetToCache(ctx, res)

	return res, nil
}

// CampaigncallGetByReferenceID returns campaigncall of the reference_id.
func (h *handler) CampaigncallGetByReferenceID(ctx context.Context, referenceID uuid.UUID) (*campaigncall.Campaigncall, error) {
	fields := commondatabasehandler.GetDBFields(&campaigncall.Campaigncall{})
	query, args, err := squirrel.
		Select(fields...).
		From(campaigncallsTable).
		Where(squirrel.Eq{string(campaigncall.FieldReferenceID): referenceID.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. CampaigncallGetByReferenceID. err: %w", err)
	}

	row, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. CampaigncallGetByReferenceID. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. CampaigncallGetByReferenceID. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.campaigncallGetFromRow(row)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// CampaigncallGetByActiveflowID returns campaigncall of the activeflow_id.
func (h *handler) CampaigncallGetByActiveflowID(ctx context.Context, activeflowID uuid.UUID) (*campaigncall.Campaigncall, error) {
	fields := commondatabasehandler.GetDBFields(&campaigncall.Campaigncall{})
	query, args, err := squirrel.
		Select(fields...).
		From(campaigncallsTable).
		Where(squirrel.Eq{string(campaigncall.FieldActiveflowID): activeflowID.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. CampaigncallGetByActiveflowID. err: %w", err)
	}

	row, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. CampaigncallGetByActiveflowID. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. CampaigncallGetByActiveflowID. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.campaigncallGetFromRow(row)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// CampaigncallGets returns list of campaigncalls with filters.
func (h *handler) CampaigncallList(ctx context.Context, token string, size uint64, filters map[campaigncall.Field]any) ([]*campaigncall.Campaigncall, error) {
	if token == "" {
		token = h.util.TimeGetCurTime()
	}

	fields := commondatabasehandler.GetDBFields(&campaigncall.Campaigncall{})
	sb := squirrel.
		Select(fields...).
		From(campaigncallsTable).
		Where(squirrel.Lt{string(campaigncall.FieldTMCreate): token}).
		OrderBy(string(campaigncall.FieldTMCreate)+" DESC", string(campaigncall.FieldID)+" DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. CampaigncallGets. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. CampaigncallGets. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. CampaigncallGets. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*campaigncall.Campaigncall{}
	for rows.Next() {
		u, err := h.campaigncallGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. CampaigncallGets, err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. CampaigncallGets. err: %w", err)
	}

	return res, nil
}

// CampaigncallGetsByCustomerID returns list of campaigncall.
func (h *handler) CampaigncallListByCustomerID(ctx context.Context, customerID uuid.UUID, token string, limit uint64) ([]*campaigncall.Campaigncall, error) {
	filters := map[campaigncall.Field]any{
		campaigncall.FieldCustomerID: customerID,
	}

	return h.CampaigncallList(ctx, token, limit, filters)
}

// CampaigncallGetsByCampaignID returns list of campaigncall.
func (h *handler) CampaigncallListByCampaignID(ctx context.Context, campaignID uuid.UUID, token string, limit uint64) ([]*campaigncall.Campaigncall, error) {
	filters := map[campaigncall.Field]any{
		campaigncall.FieldCampaignID: campaignID,
	}

	return h.CampaigncallList(ctx, token, limit, filters)
}

// CampaigncallGetsByCampaignIDAndStatus returns list of campaigncall.
func (h *handler) CampaigncallListByCampaignIDAndStatus(ctx context.Context, campaignID uuid.UUID, status campaigncall.Status, token string, limit uint64) ([]*campaigncall.Campaigncall, error) {
	filters := map[campaigncall.Field]any{
		campaigncall.FieldCampaignID: campaignID,
		campaigncall.FieldStatus:     status,
	}

	return h.CampaigncallList(ctx, token, limit, filters)
}

// CampaigncallGetsOngoingByCampaignID returns list of ongoing campaigncalls (dialing or progressing).
func (h *handler) CampaigncallListOngoingByCampaignID(ctx context.Context, campaignID uuid.UUID, token string, limit uint64) ([]*campaigncall.Campaigncall, error) {
	if token == "" {
		token = h.util.TimeGetCurTime()
	}

	fields := commondatabasehandler.GetDBFields(&campaigncall.Campaigncall{})
	sb := squirrel.
		Select(fields...).
		From(campaigncallsTable).
		Where(squirrel.Eq{string(campaigncall.FieldCampaignID): campaignID.Bytes()}).
		Where(squirrel.Or{
			squirrel.Eq{string(campaigncall.FieldStatus): campaigncall.StatusDialing},
			squirrel.Eq{string(campaigncall.FieldStatus): campaigncall.StatusProgressing},
		}).
		Where(squirrel.Lt{string(campaigncall.FieldTMCreate): token}).
		OrderBy(string(campaigncall.FieldTMCreate)+" DESC", string(campaigncall.FieldID)+" DESC").
		Limit(limit).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. CampaigncallGetsOngoingByCampaignID. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. CampaigncallGetsOngoingByCampaignID. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*campaigncall.Campaigncall{}
	for rows.Next() {
		u, err := h.campaigncallGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. CampaigncallGetsOngoingByCampaignID, err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. CampaigncallGetsOngoingByCampaignID. err: %w", err)
	}

	return res, nil
}

// CampaigncallUpdate updates campaigncall fields.
func (h *handler) CampaigncallUpdate(ctx context.Context, id uuid.UUID, fields map[campaigncall.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	fields[campaigncall.FieldTMUpdate] = h.util.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("CampaigncallUpdate: prepare fields failed: %w", err)
	}

	q := squirrel.Update(campaigncallsTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(campaigncall.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("CampaigncallUpdate: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, sqlStr, args...); err != nil {
		return fmt.Errorf("CampaigncallUpdate: exec failed: %w", err)
	}

	_ = h.campaigncallUpdateToCache(ctx, id)
	return nil
}

// CampaigncallUpdateStatus updates campaigncall's status.
func (h *handler) CampaigncallUpdateStatus(ctx context.Context, id uuid.UUID, status campaigncall.Status) error {
	fields := map[campaigncall.Field]any{
		campaigncall.FieldStatus: status,
	}

	return h.CampaigncallUpdate(ctx, id, fields)
}

// CampaigncallClaimResult records the result on an open campaigncall that has none yet.
// The caller that gets true finishes the campaigncall.
func (h *handler) CampaigncallClaimResult(ctx context.Context, id uuid.UUID, result campaigncall.Result) (bool, error) {
	fields := map[campaigncall.Field]any{
		campaigncall.FieldResult: result,
	}

	return h.campaigncallUpdateIf(ctx, id, fields, squirrel.And{
		squirrel.NotEq{string(campaigncall.FieldStatus): campaigncall.StatusDone},
		squirrel.Eq{string(campaigncall.FieldResult): campaigncall.ResultNone},
	})
}

// CampaigncallUpdateStatusDone marks an open campaigncall done, only if it still has the given result.
func (h *handler) CampaigncallUpdateStatusDone(ctx context.Context, id uuid.UUID, result campaigncall.Result) (bool, error) {
	fields := map[campaigncall.Field]any{
		campaigncall.FieldStatus: campaigncall.StatusDone,
	}

	return h.campaigncallUpdateIf(ctx, id, fields, squirrel.And{
		squirrel.NotEq{string(campaigncall.FieldStatus): campaigncall.StatusDone},
		squirrel.Eq{string(campaigncall.FieldResult): result},
	})
}

// CampaigncallUpdateResultSuccess corrects a failed result to success. done selects the rows that are
// marked done already, or the ones that are still being finished.
func (h *handler) CampaigncallUpdateResultSuccess(ctx context.Context, id uuid.UUID, done bool) (bool, error) {
	fields := map[campaigncall.Field]any{
		campaigncall.FieldResult: campaigncall.ResultSuccess,
	}

	var status squirrel.Sqlizer = squirrel.NotEq{string(campaigncall.FieldStatus): campaigncall.StatusDone}
	if done {
		status = squirrel.Eq{string(campaigncall.FieldStatus): campaigncall.StatusDone}
	}

	return h.campaigncallUpdateIf(ctx, id, fields, squirrel.And{
		status,
		squirrel.Eq{string(campaigncall.FieldResult): campaigncall.ResultFail},
	})
}

// CampaigncallReclaim takes over an open campaigncall whose result was recorded before the given time and
// that was never marked done. Only one concurrent caller gets true.
func (h *handler) CampaigncallReclaim(ctx context.Context, id uuid.UUID, before time.Time) (bool, error) {
	return h.campaigncallUpdateIf(ctx, id, map[campaigncall.Field]any{}, squirrel.And{
		squirrel.NotEq{string(campaigncall.FieldStatus): campaigncall.StatusDone},
		squirrel.NotEq{string(campaigncall.FieldResult): campaigncall.ResultNone},
		squirrel.Lt{string(campaigncall.FieldTMUpdate): before},
	})
}

// campaigncallUpdateIf updates the campaigncall only when it matches the condition, and reports whether it did.
// It always bumps tm_update, so a matched row is a changed row.
func (h *handler) campaigncallUpdateIf(ctx context.Context, id uuid.UUID, fields map[campaigncall.Field]any, condition squirrel.Sqlizer) (bool, error) {
	fields[campaigncall.FieldTMUpdate] = h.util.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return false, fmt.Errorf("could not prepare fields. campaigncallUpdateIf. err: %w", err)
	}

	query, args, err := squirrel.Update(campaigncallsTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(campaigncall.FieldID): id.Bytes()}).
		Where(condition).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return false, fmt.Errorf("could not build query. campaigncallUpdateIf. err: %w", err)
	}

	res, err := h.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("could not execute query. campaigncallUpdateIf. err: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("could not get affected rows. campaigncallUpdateIf. err: %w", err)
	}

	_ = h.campaigncallUpdateToCache(ctx, id)

	return rows > 0, nil
}

// CampaigncallListOpen returns the dialing and progressing campaigncalls created before createdBefore,
// oldest first, after the (afterCreate, afterID) cursor. A nil afterCreate starts from the oldest.
func (h *handler) CampaigncallListOpen(ctx context.Context, afterCreate *time.Time, afterID uuid.UUID, createdBefore time.Time, limit uint64) ([]*campaigncall.Campaigncall, error) {
	fields := commondatabasehandler.GetDBFields(&campaigncall.Campaigncall{})
	sb := squirrel.
		Select(fields...).
		From(campaigncallsTable).
		Where(squirrel.Eq{string(campaigncall.FieldStatus): []campaigncall.Status{campaigncall.StatusDialing, campaigncall.StatusProgressing}}).
		Where(squirrel.Lt{string(campaigncall.FieldTMCreate): createdBefore}).
		OrderBy(string(campaigncall.FieldTMCreate)+" ASC", string(campaigncall.FieldID)+" ASC").
		Limit(limit).
		PlaceholderFormat(squirrel.Question)

	if afterCreate != nil {
		sb = sb.Where(squirrel.Or{
			squirrel.Gt{string(campaigncall.FieldTMCreate): *afterCreate},
			squirrel.And{
				squirrel.Eq{string(campaigncall.FieldTMCreate): *afterCreate},
				squirrel.Gt{string(campaigncall.FieldID): afterID.Bytes()},
			},
		})
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. CampaigncallListOpen. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. CampaigncallListOpen. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*campaigncall.Campaigncall{}
	for rows.Next() {
		u, err := h.campaigncallGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. CampaigncallListOpen. err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. CampaigncallListOpen. err: %w", err)
	}

	return res, nil
}

// CampaigncallExistsNewer reports whether the outdial target has a campaigncall created after tmCreate.
func (h *handler) CampaigncallExistsNewer(ctx context.Context, outdialTargetID uuid.UUID, tmCreate time.Time) (bool, error) {
	query, args, err := squirrel.
		Select(string(campaigncall.FieldID)).
		From(campaigncallsTable).
		Where(squirrel.Eq{string(campaigncall.FieldOutdialTargetID): outdialTargetID.Bytes()}).
		Where(squirrel.Gt{string(campaigncall.FieldTMCreate): tmCreate}).
		Limit(1).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return false, fmt.Errorf("could not build query. CampaigncallExistsNewer. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("could not query. CampaigncallExistsNewer. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := rows.Next()
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("rows iteration error. CampaigncallExistsNewer. err: %w", err)
	}

	return res, nil
}

// CampaigncallDelete deletes the given campaigncall
func (h *handler) CampaigncallDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.util.TimeNow()

	fields := map[campaigncall.Field]any{
		campaigncall.FieldTMUpdate: ts,
		campaigncall.FieldTMDelete: ts,
	}

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("CampaigncallDelete: prepare fields failed: %w", err)
	}

	sb := squirrel.Update(campaigncallsTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(campaigncall.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("CampaigncallDelete: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, sqlStr, args...); err != nil {
		return fmt.Errorf("CampaigncallDelete: exec failed: %w", err)
	}

	// update cache
	_ = h.campaigncallUpdateToCache(ctx, id)

	return nil
}
