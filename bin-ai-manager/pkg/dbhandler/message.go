package dbhandler

import (
	"context"
	"fmt"

	sq "github.com/Masterminds/squirrel"
	uuid "github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-ai-manager/models/message"
)

const (
	messageTable = "ai_messages"
)

// MessageCreate creates a new message record.
func (h *handler) MessageCreate(ctx context.Context, c *message.Message) error {
	c.TMCreate = h.utilHandler.TimeNow()
	c.TMDelete = nil

	fields, err := commondatabasehandler.PrepareFields(c)
	if err != nil {
		return fmt.Errorf("MessageCreate: could not prepare fields. err: %w", err)
	}

	query, args, err := sq.Insert(messageTable).SetMap(fields).ToSql()
	if err != nil {
		return fmt.Errorf("MessageCreate: could not build query. err: %w", err)
	}

	_, err = h.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("MessageCreate: could not execute query. err: %w", err)
	}

	// update the cache
	_ = h.messageUpdateToCache(ctx, c.ID)

	return nil
}

// messageGetFromCache returns message from the cache.
func (h *handler) messageGetFromCache(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	res, err := h.cache.MessageGet(ctx, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// messageGetFromDB returns message from the DB.
func (h *handler) messageGetFromDB(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	cols := commondatabasehandler.GetDBFields(message.Message{})

	query, args, err := sq.Select(cols...).
		From(messageTable).
		Where(sq.Eq{"id": id.Bytes()}).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("messageGetFromDB: could not build query. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("messageGetFromDB: could not query. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	if !rows.Next() {
		if errRows := rows.Err(); errRows != nil {
			return nil, fmt.Errorf("messageGetFromDB: could not iterate rows. err: %w", errRows)
		}
		return nil, ErrNotFound
	}

	res := &message.Message{}
	if err := commondatabasehandler.ScanRow(rows, res); err != nil {
		return nil, fmt.Errorf("messageGetFromDB: could not scan row. err: %w", err)
	}

	return res, nil
}

// messageUpdateToCache gets the message from the DB and updates the cache.
func (h *handler) messageUpdateToCache(ctx context.Context, id uuid.UUID) error {
	res, err := h.messageGetFromDB(ctx, id)
	if err != nil {
		return err
	}

	if err := h.messageSetToCache(ctx, res); err != nil {
		return err
	}

	return nil
}

// messageSetToCache sets the given message to the cache.
func (h *handler) messageSetToCache(ctx context.Context, c *message.Message) error {
	if err := h.cache.MessageSet(ctx, c); err != nil {
		return err
	}

	return nil
}

// MessageGet returns message.
func (h *handler) MessageGet(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	res, err := h.messageGetFromCache(ctx, id)
	if err == nil {
		return res, nil
	}

	res, err = h.messageGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	// set to the cache
	_ = h.messageSetToCache(ctx, res)

	return res, nil
}

// MessageGetSkipCache returns the message read from the database, bypassing the
// cache. A deleted row is returned with TMDelete set. Callers that must not act
// on a deleted message use this: the cached row can be older than the delete.
func (h *handler) MessageGetSkipCache(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	return h.messageGetFromDB(ctx, id)
}

// MessageDelete soft deletes the message. It returns ErrNotFound when there is
// no message with the id or it is already deleted.
func (h *handler) MessageDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()

	query, args, err := sq.Update(messageTable).
		SetMap(map[string]any{
			"tm_delete": ts,
		}).
		Where(sq.Eq{"id": id.Bytes()}).
		Where(sq.Eq{"tm_delete": nil}).
		ToSql()
	if err != nil {
		return fmt.Errorf("MessageDelete: could not build query. err: %w", err)
	}

	res, err := h.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("MessageDelete: could not execute. err: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("MessageDelete: could not get the affected rows. err: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}

	// the row is deleted at this point, so a failed cache refresh does not fail the delete.
	if errCache := h.messageUpdateToCache(ctx, id); errCache != nil {
		logrus.WithFields(logrus.Fields{
			"func":       "MessageDelete",
			"message_id": id,
		}).Errorf("Could not update the cache of the deleted message. err: %v", errCache)
	}

	return nil
}

// MessageUpdateDeliveryStatus updates the delivery_status of a message. Used by the
// persist-then-mark-delivered flow: a message is created with status=pending, then
// flipped to delivered after the conversation send succeeds.
func (h *handler) MessageUpdateDeliveryStatus(ctx context.Context, id uuid.UUID, status message.DeliveryStatus) error {
	query, args, err := sq.Update(messageTable).
		SetMap(map[string]any{
			"delivery_status": string(status),
		}).
		Where(sq.Eq{"id": id.Bytes()}).
		ToSql()
	if err != nil {
		return fmt.Errorf("MessageUpdateDeliveryStatus: could not build query. err: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("MessageUpdateDeliveryStatus: could not execute. err: %w", err)
	}

	// update the cache
	_ = h.messageUpdateToCache(ctx, id)

	return nil
}

// MessageAssistantReplyExists reports whether a delivered, incoming, assistant-role
// reply exists for the given pipecatcall_id. Returns false (and no error) when no
// such row is present. Used by the aicall terminate-drop guard to decide whether
// to wait for the in-flight assistant reply to finalize before terminating.
//
// Deleted rows count: the question is whether a reply was delivered, and deleting
// its record does not undo the delivery. Ignoring it would send the customer the
// fallback reply for a turn that was answered.
func (h *handler) MessageAssistantReplyExists(ctx context.Context, pipecatcallID uuid.UUID) (bool, error) {
	query, args, err := sq.Select("1").
		From(messageTable).
		Where(sq.Eq{
			"pipecatcall_id":  pipecatcallID.Bytes(),
			"delivery_status": string(message.DeliveryStatusDelivered),
			"direction":       string(message.DirectionIncoming),
			"role":            string(message.RoleAssistant),
		}).
		Limit(1).
		ToSql()
	if err != nil {
		return false, fmt.Errorf("MessageAssistantReplyExists: could not build query. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("MessageAssistantReplyExists: could not query. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	found := rows.Next()
	if errRows := rows.Err(); errRows != nil {
		return false, fmt.Errorf("MessageAssistantReplyExists: could not iterate rows. err: %w", errRows)
	}

	return found, nil
}

// MessageGets returns a list of messages.
func (h *handler) MessageList(ctx context.Context, size uint64, token string, filters map[message.Field]any) ([]*message.Message, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	cols := commondatabasehandler.GetDBFields(message.Message{})

	builder := sq.Select(cols...).
		From(messageTable).
		Where(sq.Lt{"tm_create": token}).
		OrderBy("tm_create desc").
		Limit(size)

	builder, err := commondatabasehandler.ApplyFields(builder, filters)
	if err != nil {
		return nil, fmt.Errorf("MessageList: could not apply filters. err: %w", err)
	}

	query, args, err := builder.ToSql()
	if err != nil {
		return nil, fmt.Errorf("MessageList: could not build query. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("MessageList: could not query. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	res := []*message.Message{}
	for rows.Next() {
		u := &message.Message{}
		if err := commondatabasehandler.ScanRow(rows, u); err != nil {
			return nil, fmt.Errorf("MessageList: could not scan row. err: %w", err)
		}
		res = append(res, u)
	}

	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("MessageList: could not iterate rows. err: %w", errRows)
	}

	return res, nil
}
