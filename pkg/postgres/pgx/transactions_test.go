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
	"io"
	"log/slog"
	"strings"
	"testing"

	pgxv5 "github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestConnection(t *testing.T) (*Connection, *fakePgxServer) {
	t.Helper()

	srv := newFakePgxServer()

	poolConfig, err := pgxpool.ParseConfig("host=127.0.0.1 user=postgres dbname=postgres sslmode=disable")
	if err != nil {
		t.Fatalf("unable to parse pool config: %v", err)
	}

	poolConfig.ConnConfig.DialFunc = srv.DialFunc()
	poolConfig.MaxConns = 4

	pool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		t.Fatalf("unable to create pgxpool: %v", err)
	}

	t.Cleanup(pool.Close)

	conn := &Connection{
		l:    newTestLogger(),
		e:    newConfigErrFormatter(),
		lh:   NewMockLoggerHelper(),
		Pool: pool,
	}

	return conn, srv
}

// assertQueryIssued is a convenience helper: the fake server records every
// observed query, so expectations about isolation levels are asserted against
// the actual SQL text sent over the wire.
func assertQueryIssued(t *testing.T, srv *fakePgxServer, want string) {
	t.Helper()

	for _, query := range srv.Queries() {
		if strings.EqualFold(query, want) {
			return
		}
	}

	t.Fatalf("expected query %q to be issued, observed queries: %v", want, srv.Queries())
}

func TestConnection_BeginTx_Success(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^commit$`, nil)

	tx, err := conn.BeginTx()
	if err != nil {
		t.Fatalf("BeginTx returned unexpected error: %v", err)
	}
	if tx == nil {
		t.Fatal("BeginTx returned nil transaction")
	}

	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("unable to commit transaction: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginTx_ErrorOnBegin(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, errors.New("begin failed"))

	tx, err := conn.BeginTx()
	if err == nil {
		t.Fatal("BeginTx expected error, got nil")
	}
	if !strings.Contains(err.Error(), "begin failed") {
		t.Fatalf("BeginTx error must contain the driver error, got: %v", err)
	}
	if tx != nil {
		t.Fatal("BeginTx must return nil transaction on error")
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginTxWithRollbackOnError_CommitsOnCallbackSuccess(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read committed read write$`, nil)
	srv.ExpectQuery(`^commit$`, nil)

	callbackInvoked := false
	err := conn.BeginTxWithRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		callbackInvoked = true

		return nil
	})
	if err != nil {
		t.Fatalf("BeginTxWithRollbackOnError returned unexpected error: %v", err)
	}
	if !callbackInvoked {
		t.Fatal("callback was not invoked")
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginTxWithRollbackOnError_RollsBackOnCallbackError(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read committed read write$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	errCallback := errors.New("callback failed")
	err := conn.BeginTxWithRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return errCallback
	})
	if err == nil {
		t.Fatal("expected error from BeginTxWithRollbackOnError, got nil")
	}
	if !errors.Is(err, errCallback) {
		t.Fatalf("error must wrap the callback error, got: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginTxWithRollbackOnError_DoesNotInvokeCallbackOnBeginError(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read committed read write$`, errors.New("begin failed"))

	callbackInvoked := false
	err := conn.BeginTxWithRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		callbackInvoked = true

		return nil
	})
	if err == nil {
		t.Fatal("expected error from BeginTxWithRollbackOnError, got nil")
	}
	if callbackInvoked {
		t.Fatal("callback must not be invoked when begin fails")
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginTxWithRollbackOnError_ContextualAccessInCallback(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read committed read write$`, nil)
	srv.ExpectQuery(`^commit$`, nil)

	err := conn.BeginTxWithRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		txFromCtx, ok := txStmtCtx.Value(transactionKey).(pgxv5.Tx)
		if !ok {
			t.Fatal("callback context does not hold pgx.Tx under transactionKey")
		}

		err := conn.MustWithTransaction(txStmtCtx, func(stmt pgxv5.Tx) error {
			if stmt != txFromCtx {
				t.Fatal("MustWithTransaction must pass the transaction stored in callback context")
			}

			return nil
		})
		if err != nil {
			t.Fatalf("MustWithTransaction returned unexpected error: %v", err)
		}

		err = conn.TryWithTransaction(txStmtCtx, func(stmt Querier) error {
			if stmt != Querier(txFromCtx) {
				t.Fatal("TryWithTransaction must use the transaction stored in callback context")
			}

			return nil
		})
		if err != nil {
			t.Fatalf("TryWithTransaction returned unexpected error: %v", err)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("BeginTxWithRollbackOnError returned unexpected error: %v", err)
	}

	srv.AssertExpectations(t)
}

// TestConnection_BeginTxWithRollbackOnError_CallerContextHandling documents the actual
// pgx-package behavior: the caller context IS propagated to the driver, so a canceled
// caller context fails the call before any query is issued.
func TestConnection_BeginTxWithRollbackOnError_CallerContextHandling(t *testing.T) {
	conn, srv := newTestConnection(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	callbackInvoked := false
	err := conn.BeginTxWithRollbackOnError(ctx, func(txStmtCtx context.Context) error {
		callbackInvoked = true

		return nil
	})
	if err == nil {
		t.Fatal("pgx implementation honors the caller context, expected error, got nil")
	}
	if callbackInvoked {
		t.Fatal("callback must not be invoked when caller context is canceled")
	}

	// no query must reach the server on the canceled-context path
	srv.AssertExpectations(t)
}

// TestConnection_BeginTxWithRollbackOnError_BeginIsolationLevel verifies the explicit
// read committed isolation request sent by the pgx implementation.
func TestConnection_BeginTxWithRollbackOnError_BeginIsolationLevel(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read committed read write$`, nil)
	srv.ExpectQuery(`^commit$`, nil)

	err := conn.BeginTxWithRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return nil
	})
	if err != nil {
		t.Fatalf("BeginTxWithRollbackOnError returned unexpected error: %v", err)
	}

	assertQueryIssued(t, srv, "begin isolation level read committed read write")

	srv.AssertExpectations(t)
}

