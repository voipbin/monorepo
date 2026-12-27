package dbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"strings"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/poppy"
)

var (
	poppyStatesTable   = "conversation_poppy_conversations"
	poppyEventsTable   = "conversation_poppy_events"
	poppyRequestsTable = "conversation_poppy_requests"
)

// errors of the poppy writes
var (
	ErrConditionFailed  = stderrors.New("the condition of the write did not match")
	ErrDuplicateRequest = stderrors.New("the request id is already recorded")
)

const (
	mysqlDuplicateEntry = 1062
	mysqlLockWait       = 1205
	mysqlDeadlock       = 1213
)

// poppyHistoryPage is the number of message events read at a time for the history of an account.
const poppyHistoryPage = 100

// poppyHistoryMaxPages bounds the read of the history: messages without a text older than this are
// not skipped over.
const poppyHistoryMaxPages = 10

const poppyStateColumns = "conversation_id, customer_id, poppy_id, client_id, user_id, parent_conversation_id, open_direct_id, handoff, responder, closed, pending_requests, tm_pending, event_seq, tm_create, tm_update, account_phone_number, account_scope, account_email"

func uuidFromBytes(b []byte) uuid.UUID {
	res, err := uuid.FromBytes(b)
	if err != nil {
		return uuid.Nil
	}
	return res
}

// parseDBTime converts a time column value to a time. The value is a time.Time, or a text of the
// driver's wire format depending on the driver settings.
func parseDBTime(v any) *time.Time {
	switch t := v.(type) {
	case nil:
		return nil
	case time.Time:
		u := t.UTC()
		return &u
	case []byte:
		return parseDBTimeString(string(t))
	case string:
		return parseDBTimeString(t)
	}
	return nil
}

