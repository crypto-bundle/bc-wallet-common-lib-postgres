/*
 * MIT NON-AI License
 *
 * Copyright (c) 2022-2025 Aleksei Kotelnikov(gudron2s@gmail.com)
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy of the software and associated documentation files (the "Software"),
 * to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
 * and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.
 *
 * In addition, the following restrictions apply:
 *
 * 1. The Software and any modifications made to it may not be used for the purpose of training or improving machine learning algorithms,
 * including but not limited to artificial intelligence, natural language processing, or data mining. This condition applies to any derivatives,
 * modifications, or updates based on the Software code. Any usage of the Software in an AI-training dataset is considered a breach of this License.
 *
 * 2. The Software may not be included in any dataset used for training or improving machine learning algorithms,
 * including but not limited to artificial intelligence, natural language processing, or data mining.
 *
 * 3. Any person or organization found to be in violation of these restrictions will be subject to legal action and may be held liable
 * for any damages resulting from such use.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
 * DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE
 * OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
 *
 */

package pgx

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrUnableGetTransactionFromContext = errors.New("unable get transaction from context")
	ErrNotInContextualTxStatement      = errors.New("unable to commit transaction statement - not in tx statement")
)

type transactionCtxKey string

//nolint:gochecknoglobals // it's ok
var transactionKey = transactionCtxKey("transaction")

// Querier is a common statement executor interface,
// implemented by *pgxpool.Pool and pgx.Tx...
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// BeginTx ....
func (c *Connection) BeginTx() (pgx.Tx, error) {
	tx, err := c.Pool.Begin(context.Background())
	if err != nil {
		return nil, c.e.ErrorOnly(err)
	}

	return tx, nil
}

// BeginTxWithRollbackOnError ....
func (c *Connection) BeginTxWithRollbackOnError(ctx context.Context,
	callback func(txStmtCtx context.Context) error,
) error {
	err := c.BeginReadCommittedTxRollbackOnError(ctx, callback)
	if err != nil {
		return c.e.ErrorNoWrap(err)
	}

	return nil
}

func (c *Connection) BeginReadCommittedTxRollbackOnError(ctx context.Context,
	callback func(txStmtCtx context.Context) error,
) error {
	txStmt, err := c.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.ReadCommitted,
		AccessMode: pgx.ReadWrite,
	})
	if err != nil {
		return c.e.ErrorOnly(err)
	}

	newCtx := context.WithValue(ctx, transactionKey, txStmt)

	err = callback(newCtx)
	if err != nil {
		rollbackErr := txStmt.Rollback(ctx)
		if rollbackErr != nil {
			return c.e.ErrorOnly(rollbackErr)
		}

		return c.e.ErrorOnly(err)
	}

	err = txStmt.Commit(ctx)
	if err != nil {
		return c.e.ErrorOnly(err)
	}

	return nil
}

func (c *Connection) BeginReadUncommittedTxRollbackOnError(ctx context.Context,
	callback func(txStmtCtx context.Context) error,
) error {
	txStmt, err := c.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.ReadUncommitted,
		AccessMode: pgx.ReadWrite,
	})
	if err != nil {
		return c.e.ErrorOnly(err)
	}

	newCtx := context.WithValue(ctx, transactionKey, txStmt)

	err = callback(newCtx)
	if err != nil {
		rollbackErr := txStmt.Rollback(ctx)
		if rollbackErr != nil {
			c.l.Warn("unable to rollback transaction, probably tx in pending status",
				c.lh.ErrorAttr(rollbackErr))

			return c.e.ErrorOnly(rollbackErr)
		}

		return c.e.ErrorOnly(err)
	}

	err = txStmt.Commit(ctx)
	if err != nil {
		return c.e.ErrorOnly(err)
	}

	return nil
}

// BeginContextualTxStatement ....
func (c *Connection) BeginContextualTxStatement(ctx context.Context) (context.Context, error) {
	txStmt, err := c.Pool.Begin(ctx)
	if err != nil {
		return nil, c.e.ErrorOnly(err)
	}

	return context.WithValue(ctx, transactionKey, txStmt), nil
}

// CommitContextualTxStatement ....
func (c *Connection) CommitContextualTxStatement(ctx context.Context) error {
	tx, inTransaction := ctx.Value(transactionKey).(pgx.Tx)
	if !inTransaction {
		return c.e.ErrorOnly(ErrNotInContextualTxStatement)
	}

	err := tx.Commit(ctx)
	if err != nil {
		return c.e.ErrorOnly(err)
	}

	return nil
}

// RollbackContextualTxStatement ....
func (c *Connection) RollbackContextualTxStatement(ctx context.Context) error {
	tx, inTransaction := ctx.Value(transactionKey).(pgx.Tx)
	if !inTransaction {
		return c.e.ErrorOnly(ErrNotInContextualTxStatement)
	}

	err := tx.Rollback(ctx)
	if err != nil {
		return c.e.ErrorOnly(err)
	}

	return nil
}

func (c *Connection) TryWithTransaction(ctx context.Context, sqlExecutionFunc func(stmt Querier) error) error {
	var stmt Querier = c.Pool

	tx, inTransaction := ctx.Value(transactionKey).(pgx.Tx)
	if inTransaction {
		stmt = tx
	}

	return sqlExecutionFunc(stmt)
}

func (c *Connection) MustWithTransaction(ctx context.Context, sqlInTxExecutionFunc func(stmt pgx.Tx) error) error {
	tx, inTransaction := ctx.Value(transactionKey).(pgx.Tx)
	if inTransaction {
		return sqlInTxExecutionFunc(tx)
	}

	return c.e.ErrorOnly(ErrUnableGetTransactionFromContext)
}