func TestConnection_BeginReadCommittedTxRollbackOnError_CommitsOnCallbackSuccess(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read committed read write$`, nil)
	srv.ExpectQuery(`^commit$`, nil)

	err := conn.BeginReadCommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return nil
	})
	if err != nil {
		t.Fatalf("BeginReadCommittedTxRollbackOnError returned unexpected error: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginReadCommittedTxRollbackOnError_RollsBackOnCallbackError(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read committed read write$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	errCallback := errors.New("callback failed")
	err := conn.BeginReadCommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return errCallback
	})
	if err == nil {
		t.Fatal("expected error from BeginReadCommittedTxRollbackOnError, got nil")
	}
	if !errors.Is(err, errCallback) {
		t.Fatalf("error must wrap the callback error, got: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginReadCommittedTxRollbackOnError_RollbackErrorPrevails(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read committed read write$`, nil)
	srv.ExpectQuery(`^rollback$`, errSentinelRollback)

	errCallback := errors.New("callback failed")
	err := conn.BeginReadCommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return errCallback
	})
	if err == nil {
		t.Fatal("expected error from BeginReadCommittedTxRollbackOnError, got nil")
	}
	if !strings.Contains(err.Error(), errSentinelRollback.Error()) {
		t.Fatalf("rollback error must prevail over callback error, got: %v", err)
	}
	if errors.Is(err, errCallback) {
		t.Fatalf("callback error must be discarded when rollback fails, got: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginReadCommittedTxRollbackOnError_DoesNotInvokeCallbackOnBeginError(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read committed read write$`, errors.New("begin failed"))

	callbackInvoked := false
	err := conn.BeginReadCommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		callbackInvoked = true

		return nil
	})
	if err == nil {
		t.Fatal("expected error from BeginReadCommittedTxRollbackOnError, got nil")
	}
	if callbackInvoked {
		t.Fatal("callback must not be invoked when begin fails")
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_CommitsOnCallbackSuccess(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read uncommitted read write$`, nil)
	srv.ExpectQuery(`^commit$`, nil)

	err := conn.BeginReadUncommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return nil
	})
	if err != nil {
		t.Fatalf("BeginReadUncommittedTxRollbackOnError returned unexpected error: %v", err)
	}

	assertQueryIssued(t, srv, "begin isolation level read uncommitted read write")

	srv.AssertExpectations(t)
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_RollsBackOnCallbackError(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read uncommitted read write$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	errCallback := errors.New("callback failed")
	err := conn.BeginReadUncommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return errCallback
	})
	if err == nil {
		t.Fatal("expected error from BeginReadUncommittedTxRollbackOnError, got nil")
	}
	if !errors.Is(err, errCallback) {
		t.Fatalf("error must wrap the callback error, got: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_RollbackErrorPrevails(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read uncommitted read write$`, nil)
	srv.ExpectQuery(`^rollback$`, errSentinelRollback)

	errCallback := errors.New("callback failed")
	err := conn.BeginReadUncommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return errCallback
	})
	if err == nil {
		t.Fatal("expected error from BeginReadUncommittedTxRollbackOnError, got nil")
	}
	if !strings.Contains(err.Error(), errSentinelRollback.Error()) {
		t.Fatalf("rollback error must prevail over callback error, got: %v", err)
	}
	if errors.Is(err, errCallback) {
		t.Fatalf("callback error must be discarded when rollback fails, got: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_DoesNotInvokeCallbackOnBeginError(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read uncommitted read write$`, errors.New("begin failed"))

	callbackInvoked := false
	err := conn.BeginReadUncommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		callbackInvoked = true

		return nil
	})
	if err == nil {
		t.Fatal("expected error from BeginReadUncommittedTxRollbackOnError, got nil")
	}
	if callbackInvoked {
		t.Fatal("callback must not be invoked when begin fails")
	}

	srv.AssertExpectations(t)
}