func parseDBTimeString(s string) *time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05.999999999-07:00", "2006-01-02T15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999 -0700 MST"} {
		if t, err := time.Parse(layout, s); err == nil {
			u := t.UTC()
			return &u
		}
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// PoppyStateGet returns the poppy state of the conversation.
func (h *handler) PoppyStateGet(ctx context.Context, conversationID uuid.UUID) (*poppy.State, error) {
	return poppyStateGet(ctx, h.db, conversationID)
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func poppyStateGet(ctx context.Context, q queryer, conversationID uuid.UUID) (*poppy.State, error) {
	query := "SELECT " + poppyStateColumns + " FROM " + poppyStatesTable + " WHERE conversation_id = ?"

	var (
		convID, custID, poppyID, parentID, openID []byte
		handoff, responder                        string
		closed                                    int
		pending                                   int
		tmPending, tmCreate, tmUpdate             any
		accountScope                              sql.NullString
		res                                       = &poppy.State{}
	)
	if err := q.QueryRowContext(ctx, query, conversationID.Bytes()).Scan(
		&convID, &custID, &poppyID, &res.ClientID, &res.UserID, &parentID, &openID,
		&handoff, &responder, &closed, &pending, &tmPending, &res.EventSeq, &tmCreate, &tmUpdate,
		&res.AccountPhoneNumber, &accountScope, &res.AccountEmail,
	); err != nil {
		if stderrors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("could not scan the poppy state. PoppyStateGet. err: %w", err)
	}

	res.AccountScope = accountScope.String
	res.ConversationID = uuidFromBytes(convID)
	res.CustomerID = uuidFromBytes(custID)
	res.PoppyID = uuidFromBytes(poppyID)
	res.ParentConversationID = uuidFromBytes(parentID)
	res.OpenDirectID = uuidFromBytes(openID)
	res.Handoff = poppy.Handoff(handoff)
	res.Responder = poppy.Responder(responder)
	res.Closed = closed != 0
	res.PendingRequests = pending
	res.TMPending = parseDBTime(tmPending)
	res.TMCreate = parseDBTime(tmCreate)
	res.TMUpdate = parseDBTime(tmUpdate)

	return res, nil
}

// PoppyRequestGet returns the recorded request.
func (h *handler) PoppyRequestGet(ctx context.Context, ownerHash string, requestID string) (*poppy.Request, error) {
	query := "SELECT request_hash, conversation_id FROM " + poppyRequestsTable + " WHERE owner_hash = ? AND request_id = ?"

	var requestHash, convID []byte
	if err := h.db.QueryRowContext(ctx, query, []byte(ownerHash), []byte(requestID)).Scan(&requestHash, &convID); err != nil {
		if stderrors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("could not scan the request. PoppyRequestGet. err: %w", err)
	}

	return &poppy.Request{
		OwnerHash:      ownerHash,
		RequestID:      requestID,
		RequestHash:    string(requestHash),
		ConversationID: uuidFromBytes(convID),
	}, nil
}

func scanPoppyEvent(body any) (*poppy.Event, error) {
	var raw []byte
	switch b := body.(type) {
	case []byte:
		raw = b
	case string:
		raw = []byte(b)
	default:
		return nil, fmt.Errorf("unexpected body type: %T", body)
	}

	res := &poppy.Event{}
	if err := json.Unmarshal(raw, res); err != nil {
		return nil, fmt.Errorf("could not unmarshal the event. err: %w", err)
	}
	return res, nil
}

// PoppyEventGetByID returns the event and its sequence number.
func (h *handler) PoppyEventGetByID(ctx context.Context, eventID string) (uuid.UUID, int64, *poppy.Event, error) {
	query := "SELECT conversation_id, seq, body FROM " + poppyEventsTable + " WHERE id = ?"

	var (
		convID []byte
		seq    int64
		body   any
	)
	if err := h.db.QueryRowContext(ctx, query, []byte(eventID)).Scan(&convID, &seq, &body); err != nil {
		if stderrors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, 0, nil, ErrNotFound
		}
		return uuid.Nil, 0, nil, fmt.Errorf("could not scan the event. PoppyEventGetByID. err: %w", err)
	}

	ev, err := scanPoppyEvent(body)
	if err != nil {
		return uuid.Nil, 0, nil, fmt.Errorf("could not get the event. PoppyEventGetByID. err: %w", err)
	}

	return uuidFromBytes(convID), seq, ev, nil
}

// PoppyEventList returns the events of the conversation after the given sequence number, oldest first.
func (h *handler) PoppyEventList(ctx context.Context, conversationID uuid.UUID, afterSeq int64, limit int) ([]*poppy.Event, error) {
	query := "SELECT body FROM " + poppyEventsTable + " WHERE conversation_id = ? AND seq > ? ORDER BY seq ASC LIMIT ?"

	res, err := h.poppyEvents(ctx, query, conversationID.Bytes(), afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("could not list the events. PoppyEventList. err: %w", err)
	}

	return res, nil
}

