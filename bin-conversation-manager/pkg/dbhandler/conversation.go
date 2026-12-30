package dbhandler

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-conversation-manager/models/conversation"
)

var (
	conversationsTable = "conversation_conversations"
)

// conversationGetFromRow gets the conversation from the row.
func (h *handler) conversationGetFromRow(row *sql.Rows) (*conversation.Conversation, error) {
	res := &conversation.Conversation{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. conversationGetFromRow. err: %w", err)
	}

	return res, nil
}

func (h *handler) ConversationCreate(ctx context.Context, cv *conversation.Conversation) error {
	now := h.utilHandler.TimeNow()

	// Set timestamps
	cv.TMCreate = now
	cv.TMUpdate = nil
	cv.TMDelete = nil

	// Use PrepareFields to get field map
	fields, err := commondatabasehandler.PrepareFields(cv)
	if err != nil {
		return fmt.Errorf("could not prepare fields. ConversationCreate. err: %w", err)
	}

	// Use SetMap instead of Columns/Values
	sb := squirrel.
		Insert(conversationsTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. ConversationCreate. err: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. ConversationCreate. err: %w", err)
	}

	_ = h.conversationUpdateToCache(ctx, cv.ID)

	return nil
}

// conversationGetFromDB gets the conversation info from the db.
func (h *handler) conversationGetFromDB(ctx context.Context, id uuid.UUID) (*conversation.Conversation, error) {
	fields := commondatabasehandler.GetDBFields(&conversation.Conversation{})
	query, args, err := squirrel.
		Select(fields...).
		From(conversationsTable).
		Where(squirrel.Eq{"id": id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. conversationGetFromDB. err: %w", err)
	}

	row, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("could not iterate rows. conversationGetFromDB. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.conversationGetFromRow(row)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get conversation. conversationGetFromDB. err: %v", err)
	}

	return res, nil
}

// conversationUpdateToCache gets the conversation from the DB and update the cache.
func (h *handler) conversationUpdateToCache(ctx context.Context, id uuid.UUID) error {

	res, err := h.conversationGetFromDB(ctx, id)
	if err != nil {
		return err
	}

	if err := h.conversationSetToCache(ctx, res); err != nil {
		return err
	}

	return nil
}

// conversationSetToCache sets the given conversation to the cache
func (h *handler) conversationSetToCache(ctx context.Context, flow *conversation.Conversation) error {
	if err := h.cache.ConversationSet(ctx, flow); err != nil {
		return err
	}

	return nil
}

// conversationGetFromCache returns conversation from the cache.
func (h *handler) conversationGetFromCache(ctx context.Context, id uuid.UUID) (*conversation.Conversation, error) {

	// get from cache
	res, err := h.cache.ConversationGet(ctx, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// ConversationGet returns conversation.
func (h *handler) ConversationGet(ctx context.Context, id uuid.UUID) (*conversation.Conversation, error) {

	res, err := h.conversationGetFromCache(ctx, id)
	if err == nil {
		return res, nil
	}

	res, err = h.conversationGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	_ = h.conversationSetToCache(ctx, res)

	return res, nil
}

// ConversationGetBySelfAndPeer returns the conversation of the customer between self and peer.
func (h *handler) ConversationGetBySelfAndPeer(ctx context.Context, customerID uuid.UUID, self commonaddress.Address, peer commonaddress.Address) (*conversation.Conversation, error) {
	fields := commondatabasehandler.GetDBFields(&conversation.Conversation{})
	sb := squirrel.
		Select(fields...).
		From(conversationsTable).
		Where(squirrel.Eq{string(conversation.FieldCustomerID): customerID.Bytes()}).
		Where(squirrel.Expr("JSON_UNQUOTE(JSON_EXTRACT(self, '$.type')) = ?", self.Type)).
		Where(squirrel.Expr("JSON_UNQUOTE(JSON_EXTRACT(self, '$.target')) = ?", self.Target)).
		Where(squirrel.Expr("JSON_UNQUOTE(JSON_EXTRACT(peer, '$.type')) = ?", peer.Type)).
		Where(squirrel.Expr("JSON_UNQUOTE(JSON_EXTRACT(peer, '$.target')) = ?", peer.Target)).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. ConversationGetBySelfAndPeer. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. ConversationGetBySelfAndPeer. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("could not iterate rows. ConversationGetBySelfAndPeer. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.conversationGetFromRow(rows)
	if err != nil {
		return nil, fmt.Errorf("could not get conversation. ConversationGetBySelfAndPeer. err: %w", err)
	}

	return res, nil
}

func (h *handler) ConversationList(ctx context.Context, size uint64, token string, filters map[conversation.Field]any) ([]*conversation.Conversation, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "ConversationGets",
		"size":    size,
		"token":   token,
		"filters": filters,
	})
	log.Debug("ConversationGets called with filters (check customer_id type)")

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	fields := commondatabasehandler.GetDBFields(&conversation.Conversation{})
	sb := squirrel.
		Select(fields...).
		From(conversationsTable).
		Where(squirrel.Lt{string(conversation.FieldTMCreate): token}).
		OrderBy(string(conversation.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		log.Errorf("Failed to apply filters. err: %v", err)
		return nil, fmt.Errorf("could not apply filters. ConversationGets. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. ConversationGets. err: %w", err)
	}

	log.WithFields(logrus.Fields{
		"query": query,
		"args":  args,
	}).Debug("Generated SQL query (check if customer_id is binary UUID)")

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. ConversationGets. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*conversation.Conversation{}
	for rows.Next() {
		u, err := h.conversationGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. ConversationGets, err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. ConversationGets. err: %w", err)
	}

	return res, nil
}

// ConversationUpdate updates the conversation info.
func (h *handler) ConversationUpdate(ctx context.Context, id uuid.UUID, fields map[conversation.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	fields[conversation.FieldTMUpdate] = h.utilHandler.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("ConversationUpdate: prepare fields failed: %w", err)
	}

	q := squirrel.Update(conversationsTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{"id": id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("ConversationUpdate: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, sqlStr, args...); err != nil {
		return fmt.Errorf("ConversationUpdate: exec failed: %w", err)
	}

	_ = h.conversationUpdateToCache(ctx, id)
	return nil
}