// TestConnection_BeginReadUncommittedTxRollbackOnError_ContextualAccess documents the actual
// pgx-package behavior: the callback context holds the pgx.Tx handle for BOTH isolation
// variants, so contextual helpers work inside the read uncommitted callback.
func TestConnection_BeginReadUncommittedTxRollbackOnError_ContextualAccess(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin isolation level read uncommitted read write$`, nil)
	srv.ExpectQuery(`^commit$`, nil)

	err := conn.BeginReadUncommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		txFromCtx, ok := txStmtCtx.Value(transactionKey).(pgxv5.Tx)
		if !ok {
			t.Fatal("callback context does not hold pgx.Tx under transactionKey")
		}

		err := conn.MustWithTransaction(txStmtCtx, func(stmt pgxv5.Tx) error {
			if stmt != txFromCtx {
				t.Fatal("MustWithTransaction must pass the transaction stored in callback context")
			}

			return nil
		})
		if err != nil {
			t.Fatalf("MustWithTransaction returned unexpected error: %v", err)
		}

		err = conn.TryWithTransaction(txStmtCtx, func(stmt Querier) error {
			if stmt != Querier(txFromCtx) {
				t.Fatal("TryWithTransaction must use the transaction stored in callback context")
			}

			return nil
		})
		if err != nil {
			t.Fatalf("TryWithTransaction returned unexpected error: %v", err)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("BeginReadUncommittedTxRollbackOnError returned unexpected error: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_CanceledCallerContextFails(t *testing.T) {
	conn, srv := newTestConnection(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := conn.BeginReadUncommittedTxRollbackOnError(ctx, func(txStmtCtx context.Context) error {
		t.Fatal("callback must not be invoked when caller context is canceled")

		return nil
	})
	if err == nil {
		t.Fatal("expected error from BeginReadUncommittedTxRollbackOnError with canceled context, got nil")
	}

	// no query must reach the server on the canceled-context path
	srv.AssertExpectations(t)
}

func TestConnection_BeginContextualTxStatement_ReturnsContextWithTx(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}
	if ctx == nil {
		t.Fatal("BeginContextualTxStatement returned nil context")
	}

	if _, ok := ctx.Value(transactionKey).(pgxv5.Tx); !ok {
		t.Fatal("returned context does not hold pgx.Tx under transactionKey")
	}

	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("unable to rollback contextual statement: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_BeginContextualTxStatement_ErrorOnBegin(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, errors.New("begin failed"))

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err == nil {
		t.Fatal("expected error from BeginContextualTxStatement, got nil")
	}
	if ctx != nil {
		t.Fatal("BeginContextualTxStatement must return nil context on error")
	}

	srv.AssertExpectations(t)
}

// TestConnection_BeginContextualTxStatement_CallerContextHandling documents the actual
// pgx-package behavior: the caller context IS propagated to the driver, so a canceled
// caller context fails the call before any query is issued.
func TestConnection_BeginContextualTxStatement_CallerContextHandling(t *testing.T) {
	conn, srv := newTestConnection(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	stmtCtx, err := conn.BeginContextualTxStatement(ctx)
	if err == nil {
		t.Fatal("pgx implementation honors the caller context, expected error, got nil")
	}
	if stmtCtx != nil {
		t.Fatal("BeginContextualTxStatement must return nil context on error")
	}

	// no query must reach the server on the canceled-context path
	srv.AssertExpectations(t)
}

func TestConnection_CommitContextualTxStatement_CommitsOpenStatement(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^commit$`, nil)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	if err := conn.CommitContextualTxStatement(ctx); err != nil {
		t.Fatalf("CommitContextualTxStatement returned unexpected error: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_CommitContextualTxStatement_ReturnsErrNotInContextualTxStatementOutsideTx(t *testing.T) {
	conn, _ := newTestConnection(t)

	err := conn.CommitContextualTxStatement(context.Background())
	if err == nil {
		t.Fatal("expected error from CommitContextualTxStatement outside transaction, got nil")
	}
	if !errors.Is(err, ErrNotInContextualTxStatement) {
		t.Fatalf("expected ErrNotInContextualTxStatement, got: %v", err)
	}
}

func TestConnection_CommitContextualTxStatement_ReturnsErrNotInContextualTxStatementOnWrongValueType(t *testing.T) {
	conn, _ := newTestConnection(t)

	ctx := context.WithValue(context.Background(), transactionKey, "not a transaction")

	err := conn.CommitContextualTxStatement(ctx)
	if err == nil {
		t.Fatal("expected error from CommitContextualTxStatement with wrong value type, got nil")
	}
	if !errors.Is(err, ErrNotInContextualTxStatement) {
		t.Fatalf("expected ErrNotInContextualTxStatement, got: %v", err)
	}
}

func TestConnection_CommitContextualTxStatement_PropagatesCommitError(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^commit$`, errSentinelCommit)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	err = conn.CommitContextualTxStatement(ctx)
	if err == nil {
		t.Fatal("expected error from CommitContextualTxStatement, got nil")
	}
	if !strings.Contains(err.Error(), errSentinelCommit.Error()) {
		t.Fatalf("error must contain the driver commit error, got: %v", err)
	}

	srv.AssertExpectations(t)
}

// TestConnection_CommitContextualTxStatement_DoubleCommitFails covers the unterminated
// statement contract: committing an already-committed statement must fail with
// pgx.ErrTxClosed, without any extra query being issued to the server.
func TestConnection_CommitContextualTxStatement_DoubleCommitFails(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^commit$`, nil)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	if err := conn.CommitContextualTxStatement(ctx); err != nil {
		t.Fatalf("first commit returned unexpected error: %v", err)
	}

	err = conn.CommitContextualTxStatement(ctx)
	if err == nil {
		t.Fatal("expected error from double commit, got nil")
	}
	if !errors.Is(err, pgxv5.ErrTxClosed) {
		t.Fatalf("expected pgx.ErrTxClosed, got: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_RollbackContextualTxStatement_RollsBackOpenStatement(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("RollbackContextualTxStatement returned unexpected error: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_RollbackContextualTxStatement_ReturnsErrNotInContextualTxStatementOutsideTx(t *testing.T) {
	conn, _ := newTestConnection(t)

	err := conn.RollbackContextualTxStatement(context.Background())
	if err == nil {
		t.Fatal("expected error from RollbackContextualTxStatement outside transaction, got nil")
	}
	if !errors.Is(err, ErrNotInContextualTxStatement) {
		t.Fatalf("expected ErrNotInContextualTxStatement, got: %v", err)
	}
}

func TestConnection_RollbackContextualTxStatement_PropagatesRollbackError(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^rollback$`, errSentinelRollback)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	err = conn.RollbackContextualTxStatement(ctx)
	if err == nil {
		t.Fatal("expected error from RollbackContextualTxStatement, got nil")
	}
	if !strings.Contains(err.Error(), errSentinelRollback.Error()) {
		t.Fatalf("error must contain the driver rollback error, got: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_RollbackContextualTxStatement_DoubleRollbackFails(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("first rollback returned unexpected error: %v", err)
	}

	err = conn.RollbackContextualTxStatement(ctx)
	if err == nil {
		t.Fatal("expected error from double rollback, got nil")
	}
	if !errors.Is(err, pgxv5.ErrTxClosed) {
		t.Fatalf("expected pgx.ErrTxClosed, got: %v", err)
	}

	srv.AssertExpectations(t)
}

// TestConnection_ContextualTxStatement_UnclosedStatementKeepsConnectionBusy demonstrates the
// leak contract: a contextual statement that is neither committed nor rolled back keeps the
// underlying pooled connection acquired.
func TestConnection_ContextualTxStatement_UnclosedStatementKeepsConnectionBusy(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	if got := conn.Pool.Stat().AcquiredConns(); got != 0 {
		t.Fatalf("expected 0 acquired connections before begin, got: %d", got)
	}

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	if got := conn.Pool.Stat().AcquiredConns(); got != 1 {
		t.Fatalf("unclosed contextual statement must keep 1 connection acquired, got: %d", got)
	}

	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("unable to close leaked statement: %v", err)
	}

	if got := conn.Pool.Stat().AcquiredConns(); got != 0 {
		t.Fatalf("expected 0 acquired connections after rollback, got: %d", got)
	}

	srv.AssertExpectations(t)
}

func TestConnection_TryWithTransaction_UsesPoolOutsideTransaction(t *testing.T) {
	conn, srv := newTestConnection(t)

	err := conn.TryWithTransaction(context.Background(), func(stmt Querier) error {
		if stmt != Querier(conn.Pool) {
			t.Fatal("TryWithTransaction must use the pool outside a transaction")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("TryWithTransaction returned unexpected error: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_TryWithTransaction_UsesTxInsideTransaction(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	err = conn.TryWithTransaction(ctx, func(stmt Querier) error {
		txFromCtx, ok := ctx.Value(transactionKey).(pgxv5.Tx)
		if !ok {
			t.Fatal("context does not hold pgx.Tx under transactionKey")
		}
		if stmt != Querier(txFromCtx) {
			t.Fatal("TryWithTransaction must use the transaction from context")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("TryWithTransaction returned unexpected error: %v", err)
	}

	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("unable to rollback contextual statement: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_TryWithTransaction_PropagatesCallbackErrorUnwrapped(t *testing.T) {
	conn, _ := newTestConnection(t)

	errCallback := errors.New("callback failed")
	err := conn.TryWithTransaction(context.Background(), func(stmt Querier) error {
		return errCallback
	})
	if err == nil {
		t.Fatal("expected error from TryWithTransaction, got nil")
	}
	if !errors.Is(err, errCallback) {
		t.Fatalf("TryWithTransaction must propagate callback error as-is, got: %v", err)
	}
}

func TestConnection_MustWithTransaction_ReturnsErrUnableGetTransactionFromContextOutsideTx(t *testing.T) {
	conn, _ := newTestConnection(t)

	err := conn.MustWithTransaction(context.Background(), func(stmt pgxv5.Tx) error {
		t.Fatal("callback must not be invoked outside a transaction")

		return nil
	})
	if err == nil {
		t.Fatal("expected error from MustWithTransaction outside transaction, got nil")
	}
	if !errors.Is(err, ErrUnableGetTransactionFromContext) {
		t.Fatalf("expected ErrUnableGetTransactionFromContext, got: %v", err)
	}
}

func TestConnection_MustWithTransaction_ReturnsErrUnableGetTransactionFromContextOnWrongValueType(t *testing.T) {
	conn, _ := newTestConnection(t)

	ctx := context.WithValue(context.Background(), transactionKey, "not a transaction")

	err := conn.MustWithTransaction(ctx, func(stmt pgxv5.Tx) error {
		t.Fatal("callback must not be invoked when context holds a value of wrong type")

		return nil
	})
	if err == nil {
		t.Fatal("expected error from MustWithTransaction with wrong value type, got nil")
	}
	if !errors.Is(err, ErrUnableGetTransactionFromContext) {
		t.Fatalf("expected ErrUnableGetTransactionFromContext, got: %v", err)
	}
}

func TestConnection_MustWithTransaction_ExecutesCallbackInsideTransaction(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	err = conn.MustWithTransaction(ctx, func(stmt pgxv5.Tx) error {
		if stmt == nil {
			t.Fatal("MustWithTransaction passed nil transaction")
		}
		if stmt != ctx.Value(transactionKey) {
			t.Fatal("MustWithTransaction must pass the transaction stored in context")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("MustWithTransaction returned unexpected error: %v", err)
	}

	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("unable to rollback contextual statement: %v", err)
	}

	srv.AssertExpectations(t)
}

func TestConnection_MustWithTransaction_PropagatesCallbackErrorUnwrapped(t *testing.T) {
	conn, srv := newTestConnection(t)

	srv.ExpectQuery(`^begin$`, nil)
	srv.ExpectQuery(`^rollback$`, nil)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	errCallback := errors.New("callback failed")
	err = conn.MustWithTransaction(ctx, func(stmt pgxv5.Tx) error {
		return errCallback
	})
	if err == nil {
		t.Fatal("expected error from MustWithTransaction, got nil")
	}
	if !errors.Is(err, errCallback) {
		t.Fatalf("MustWithTransaction must propagate callback error as-is, got: %v", err)
	}

	// the open contextual statement must still be closed by the caller
	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("unable to rollback contextual statement: %v", err)
	}

	srv.AssertExpectations(t)
}

//nolint:gochecknoglobals // package-level error sentinels shared by test scenarios
var (
	errSentinelCommit   = errors.New("driver commit failed")
	errSentinelRollback = errors.New("driver rollback failed")
)
