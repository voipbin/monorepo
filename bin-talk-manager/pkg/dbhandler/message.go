package dbhandler

import (
	"context"
	"encoding/json"

	sq "github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	commondb "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-talk-manager/models/message"
)

const tableMessages = "talk_messages"

// whereNotDeletedOrReplied keeps a message that is not deleted, and a deleted message only while a
// reply to it in the same chat is not deleted. It counts the replies on purpose: MariaDB turns the
// EXISTS form into a materialized subquery that scans the whole table, while the count stays a
// lookup by idx_parent_id for each deleted row.
const whereNotDeletedOrReplied = "(tm_delete IS NULL OR (" +
	"SELECT COUNT(*) FROM talk_messages AS r " +
	"WHERE r.parent_id = talk_messages.id AND r.chat_id = talk_messages.chat_id AND r.tm_delete IS NULL) > 0)"

func (h *dbHandler) MessageCreate(ctx context.Context, m *message.Message) error {
	sqlQuery, args, err := h.messageInsertQuery(m)
	if err != nil {
		return err
	}

	_, err = h.db.ExecContext(ctx, sqlQuery, args...)
	if err != nil {
		logrus.Errorf("Failed to create message: %v", err)
		return err
	}

	return nil
}

// messageInsertQuery stamps the timestamps of the message and builds its INSERT statement.
func (h *dbHandler) messageInsertQuery(m *message.Message) (string, []any, error) {
	now := h.utilHandler.TimeNow()
	m.TMCreate = now
	m.TMUpdate = now
	m.TMDelete = nil

	// Initialize empty arrays if nil
	if m.Medias == nil {
		m.Medias = []message.Media{}
	}
	if m.Metadata.Reactions == nil {
		m.Metadata.Reactions = []message.Reaction{}
	}

	fields, err := commondb.PrepareFields(m)
	if err != nil {
		logrus.Errorf("Failed to prepare fields: %v", err)
		return "", nil, err
	}

	// Handle ParentID manually (nullable UUID)
	if m.ParentID != nil {
		fields["parent_id"] = m.ParentID.Bytes()
	} else {
		fields["parent_id"] = nil
	}

	query := sq.Insert(tableMessages).
		SetMap(fields).
		PlaceholderFormat(sq.Question)

	sqlQuery, args, err := query.ToSql()
	if err != nil {
		logrus.Errorf("Failed to build query: %v", err)
		return "", nil, err
	}

	return sqlQuery, args, nil
}

func (h *dbHandler) MessageGet(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	fields := commondb.GetDBFields(&message.Message{})

	query := sq.Select(fields...).
		From(tableMessages).
		Where(sq.Eq{"id": id.Bytes()}).
		PlaceholderFormat(sq.Question)

	sqlQuery, args, err := query.ToSql()
	if err != nil {
		return nil, err
	}

	rows, err := h.db.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			logrus.Errorf("Failed to close rows: %v", closeErr)
		}
	}()

	if !rows.Next() {
		if errRows := rows.Err(); errRows != nil {
			return nil, errRows
		}
		return nil, ErrNotFound
	}

	var m message.Message
	err = commondb.ScanRow(rows, &m)
	if err != nil {
		return nil, err
	}

	return &m, nil
}

func (h *dbHandler) MessageList(ctx context.Context, filters map[message.Field]any, token string, size uint64) ([]*message.Message, error) {
	fields := commondb.GetDBFields(&message.Message{})

	query := sq.Select(fields...).
		From(tableMessages).
		OrderBy("tm_create DESC").
		Limit(size).
		PlaceholderFormat(sq.Question)

	// FieldExcludeDeletedWithoutReply is not a column. Keep it out of the generic filters.
	columnFilters := make(map[message.Field]any, len(filters))
	for k, v := range filters {
		if k != message.FieldExcludeDeletedWithoutReply {
			columnFilters[k] = v
		}
	}
	if exclude, _ := filters[message.FieldExcludeDeletedWithoutReply].(bool); exclude {
		query = query.Where(whereNotDeletedOrReplied)
	}

	// Apply filters
	query, err := commondb.ApplyFields(query, columnFilters)
	if err != nil {
		logrus.Errorf("Failed to apply filters: %v", err)
		return nil, err
	}

	// Apply pagination token
	if token != "" {
		query = query.Where(sq.Lt{"tm_create": token})
	}

	sqlQuery, args, err := query.ToSql()
	if err != nil {
		return nil, err
	}

	rows, err := h.db.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			logrus.Errorf("Failed to close rows: %v", closeErr)
		}
	}()

	messages := []*message.Message{}
	for rows.Next() {
		var m message.Message
		err = commondb.ScanRow(rows, &m)
		if err != nil {
			return nil, err
		}
		messages = append(messages, &m)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, errRows
	}

	return messages, nil
}