// poppyEvents runs a query that returns event bodies.
func (h *handler) poppyEvents(ctx context.Context, query string, args ...any) ([]*poppy.Event, error) {
	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query the events. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*poppy.Event{}
	for rows.Next() {
		var body any
		if errScan := rows.Scan(&body); errScan != nil {
			return nil, fmt.Errorf("could not scan the event. err: %w", errScan)
		}
		ev, errEvent := scanPoppyEvent(body)
		if errEvent != nil {
			return nil, fmt.Errorf("could not get the event. err: %w", errEvent)
		}
		res = append(res, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("could not iterate the events. err: %w", err)
	}

	return res, nil
}

func isMySQLError(err error, numbers ...uint16) bool {
	var me *mysql.MySQLError
	if !stderrors.As(err, &me) {
		return false
	}
	for _, n := range numbers {
		if me.Number == n {
			return true
		}
	}
	return false
}

func isDuplicate(err error) bool {
	if isMySQLError(err, mysqlDuplicateEntry) {
		return true
	}
	// sqlite
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// PoppyWrite writes the request record, the state changes, the events and the rows in one transaction.
// A deadlock or a lock wait timeout is retried once.
func (h *handler) PoppyWrite(ctx context.Context, w *poppy.Write) error {
	err := h.poppyWriteTx(ctx, w)
	if isMySQLError(err, mysqlDeadlock, mysqlLockWait) {
		logrus.WithField("func", "PoppyWrite").Infof("Retrying the write. err: %v", err)
		err = h.poppyWriteTx(ctx, w)
	}
	if err != nil {
		return err
	}

	if w.NewConversation != nil {
		_ = h.conversationUpdateToCache(ctx, w.NewConversation.ID)
	}
	if w.ConversationUpdate != nil {
		_ = h.conversationUpdateToCache(ctx, w.ConversationUpdate.ID)
	}
	return nil
}

func (h *handler) poppyWriteTx(ctx context.Context, w *poppy.Write) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not begin the transaction. PoppyWrite. err: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	now := time.Now().UTC()
	if t := h.utilHandler.TimeNow(); t != nil {
		now = t.UTC()
	}

	// the request record, when there is one, is the first statement: a duplicate here means the
	// request was already accepted. A write of the company side (the flow's answer) has no request.
	if w.Request != nil {
		if _, errReq := tx.ExecContext(ctx,
			"INSERT INTO "+poppyRequestsTable+" (owner_hash, request_id, request_hash, conversation_id, tm_create) VALUES (?, ?, ?, ?, ?)",
			[]byte(w.Request.OwnerHash), []byte(w.Request.RequestID), []byte(w.Request.RequestHash), w.Request.ConversationID.Bytes(), now,
		); errReq != nil {
			if isDuplicate(errReq) {
				return ErrDuplicateRequest
			}
			return fmt.Errorf("could not insert the request. PoppyWrite. err: %w", errReq)
		}
	}

	if w.Parent != nil {
		if err := h.poppyApplyChange(ctx, tx, w.Parent, now); err != nil {
			return err
		}
	}

	if w.NewConversation != nil {
		cv := w.NewConversation
		cv.TMCreate = &now
		cv.TMUpdate = nil
		cv.TMDelete = nil
		if err := h.poppyInsertRow(ctx, tx, conversationsTable, cv); err != nil {
			return fmt.Errorf("could not insert the conversation. PoppyWrite. err: %w", err)
		}
	}

	if w.NewState != nil {
		s := w.NewState
		if _, errState := tx.ExecContext(ctx,
			"INSERT INTO "+poppyStatesTable+" ("+poppyStateColumns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			s.ConversationID.Bytes(), s.CustomerID.Bytes(), s.PoppyID.Bytes(), s.ClientID, s.UserID,
			s.ParentConversationID.Bytes(), s.OpenDirectID.Bytes(), string(s.Handoff), string(s.Responder), boolToInt(s.Closed),
			s.PendingRequests, s.TMPending, s.EventSeq, now, nil,
			s.AccountPhoneNumber, s.AccountScope, s.AccountEmail,
		); errState != nil {
			return fmt.Errorf("could not insert the state. PoppyWrite. err: %w", errState)
		}
	}

	if w.Self != nil {
		if err := h.poppyApplyChange(ctx, tx, w.Self, now); err != nil {
			return err
		}
	}

	if w.Message != nil {
		w.Message.TMCreate = &now
		w.Message.TMUpdate = nil
		w.Message.TMDelete = nil
		if err := h.poppyInsertRow(ctx, tx, messagesTable, w.Message); err != nil {
			return fmt.Errorf("could not insert the message. PoppyWrite. err: %w", err)
		}
	}

	if w.Child != nil {
		if err := h.poppyApplyChange(ctx, tx, w.Child, now); err != nil {
			return err
		}
	}

	if w.ConversationUpdate != nil {
		if err := h.poppyUpdateConversation(ctx, tx, w.ConversationUpdate, now); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("could not commit the transaction. PoppyWrite. err: %w", err)
	}
	committed = true

	return nil
}

// poppyUpdateConversation updates the conversation row. It runs after the state changes, so the
// state row is locked first.
func (h *handler) poppyUpdateConversation(ctx context.Context, tx execer, u *poppy.ConversationUpdate, now time.Time) error {
	fields := map[conversation.Field]any{conversation.FieldTMUpdate: &now}
	for k, v := range u.Fields {
		fields[k] = v
	}

	prepared, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("could not prepare fields. poppyUpdateConversation. err: %w", err)
	}

	query, args, err := squirrel.Update(conversationsTable).SetMap(prepared).Where(squirrel.Eq{"id": u.ID.Bytes()}).PlaceholderFormat(squirrel.Question).ToSql()
	if err != nil {
		return fmt.Errorf("could not build the update. poppyUpdateConversation. err: %w", err)
	}

	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not update the conversation. poppyUpdateConversation. err: %w", err)
	}
	return nil
}

