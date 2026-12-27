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

package sqlx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	jmoironsqlx "github.com/jmoiron/sqlx"
)

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestConnection(t *testing.T) (*Connection, sqlmock.Sqlmock) {
	t.Helper()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("unable to create sqlmock: %v", err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	conn := &Connection{
		l:   newTestLogger(),
		e:   newConfigErrFormatter(),
		lh:  NewMockLoggerHelper(),
		Dbx: jmoironsqlx.NewDb(db, "postgres"),
	}

	return conn, mock
}

func assertExpectationsWereMet(t *testing.T, mock sqlmock.Sqlmock) {
	t.Helper()

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unfulfilled sqlmock expectations: %v", err)
	}
}

func TestConnection_BeginTx_Success(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectCommit()

	tx, err := conn.BeginTx()
	if err != nil {
		t.Fatalf("BeginTx returned unexpected error: %v", err)
	}
	if tx == nil {
		t.Fatal("BeginTx returned nil transaction")
	}

	if err := tx.Commit(); err != nil {
		t.Fatalf("unable to commit transaction: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginTx_ErrorOnBegin(t *testing.T) {
	conn, mock := newTestConnection(t)

	errBegin := errors.New("begin failed")
	mock.ExpectBegin().WillReturnError(errBegin)

	tx, err := conn.BeginTx()
	if err == nil {
		t.Fatal("BeginTx expected error, got nil")
	}
	if !errors.Is(err, errBegin) {
		t.Fatalf("BeginTx error must wrap the driver error, got: %v", err)
	}
	if tx != nil {
		t.Fatal("BeginTx must return nil transaction on error")
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginTxWithRollbackOnError_CommitsOnCallbackSuccess(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectCommit()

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

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginTxWithRollbackOnError_RollsBackOnCallbackError(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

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

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginTxWithRollbackOnError_DoesNotInvokeCallbackOnBeginError(t *testing.T) {
	conn, mock := newTestConnection(t)

	errBegin := errors.New("begin failed")
	mock.ExpectBegin().WillReturnError(errBegin)

	callbackInvoked := false
	err := conn.BeginTxWithRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		callbackInvoked = true

		return nil
	})
	if err == nil {
		t.Fatal("expected error from BeginTxWithRollbackOnError, got nil")
	}
	if !errors.Is(err, errBegin) {
		t.Fatalf("error must wrap the driver begin error, got: %v", err)
	}
	if callbackInvoked {
		t.Fatal("callback must not be invoked when begin fails")
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginTxWithRollbackOnError_ContextualAccessInCallback(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectCommit()

	err := conn.BeginTxWithRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		txFromCtx, ok := txStmtCtx.Value(transactionKey).(*jmoironsqlx.Tx)
		if !ok {
			t.Fatal("callback context does not hold *sqlx.Tx under transactionKey")
		}

		err := conn.MustWithTransaction(txStmtCtx, func(stmt *jmoironsqlx.Tx) error {
			if stmt != txFromCtx {
				t.Fatal("MustWithTransaction must pass the transaction stored in callback context")
			}

			return nil
		})
		if err != nil {
			t.Fatalf("MustWithTransaction returned unexpected error: %v", err)
		}

		err = conn.TryWithTransaction(txStmtCtx, func(stmt jmoironsqlx.Ext) error {
			if stmt != jmoironsqlx.Ext(txFromCtx) {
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

	assertExpectationsWereMet(t, mock)
}

// TestConnection_BeginTxWithRollbackOnError_CallerContextHandling documents the actual
// sqlx-package behavior: the caller context is NOT propagated to the driver
// (BeginReadCommittedTxRollbackOnError uses Dbx.Beginx with context.Background),
// so even a canceled caller context does not fail the call.
func TestConnection_BeginTxWithRollbackOnError_CallerContextHandling(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectCommit()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := conn.BeginTxWithRollbackOnError(ctx, func(txStmtCtx context.Context) error {
		return nil
	})
	if err != nil {
		t.Fatalf("sqlx implementation ignores the caller context, expected nil error, got: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

// TestConnection_BeginTxWithRollbackOnError_BeginIsolationLevel documents the actual
// sqlx-package behavior: the transaction is started via Beginx() without explicit
// isolation options, i.e. the driver default isolation level is used.
func TestConnection_BeginTxWithRollbackOnError_BeginIsolationLevel(t *testing.T) {
	conn, state := newRecordingDriverConnection(t)

	err := conn.BeginTxWithRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return nil
	})
	if err != nil {
		t.Fatalf("BeginTxWithRollbackOnError returned unexpected error: %v", err)
	}

	opts := state.recordedBeginOpts()
	if len(opts) != 1 {
		t.Fatalf("expected exactly one begin call, got: %d", len(opts))
	}
	if opts[0] != (driver.TxOptions{}) {
		t.Fatalf("expected zero driver.TxOptions (driver default isolation), got: %+v", opts[0])
	}
	if state.recordedCommits() != 1 || state.recordedRollbacks() != 0 {
		t.Fatalf("expected 1 commit and 0 rollbacks, got commits=%d rollbacks=%d",
			state.recordedCommits(), state.recordedRollbacks())
	}
}

func TestConnection_BeginReadCommittedTxRollbackOnError_CommitsOnCallbackSuccess(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectCommit()

	err := conn.BeginReadCommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return nil
	})
	if err != nil {
		t.Fatalf("BeginReadCommittedTxRollbackOnError returned unexpected error: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginReadCommittedTxRollbackOnError_RollsBackOnCallbackError(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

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

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginReadCommittedTxRollbackOnError_RollbackErrorPrevails(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback().WillReturnError(errSentinelRollback)

	errCallback := errors.New("callback failed")
	err := conn.BeginReadCommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return errCallback
	})
	if err == nil {
		t.Fatal("expected error from BeginReadCommittedTxRollbackOnError, got nil")
	}
	if !errors.Is(err, errSentinelRollback) {
		t.Fatalf("rollback error must prevail over callback error, got: %v", err)
	}
	if errors.Is(err, errCallback) {
		t.Fatalf("callback error must be discarded when rollback fails, got: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginReadCommittedTxRollbackOnError_DoesNotInvokeCallbackOnBeginError(t *testing.T) {
	conn, mock := newTestConnection(t)

	errBegin := errors.New("begin failed")
	mock.ExpectBegin().WillReturnError(errBegin)

	callbackInvoked := false
	err := conn.BeginReadCommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		callbackInvoked = true

		return nil
	})
	if err == nil {
		t.Fatal("expected error from BeginReadCommittedTxRollbackOnError, got nil")
	}
	if !errors.Is(err, errBegin) {
		t.Fatalf("error must wrap the driver begin error, got: %v", err)
	}
	if callbackInvoked {
		t.Fatal("callback must not be invoked when begin fails")
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_CommitsOnCallbackSuccess(t *testing.T) {
	conn, state := newRecordingDriverConnection(t)

	err := conn.BeginReadUncommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return nil
	})
	if err != nil {
		t.Fatalf("BeginReadUncommittedTxRollbackOnError returned unexpected error: %v", err)
	}

	opts := state.recordedBeginOpts()
	if len(opts) != 1 {
		t.Fatalf("expected exactly one begin call, got: %d", len(opts))
	}

	expected := driver.TxOptions{
		Isolation: driver.IsolationLevel(sql.LevelReadUncommitted),
		ReadOnly:  false,
	}
	if opts[0] != expected {
		t.Fatalf("expected driver.TxOptions %+v (read uncommitted), got: %+v", expected, opts[0])
	}
	if state.recordedCommits() != 1 || state.recordedRollbacks() != 0 {
		t.Fatalf("expected 1 commit and 0 rollbacks, got commits=%d rollbacks=%d",
			state.recordedCommits(), state.recordedRollbacks())
	}
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_RollsBackOnCallbackError(t *testing.T) {
	conn, state := newRecordingDriverConnection(t)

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
	if state.recordedCommits() != 0 || state.recordedRollbacks() != 1 {
		t.Fatalf("expected 0 commits and 1 rollback, got commits=%d rollbacks=%d",
			state.recordedCommits(), state.recordedRollbacks())
	}
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_RollbackErrorPrevails(t *testing.T) {
	conn, state := newRecordingDriverConnection(t)

	state.setRollbackErr(errSentinelRollback)

	errCallback := errors.New("callback failed")
	err := conn.BeginReadUncommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		return errCallback
	})
	if err == nil {
		t.Fatal("expected error from BeginReadUncommittedTxRollbackOnError, got nil")
	}
	if !errors.Is(err, errSentinelRollback) {
		t.Fatalf("rollback error must prevail over callback error, got: %v", err)
	}
	if errors.Is(err, errCallback) {
		t.Fatalf("callback error must be discarded when rollback fails, got: %v", err)
	}
	if state.recordedRollbacks() != 1 {
		t.Fatalf("expected 1 rollback attempt, got: %d", state.recordedRollbacks())
	}
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_DoesNotInvokeCallbackOnBeginError(t *testing.T) {
	conn, state := newRecordingDriverConnection(t)

	errBegin := errors.New("begin failed")
	state.setBeginErr(errBegin)

	callbackInvoked := false
	err := conn.BeginReadUncommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		callbackInvoked = true

		return nil
	})
	if err == nil {
		t.Fatal("expected error from BeginReadUncommittedTxRollbackOnError, got nil")
	}
	if !errors.Is(err, errBegin) {
		t.Fatalf("error must wrap the driver begin error, got: %v", err)
	}
	if callbackInvoked {
		t.Fatal("callback must not be invoked when begin fails")
	}
	if state.recordedCommits() != 0 || state.recordedRollbacks() != 0 {
		t.Fatal("no commit or rollback must be attempted when begin fails")
	}
}

// TestConnection_BeginReadUncommittedTxRollbackOnError_ContextualAccess documents the actual
// sqlx-package behavior: the callback context holds the *sqlx.Tx handle for BOTH isolation
// variants, so contextual helpers work inside the read uncommitted callback.
func TestConnection_BeginReadUncommittedTxRollbackOnError_ContextualAccess(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectCommit()

	err := conn.BeginReadUncommittedTxRollbackOnError(context.Background(), func(txStmtCtx context.Context) error {
		txFromCtx, ok := txStmtCtx.Value(transactionKey).(*jmoironsqlx.Tx)
		if !ok {
			t.Fatal("callback context does not hold *sqlx.Tx under transactionKey")
		}

		err := conn.MustWithTransaction(txStmtCtx, func(stmt *jmoironsqlx.Tx) error {
			if stmt != txFromCtx {
				t.Fatal("MustWithTransaction must pass the transaction stored in callback context")
			}

			return nil
		})
		if err != nil {
			t.Fatalf("MustWithTransaction returned unexpected error: %v", err)
		}

		err = conn.TryWithTransaction(txStmtCtx, func(stmt jmoironsqlx.Ext) error {
			if stmt != jmoironsqlx.Ext(txFromCtx) {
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

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginReadUncommittedTxRollbackOnError_CanceledCallerContextFails(t *testing.T) {
	conn, mock := newTestConnection(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := conn.BeginReadUncommittedTxRollbackOnError(ctx, func(txStmtCtx context.Context) error {
		t.Fatal("callback must not be invoked when caller context is canceled")

		return nil
	})
	if err == nil {
		t.Fatal("expected error from BeginReadUncommittedTxRollbackOnError with canceled context, got nil")
	}

	// no driver interaction is expected on the canceled-context path
	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginContextualTxStatement_ReturnsContextWithTx(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}
	if ctx == nil {
		t.Fatal("BeginContextualTxStatement returned nil context")
	}

	if _, ok := ctx.Value(transactionKey).(*jmoironsqlx.Tx); !ok {
		t.Fatal("returned context does not hold *sqlx.Tx under transactionKey")
	}

	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("unable to rollback contextual statement: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_BeginContextualTxStatement_ErrorOnBegin(t *testing.T) {
	conn, mock := newTestConnection(t)

	errBegin := errors.New("begin failed")
	mock.ExpectBegin().WillReturnError(errBegin)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err == nil {
		t.Fatal("expected error from BeginContextualTxStatement, got nil")
	}
	if !errors.Is(err, errBegin) {
		t.Fatalf("error must wrap the driver begin error, got: %v", err)
	}
	if ctx != nil {
		t.Fatal("BeginContextualTxStatement must return nil context on error")
	}

	assertExpectationsWereMet(t, mock)
}

// TestConnection_BeginContextualTxStatement_CallerContextHandling documents the actual
// sqlx-package behavior: the caller context is NOT propagated (Beginx uses context.Background),
// so even a canceled caller context does not fail the call.
func TestConnection_BeginContextualTxStatement_CallerContextHandling(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	stmtCtx, err := conn.BeginContextualTxStatement(ctx)
	if err != nil {
		t.Fatalf("sqlx implementation ignores the caller context, expected nil error, got: %v", err)
	}

	if err := conn.RollbackContextualTxStatement(stmtCtx); err != nil {
		t.Fatalf("unable to rollback contextual statement: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_CommitContextualTxStatement_CommitsOpenStatement(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectCommit()

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	if err := conn.CommitContextualTxStatement(ctx); err != nil {
		t.Fatalf("CommitContextualTxStatement returned unexpected error: %v", err)
	}

	assertExpectationsWereMet(t, mock)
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
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectCommit().WillReturnError(errSentinelCommit)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	err = conn.CommitContextualTxStatement(ctx)
	if err == nil {
		t.Fatal("expected error from CommitContextualTxStatement, got nil")
	}
	if !errors.Is(err, errSentinelCommit) {
		t.Fatalf("error must wrap the driver commit error, got: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

// TestConnection_CommitContextualTxStatement_DoubleCommitFails covers the unterminated
// statement contract: committing an already-committed statement must fail, and the failure
// is reported by database/sql itself (ErrTxDone), without any extra driver round-trip.
func TestConnection_CommitContextualTxStatement_DoubleCommitFails(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectCommit()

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
	if !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("expected sql.ErrTxDone, got: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_RollbackContextualTxStatement_RollsBackOpenStatement(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("RollbackContextualTxStatement returned unexpected error: %v", err)
	}

	assertExpectationsWereMet(t, mock)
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
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback().WillReturnError(errSentinelRollback)

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	err = conn.RollbackContextualTxStatement(ctx)
	if err == nil {
		t.Fatal("expected error from RollbackContextualTxStatement, got nil")
	}
	if !errors.Is(err, errSentinelRollback) {
		t.Fatalf("error must wrap the driver rollback error, got: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_RollbackContextualTxStatement_DoubleRollbackFails(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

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
	if !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("expected sql.ErrTxDone, got: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

// TestConnection_ContextualTxStatement_UnclosedStatementKeepsConnectionBusy demonstrates the
// leak contract: a contextual statement that is neither committed nor rolled back keeps the
// underlying connection checked out of the pool.
func TestConnection_ContextualTxStatement_UnclosedStatementKeepsConnectionBusy(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

	if got := conn.Dbx.Stats().InUse; got != 0 {
		t.Fatalf("expected 0 busy connections before begin, got: %d", got)
	}

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	if got := conn.Dbx.Stats().InUse; got != 1 {
		t.Fatalf("unclosed contextual statement must keep 1 connection busy, got: %d", got)
	}

	if err := conn.RollbackContextualTxStatement(ctx); err != nil {
		t.Fatalf("unable to close leaked statement: %v", err)
	}

	if got := conn.Dbx.Stats().InUse; got != 0 {
		t.Fatalf("expected 0 busy connections after rollback, got: %d", got)
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_TryWithTransaction_UsesPoolOutsideTransaction(t *testing.T) {
	conn, mock := newTestConnection(t)

	err := conn.TryWithTransaction(context.Background(), func(stmt jmoironsqlx.Ext) error {
		if stmt != jmoironsqlx.Ext(conn.Dbx) {
			t.Fatal("TryWithTransaction must use the pool outside a transaction")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("TryWithTransaction returned unexpected error: %v", err)
	}

	assertExpectationsWereMet(t, mock)
}

func TestConnection_TryWithTransaction_UsesTxInsideTransaction(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	err = conn.TryWithTransaction(ctx, func(stmt jmoironsqlx.Ext) error {
		txFromCtx, ok := ctx.Value(transactionKey).(*jmoironsqlx.Tx)
		if !ok {
			t.Fatal("context does not hold *sqlx.Tx under transactionKey")
		}
		if stmt != jmoironsqlx.Ext(txFromCtx) {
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

	assertExpectationsWereMet(t, mock)
}

func TestConnection_TryWithTransaction_PropagatesCallbackErrorUnwrapped(t *testing.T) {
	conn, _ := newTestConnection(t)

	errCallback := errors.New("callback failed")
	err := conn.TryWithTransaction(context.Background(), func(stmt jmoironsqlx.Ext) error {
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

	err := conn.MustWithTransaction(context.Background(), func(stmt *jmoironsqlx.Tx) error {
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

	err := conn.MustWithTransaction(ctx, func(stmt *jmoironsqlx.Tx) error {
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
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	err = conn.MustWithTransaction(ctx, func(stmt *jmoironsqlx.Tx) error {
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

	assertExpectationsWereMet(t, mock)
}

func TestConnection_MustWithTransaction_PropagatesCallbackErrorUnwrapped(t *testing.T) {
	conn, mock := newTestConnection(t)

	mock.ExpectBegin()
	mock.ExpectRollback()

	ctx, err := conn.BeginContextualTxStatement(context.Background())
	if err != nil {
		t.Fatalf("BeginContextualTxStatement returned unexpected error: %v", err)
	}

	errCallback := errors.New("callback failed")
	err = conn.MustWithTransaction(ctx, func(stmt *jmoironsqlx.Tx) error {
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

	assertExpectationsWereMet(t, mock)
}

//nolint:gochecknoglobals // package-level error sentinels shared by test scenarios
var (
	errSentinelCommit   = errors.New("driver commit failed")
	errSentinelRollback = errors.New("driver rollback failed")
)
