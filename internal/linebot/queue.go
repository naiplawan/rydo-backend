package linebot

import (
	"context"
	"errors"
	"github.com/hibiken/asynq"
)

// Relay reserves a bounded dispatch window in PostgreSQL before enqueueing.
// A failed enqueue or a lost Redis job is eligible again after DispatchDelay.
func (s *Service) Relay(ctx context.Context, client *asynq.Client) error {
	rows, e := s.DB.Query(ctx, `WITH eligible AS (SELECT event_id FROM line_inbox WHERE status IN ('pending','processing') AND next_dispatch_at<=now() AND next_attempt_at<=now() AND (lease_until IS NULL OR lease_until<now()) ORDER BY received_at LIMIT 100 FOR UPDATE SKIP LOCKED) UPDATE line_inbox i SET next_dispatch_at=now()+$1::bigint*interval '1 millisecond' FROM eligible e WHERE i.event_id=e.event_id RETURNING i.event_id`, s.Config.DispatchDelay.Milliseconds())
	if e != nil {
		return e
	}
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return e
	}
	for _, id := range ids {
		if _, e = client.EnqueueContext(ctx, asynq.NewTask("line:reply", []byte(id)), asynq.MaxRetry(0), asynq.Timeout(s.Config.Lease)); e != nil {
			return errors.New("queue unavailable")
		}
	}
	return nil
}
func (s *Service) Handler() asynq.Handler {
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		if t.Type() != "line:reply" {
			return asynq.SkipRetry
		}
		if e := s.Process(ctx, string(t.Payload())); e != nil {
			return errors.New("inbox processing unavailable")
		}
		return nil
	})
}

// Counts exposes aggregate operational state, never sender IDs or payloads.
func (s *Service) Counts(ctx context.Context) (map[string]int64, error) {
	rows, e := s.DB.Query(ctx, `SELECT status,count(*) FROM line_inbox GROUP BY status`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := map[string]int64{}
	for rows.Next() {
		var state string
		var n int64
		if e = rows.Scan(&state, &n); e != nil {
			return nil, e
		}
		result[state] = n
	}
	return result, rows.Err()
}