// PoppyHandoffExpiredList returns the conversations whose handoff request is pending and was made at
// or before the given time, oldest first.
func (h *handler) PoppyHandoffExpiredList(ctx context.Context, before time.Time, limit int) ([]uuid.UUID, error) {
	query := "SELECT conversation_id FROM " + poppyStatesTable + " WHERE handoff = ? AND tm_handoff <= ? ORDER BY tm_handoff ASC LIMIT ?"

	rows, err := h.db.QueryContext(ctx, query, string(poppy.HandoffPending), before, limit)
	if err != nil {
		return nil, fmt.Errorf("could not query. PoppyHandoffExpiredList. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []uuid.UUID{}
	for rows.Next() {
		var id []byte
		if errScan := rows.Scan(&id); errScan != nil {
			return nil, fmt.Errorf("could not scan. PoppyHandoffExpiredList. err: %w", errScan)
		}
		res = append(res, uuidFromBytes(id))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("could not iterate. PoppyHandoffExpiredList. err: %w", err)
	}

	return res, nil
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (h *handler) poppyInsertRow(ctx context.Context, tx execer, table string, row any) error {
	fields, err := commondatabasehandler.PrepareFields(row)
	if err != nil {
		return fmt.Errorf("could not prepare fields. err: %w", err)
	}

	query, args, err := squirrel.Insert(table).SetMap(fields).PlaceholderFormat(squirrel.Question).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. err: %w", err)
	}

	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. err: %w", err)
	}
	return nil
}

// poppyApplyChange updates the state row conditionally and inserts the events of the change.
// The update always advances event_seq, so the affected row count only tells that the condition matched.
func (h *handler) poppyApplyChange(ctx context.Context, tx *sql.Tx, c *poppy.StateChange, now time.Time) error {
	n := len(c.Events)
	if n == 0 && !c.LockOnly {
		return fmt.Errorf("a state change needs at least one event")
	}

	sb := squirrel.Update(poppyStatesTable).PlaceholderFormat(squirrel.Question).
		Set("event_seq", squirrel.Expr("event_seq + ?", n)).
		Set("tm_update", now)

	switch c.Pending {
	case poppy.PendingInc:
		// pending_requests must be set before tm_pending: the statement is evaluated from left to right.
		cutoff := now.Add(-poppy.WorkingTimeout)
		sb = sb.
			Set("pending_requests", squirrel.Expr("CASE WHEN tm_pending IS NULL OR tm_pending < ? THEN 1 ELSE pending_requests + 1 END", cutoff)).
			Set("tm_pending", now)
	case poppy.PendingDec:
		sb = sb.Set("pending_requests", squirrel.Expr("CASE WHEN pending_requests > 0 THEN pending_requests - 1 ELSE 0 END"))
	case poppy.PendingReset:
		sb = sb.Set("pending_requests", 0)
	}
	if c.SetHandoff != nil {
		sb = sb.Set("handoff", string(*c.SetHandoff))
	}
	if c.SetResponder != nil {
		sb = sb.Set("responder", string(*c.SetResponder))
	}
	if c.SetHandoffTime {
		sb = sb.Set("tm_handoff", now)
	}
	if c.SetClosed != nil {
		sb = sb.Set("closed", boolToInt(*c.SetClosed))
	}
	if c.SetOpenDirectID != nil {
		sb = sb.Set("open_direct_id", c.SetOpenDirectID.Bytes())
	}

	sb = sb.Where(squirrel.Eq{"conversation_id": c.ConversationID.Bytes()})
	if c.RequireOpen {
		sb = sb.Where(squirrel.Eq{"closed": 0})
	}
	if c.ExpectOpenDirectID != nil {
		sb = sb.Where(squirrel.Eq{"open_direct_id": c.ExpectOpenDirectID.Bytes()})
	}
	if c.ExpectHandoff != nil {
		sb = sb.Where(squirrel.Eq{"handoff": string(*c.ExpectHandoff)})
	}
	if c.ExpectResponder != nil {
		sb = sb.Where(squirrel.Eq{"responder": string(*c.ExpectResponder)})
	}

	if c.ExpectAccount != nil {
		sb = sb.Where(squirrel.Eq{"account_phone_number": c.ExpectAccount.PhoneNumber, "account_email": c.ExpectAccount.Email})
	}

	if c.ExpectHandoffBefore != nil {
		sb = sb.Where(squirrel.LtOrEq{"tm_handoff": *c.ExpectHandoffBefore})
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("could not build the update. poppyApplyChange. err: %w", err)
	}

	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("could not update the state. poppyApplyChange. err: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("could not get the affected rows. poppyApplyChange. err: %w", err)
	}
	if affected != 1 {
		return ErrConditionFailed
	}

	if n == 0 {
		return nil
	}

	// the update holds the row lock, so the sequence read here belongs to this transaction.
	var newSeq int64
	if err := tx.QueryRowContext(ctx, "SELECT event_seq FROM "+poppyStatesTable+" WHERE conversation_id = ?", c.ConversationID.Bytes()).Scan(&newSeq); err != nil {
		return fmt.Errorf("could not read the event sequence. poppyApplyChange. err: %w", err)
	}

	seq := newSeq - int64(n) + 1
	for _, ev := range c.Events {
		ev.ID = "evt_" + strings.ReplaceAll(h.utilHandler.UUIDCreate().String(), "-", "")
		ev.CreatedAt = now.Format(time.RFC3339Nano)

		body, err := json.Marshal(ev)
		if err != nil {
			return fmt.Errorf("could not marshal the event. poppyApplyChange. err: %w", err)
		}

		if _, err := tx.ExecContext(ctx,
			"INSERT INTO "+poppyEventsTable+" (conversation_id, seq, id, type, body, tm_create) VALUES (?, ?, ?, ?, ?, ?)",
			c.ConversationID.Bytes(), seq, []byte(ev.ID), string(ev.Type), string(body), now,
		); err != nil {
			return fmt.Errorf("could not insert the event. poppyApplyChange. err: %w", err)
		}
		seq++
	}

	return nil
}

// PoppyAccountBind binds the account to the conversation that uses none yet, and to its Direct
// conversations. The rootID is the conversation that is not a Direct conversation. The Direct
// conversations take the account of the root, so a family never uses two accounts: a caller that lost
// the race reads the state again and sees the account of the winner.
// A deadlock or a lock wait timeout is retried once.
func (h *handler) PoppyAccountBind(ctx context.Context, rootID uuid.UUID, account poppy.Account, scope string) error {
	err := h.poppyAccountBindTx(ctx, rootID, account, scope)
	if isMySQLError(err, mysqlDeadlock, mysqlLockWait) {
		logrus.WithField("func", "PoppyAccountBind").Infof("Retrying the write. err: %v", err)
		err = h.poppyAccountBindTx(ctx, rootID, account, scope)
	}
	return err
}

func (h *handler) poppyAccountBindTx(ctx context.Context, rootID uuid.UUID, account poppy.Account, scope string) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not begin the transaction. PoppyAccountBind. err: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	now := time.Now().UTC()
	if t := h.utilHandler.TimeNow(); t != nil {
		now = t.UTC()
	}

	// the root is locked first: the same order of the locks as PoppyWrite, the parent then the Direct
	// conversation.
	if _, err := tx.ExecContext(ctx,
		"UPDATE "+poppyStatesTable+" SET account_phone_number = ?, account_email = ?, account_scope = ?, tm_update = ? WHERE conversation_id = ? AND account_phone_number = '' AND account_email = ''",
		account.PhoneNumber, account.Email, scope, now, rootID.Bytes(),
	); err != nil {
		return fmt.Errorf("could not bind the account. PoppyAccountBind. err: %w", err)
	}

	root, err := poppyStateGet(ctx, tx, rootID)
	if err != nil {
		return fmt.Errorf("could not get the state. PoppyAccountBind. err: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		"UPDATE "+poppyStatesTable+" SET account_phone_number = ?, account_email = ?, account_scope = ?, tm_update = ? WHERE parent_conversation_id = ? AND account_phone_number = '' AND account_email = ''",
		root.AccountPhoneNumber, root.AccountEmail, root.AccountScope, now, rootID.Bytes(),
	); err != nil {
		return fmt.Errorf("could not bind the account of the Direct conversations. PoppyAccountBind. err: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("could not commit the transaction. PoppyAccountBind. err: %w", err)
	}
	committed = true

	return nil
}

// PoppyHistoryList returns the newest messages with a text of the conversations of the configuration that
// use the account, newest first. The excluded conversation and deleted conversations are left out.
func (h *handler) PoppyHistoryList(ctx context.Context, customerID, poppyID uuid.UUID, account poppy.Account, excludeConversationID uuid.UUID, limit int) ([]*poppy.HistoryMessage, error) {
	// the marker without an address is the account of nobody
	if account.IsNone() || (account.PhoneNumber == poppy.AccountEmailMarker && account.Email == "") {
		return []*poppy.HistoryMessage{}, nil
	}

	query := "SELECT e.body FROM " + poppyStatesTable + " s" +
		" JOIN " + poppyEventsTable + " e ON e.conversation_id = s.conversation_id" +
		" JOIN " + conversationsTable + " c ON c.id = s.conversation_id" +
		" WHERE s.poppy_id = ? AND s.account_phone_number = ? AND s.account_email = ? AND s.customer_id = ? AND s.conversation_id <> ?" +
		" AND c.tm_delete IS NULL AND e.type = ?" +
		" ORDER BY e.tm_create DESC, e.conversation_id ASC, e.seq DESC LIMIT ? OFFSET ?"

	// a message can have no text, so more than one page can be needed to fill the history.
	res := []*poppy.HistoryMessage{}
	for offset := 0; len(res) < limit && offset < poppyHistoryPage*poppyHistoryMaxPages; offset += poppyHistoryPage {
		events, err := h.poppyEvents(ctx, query, poppyID.Bytes(), account.PhoneNumber, account.Email, customerID.Bytes(), excludeConversationID.Bytes(), string(poppy.EventTypeMessage), poppyHistoryPage, offset)
		if err != nil {
			return nil, fmt.Errorf("could not get the history. PoppyHistoryList. err: %w", err)
		}
		for _, ev := range events {
			if len(res) < limit && ev.Message != nil && ev.Message.Text != "" {
				res = append(res, &poppy.HistoryMessage{Role: ev.Message.Role, Text: ev.Message.Text, CreatedAt: ev.CreatedAt})
			}
		}
		if len(events) < poppyHistoryPage {
			break
		}
	}

	return res, nil
}