func (h *dbHandler) MessageUpdate(ctx context.Context, id uuid.UUID, fields map[message.Field]any) error {
	now := h.utilHandler.TimeNow()
	fields[message.FieldTMUpdate] = now

	preparedFields, err := commondb.PrepareFields(fields)
	if err != nil {
		logrus.Errorf("Failed to prepare fields: %v", err)
		return err
	}

	query := sq.Update(tableMessages).
		SetMap(preparedFields).
		Where(sq.Eq{"id": id.Bytes()}).
		PlaceholderFormat(sq.Question)

	sqlQuery, args, err := query.ToSql()
	if err != nil {
		return err
	}

	_, err = h.db.ExecContext(ctx, sqlQuery, args...)
	return err
}

func (h *dbHandler) MessageDelete(ctx context.Context, id uuid.UUID) error {
	now := h.utilHandler.TimeNow()

	query := sq.Update(tableMessages).
		Set("tm_delete", now).
		Set("tm_update", now).
		Where(sq.Eq{"id": id.Bytes()}).
		PlaceholderFormat(sq.Question)

	sqlQuery, args, err := query.ToSql()
	if err != nil {
		return err
	}

	_, err = h.db.ExecContext(ctx, sqlQuery, args...)
	return err
}

// MessageAddReactionAtomic adds a reaction. Despite the name it reads the metadata,
// changes it and writes it back, so of two concurrent writes the last one wins.
func (h *dbHandler) MessageAddReactionAtomic(ctx context.Context, messageID uuid.UUID, reactionJSON string) error {
	// Get current metadata, parse it, add reaction, and update
	var metadataJSON string
	err := h.db.QueryRowContext(ctx,
		"SELECT metadata FROM talk_messages WHERE id = ?",
		messageID.Bytes(),
	).Scan(&metadataJSON)
	if err != nil {
		return err
	}

	// Parse current metadata
	var metadata message.Metadata
	if err := json.Unmarshal([]byte(metadataJSON), &metadata); err != nil {
		logrus.Errorf("Failed to unmarshal metadata: %v", err)
		return err
	}

	// Parse and append new reaction
	var newReaction message.Reaction
	if err := json.Unmarshal([]byte(reactionJSON), &newReaction); err != nil {
		logrus.Errorf("Failed to unmarshal reaction: %v", err)
		return err
	}

	metadata.Reactions = append(metadata.Reactions, newReaction)

	// Serialize back to JSON
	updatedJSON, err := json.Marshal(metadata)
	if err != nil {
		logrus.Errorf("Failed to marshal metadata: %v", err)
		return err
	}

	// Write the whole metadata back
	now := h.utilHandler.TimeNow()
	query := `UPDATE talk_messages SET metadata = ?, tm_update = ? WHERE id = ?`

	_, err = h.db.ExecContext(ctx, query, string(updatedJSON), now, messageID.Bytes())
	if err != nil {
		logrus.Errorf("Failed to add reaction atomically: %v", err)
		return err
	}

	return nil
}

// MessageRemoveReactionAtomic removes a reaction by filtering the JSON array (read,
// change and write back, like MessageAddReactionAtomic)
func (h *dbHandler) MessageRemoveReactionAtomic(ctx context.Context, messageID uuid.UUID, emoji, ownerType string, ownerID uuid.UUID) error {
	// Get current metadata
	var metadataJSON string
	err := h.db.QueryRowContext(ctx,
		"SELECT metadata FROM talk_messages WHERE id = ?",
		messageID.Bytes(),
	).Scan(&metadataJSON)
	if err != nil {
		return err
	}

	// Parse and filter reactions
	var metadata message.Metadata
	if err := json.Unmarshal([]byte(metadataJSON), &metadata); err != nil {
		logrus.Errorf("Failed to unmarshal metadata: %v", err)
		return err
	}

	var filtered []message.Reaction
	for _, r := range metadata.Reactions {
		if r.Emoji != emoji || r.OwnerType != ownerType || r.OwnerID != ownerID {
			filtered = append(filtered, r)
		}
	}

	// Update with filtered reactions
	metadata.Reactions = filtered
	updatedJSON, err := json.Marshal(metadata)
	if err != nil {
		logrus.Errorf("Failed to marshal metadata: %v", err)
		return err
	}

	now := h.utilHandler.TimeNow()
	query := `UPDATE talk_messages SET metadata = ?, tm_update = ? WHERE id = ?`

	_, err = h.db.ExecContext(ctx, query, string(updatedJSON), now, messageID.Bytes())
	if err != nil {
		logrus.Errorf("Failed to remove reaction atomically: %v", err)
		return err
	}

	return nil
}
