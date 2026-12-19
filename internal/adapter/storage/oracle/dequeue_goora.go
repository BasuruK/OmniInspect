//go:build !windows || goora

package oracle

import (
	"OmniView/internal/core/domain"
	"context"
	"database/sql"
	"fmt"

	go_ora "github.com/sijms/go-ora/v3"
)

// dequeueBlock calls OMNI_TRACER_API.Dequeue_Array_Events from an anonymous
// PL/SQL block and hands the rows back through a ref cursor.
//
// DO NOT bind the two OUT collections (OMNI_TRACER_PAYLOAD_ARRAY /
// OMNI_TRACER_RAW_ARRAY) directly with go_ora.RegisterType + go_ora.Out, which
// is what the ODPI code does. go-ora v3.0.1 crashes the whole process with a nil
// pointer dereference in a driver goroutine (parameter_coder.(*lobParameter).Read
// via ObjectParameter.Decode) while decoding the BLOB attribute of an object in
// an OUT collection. It cannot be recovered, and because the dequeue is
// IMMEDIATE the event is lost as well. Reading through a ref cursor avoids the
// broken path. If go-ora is upgraded, re-test this before changing the approach.
//
// Pairing of ids to payloads: the cursor joins TABLE(m) and TABLE(ids) by
// ROWNUM, which relies on TABLE() returning collection order (true in practice;
// Oracle does not promise it). That is acceptable here because the ids are only
// ever used in a log line when a payload fails to parse (see
// tracer_service.processBatch); delivery order is the cursor order, which
// TestDequeue_OrderAndPairing checks against the queue table.
const dequeueBlock = `DECLARE
  m   OMNI_TRACER_PAYLOAD_ARRAY;
  ids OMNI_TRACER_RAW_ARRAY;
  n   INTEGER;
BEGIN
  OMNI_TRACER_API.Dequeue_Array_Events(:sub, :bs, :wt, m, ids, n);
  :cnt := n;
  OPEN :cur FOR
    SELECT a.json_data, b.id FROM
      (SELECT ROWNUM rn, t.json_data FROM TABLE(m) t) a
      JOIN (SELECT ROWNUM rn, r.column_value id FROM TABLE(ids) r) b ON a.rn = b.rn
    ORDER BY a.rn;
END;`

// BulkDequeueTracerMessages dequeues up to subscriber.BatchSize() messages,
// waiting up to subscriber.WaitTime() seconds when the queue is empty.
// The wait is interrupted when ctx is cancelled (go-ora sends a break to the
// server), in which case ctx.Err() is returned.
func (oa *OracleAdapter) BulkDequeueTracerMessages(ctx context.Context, subscriber domain.Subscriber) ([]string, [][]byte, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, 0, err
	}
	if oa.db == nil {
		return nil, nil, 0, domain.ErrDatabaseNotConnected
	}
	if subscriber.BatchSize().Int() <= 0 {
		return nil, nil, 0, fmt.Errorf("batch size must be > 0")
	}

	// A dedicated connection keeps the ref cursor on the session that opened it.
	conn, err := oa.db.Conn(ctx)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("failed to dequeue messages: %w", err)
	}
	defer conn.Close()

	var count int64
	var cursor go_ora.RefCursor
	_, err = conn.ExecContext(ctx, dequeueBlock,
		sql.Named("sub", subscriber.ConsumerName()),
		sql.Named("bs", subscriber.BatchSize().Int()),
		sql.Named("wt", subscriber.WaitTime().Int()),
		sql.Named("cnt", go_ora.Out{Dest: &count}),
		sql.Named("cur", go_ora.Out{Dest: &cursor}),
	)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, 0, ctxErr
		}
		if isNoMessages(err) {
			return []string{}, [][]byte{}, 0, nil
		}
		return nil, nil, 0, fmt.Errorf("failed to dequeue messages: %w", err)
	}
	defer cursor.Close()

	if count == 0 {
		return []string{}, [][]byte{}, 0, nil
	}

	rows, err := go_ora.WrapRefCursor(ctx, conn, &cursor)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("failed to read dequeued messages: %w", err)
	}
	defer rows.Close()

	messages := make([]string, 0, count)
	msgIDs := make([][]byte, 0, count)
	for rows.Next() {
		var payload, id []byte
		if err := rows.Scan(&payload, &id); err != nil {
			return nil, nil, 0, fmt.Errorf("failed to read dequeued messages: %w", err)
		}
		messages = append(messages, string(payload))
		msgIDs = append(msgIDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, 0, fmt.Errorf("failed to read dequeued messages: %w", err)
	}

	// The messages are already consumed (IMMEDIATE visibility), so a short read
	// must be loud rather than silently delivering a partial batch.
	if int64(len(messages)) != count {
		return nil, nil, 0, fmt.Errorf("%w: procedure reported %d, cursor returned %d", domain.ErrDequeueResultMismatch, count, len(messages))
	}

	return messages, msgIDs, len(messages), nil
}
