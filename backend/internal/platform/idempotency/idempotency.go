// Package idempotency lets clients repeat a request safely: the same key gives
// the first response again.
package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
	"github.com/equinox-jj/Lapak/backend/internal/platform/schedule"
)

var ErrMismatch = apperr.New("IDEMPOTENCY_MISMATCH", "This Idempotency-Key was used for a different request.")

var (
	// Module serves the API.
	Module = fx.Module("idempotency", fx.Provide(New))

	// WorkerModule deletes keys that are too old to count.
	WorkerModule = fx.Module("idempotency", fx.Provide(schedule.AsJob(newCleanupJob)))
)

type (
	Runner struct{ pool *pgxpool.Pool }

	// Request is what must be the same when a key is used again.
	Request struct {
		UserID    uuid.UUID
		Key       string // from the client, which must send a UUID
		Operation string // such as "POST /v1/checkouts"
		Body      any    // the decoded body
	}

	Response struct {
		Status int
		Body   json.RawMessage
	}
)

func newCleanupJob(pool *pgxpool.Pool) schedule.Job {
	return schedule.Job{Name: "delete old idempotency keys", Every: time.Hour, Run: func(ctx context.Context) error {
		_, err := db.New(pool).DeleteOldIdempotencyKeys(ctx)
		return err
	}}
}

func New(pool *pgxpool.Pool) *Runner { return &Runner{pool: pool} }

// ParseKey checks an Idempotency-Key header.
func ParseKey(key string) (uuid.UUID, error) {
	id, err := uuid.Parse(key)
	if err != nil {
		return uuid.Nil, apperr.Validation(apperr.Field{
			Name:    "Idempotency-Key",
			Code:    "INVALID_FORMAT",
			Message: "Must be a UUID.",
		})
	}

	return id, nil
}

// Run calls do once per key, and returns its response again for 24 hours. The
// key and the changes of do share a transaction, so both are saved or neither. A
// request that fails is not saved: the client can correct it and use the key
// again. A repeat that arrives early waits for the first request.
//
// All queries in do must use the transaction. It holds a connection, and waiting
// for a second one can block every request when the pool is empty.
func (r *Runner) Run(
	ctx context.Context,
	req Request,
	do func(ctx context.Context, tx pgx.Tx) (status int, body any, err error),
) (Response, error) {
	key, err := ParseKey(req.Key)
	if err != nil {
		return Response{}, err
	}

	hash, err := req.hash()
	if err != nil {
		return Response{}, err
	}

	var res Response
	err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		claimed, err := q.ClaimIdempotencyKey(ctx, db.ClaimIdempotencyKeyParams{
			UserID:      req.UserID,
			Key:         key.String(),
			RequestHash: hash,
		})
		if err != nil {
			return fmt.Errorf("claim idempotency key: %w", err)
		}

		if claimed == 0 {
			res, err = saved(ctx, q, req.UserID, key.String(), hash)
			return err
		}

		status, body, err := do(ctx, tx)
		if err != nil {
			return err
		}

		if res, err = newResponse(status, body); err != nil {
			return err
		}

		err = q.SaveIdempotentResponse(ctx, db.SaveIdempotentResponseParams{
			UserID:       req.UserID,
			Key:          key.String(),
			StatusCode:   int32(status), //nolint:gosec // an HTTP status
			ResponseBody: res.Body,
		})
		if err != nil {
			return fmt.Errorf("save idempotent response: %w", err)
		}

		return nil
	})
	if err != nil {
		return Response{}, err
	}

	return res, nil
}

func (r Request) hash() (string, error) {
	body, err := json.Marshal(r.Body)
	if err != nil {
		return "", fmt.Errorf("encode %s request: %w", r.Operation, err)
	}

	sum := sha256.Sum256(append([]byte(r.Operation+"\n"), body...))
	return hex.EncodeToString(sum[:]), nil
}

func saved(ctx context.Context, q *db.Queries, userID uuid.UUID, key, hash string) (Response, error) {
	row, err := q.GetIdempotentResponse(ctx, db.GetIdempotentResponseParams{UserID: userID, Key: key})
	if err != nil {
		return Response{}, fmt.Errorf("get idempotent response: %w", err)
	}

	if row.RequestHash != hash {
		return Response{}, ErrMismatch
	}

	if row.StatusCode == nil {
		return Response{}, errors.New("idempotency key has no response")
	}

	return Response{Status: int(*row.StatusCode), Body: row.ResponseBody}, nil
}

func newResponse(status int, body any) (Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return Response{}, fmt.Errorf("encode idempotent response: %w", err)
	}

	return Response{Status: status, Body: data}, nil
}
