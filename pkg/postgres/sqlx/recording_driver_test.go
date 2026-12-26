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
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	jmoironsqlx "github.com/jmoiron/sqlx"
)

// recordingDriverState accumulates the driver-level observations made by a
// single test: every driver.TxOptions passed to BeginTx, plus Commit and
// Rollback invocation counters. It exists to verify the isolation-level
// contract of the BeginRead*TxRollbackOnError helpers, which go-sqlmock
// cannot observe (sqlmock v1 neither matches nor exposes Begin options).
type recordingDriverState struct {
	mu sync.Mutex

	beginOpts   []driver.TxOptions
	commits     int
	rollbacks   int
	beginErr    error
	commitErr   error
	rollbackErr error
}

func (s *recordingDriverState) recordBegin(opts driver.TxOptions) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.beginOpts = append(s.beginOpts, opts)

	return s.beginErr
}

func (s *recordingDriverState) setBeginErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.beginErr = err
}

func (s *recordingDriverState) setRollbackErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.rollbackErr = err
}

func (s *recordingDriverState) recordCommit() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.commits++

	return s.commitErr
}

func (s *recordingDriverState) recordRollback() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.rollbacks++

	return s.rollbackErr
}

func (s *recordingDriverState) recordedBeginOpts() []driver.TxOptions {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := make([]driver.TxOptions, len(s.beginOpts))
	copy(result, s.beginOpts)

	return result
}

func (s *recordingDriverState) recordedCommits() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.commits
}

func (s *recordingDriverState) recordedRollbacks() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.rollbacks
}

// recordingDriverRegistry is the process-wide database/sql driver. The DSN
// is used as a key to isolate per-test state, because driver registration
// is process-wide by design.
type recordingDriverRegistry struct {
	mu     sync.Mutex
	states map[string]*recordingDriverState
}

func (r *recordingDriverRegistry) Open(name string) (driver.Conn, error) {
	r.mu.Lock()
	state, ok := r.states[name]
	r.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("unknown recording driver dsn: %s", name)
	}

	return &recordingConn{state: state}, nil
}

type recordingConn struct {
	state *recordingDriverState
}

func (c *recordingConn) Prepare(_ string) (driver.Stmt, error) {
	return nil, errors.New("recording driver does not support prepared statements")
}

func (c *recordingConn) Close() error {
	return nil
}

func (c *recordingConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *recordingConn) BeginTx(_ context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := c.state.recordBegin(opts); err != nil {
		return nil, err
	}

	return &recordingTx{state: c.state}, nil
}

type recordingTx struct {
	state *recordingDriverState
}

func (t *recordingTx) Commit() error {
	return t.state.recordCommit()
}

func (t *recordingTx) Rollback() error {
	return t.state.recordRollback()
}

const recordingDriverName = "lib_postgres_tx_recording_test"

//nolint:gochecknoglobals // database/sql driver registration is process-wide by design, mirrors go-sqlmock approach
var (
	registerRecordingDriver    = sync.OnceFunc(func() { sql.Register(recordingDriverName, recordingRegistry) })
	recordingRegistry          = &recordingDriverRegistry{states: map[string]*recordingDriverState{}}
	recordingDriverDSNSequence atomic.Uint64
)

// newRecordingDriverConnection registers a fresh isolated driver state and
// returns a Connection backed by it, so that each test observes only its own
// Begin/Commit/Rollback calls.
func newRecordingDriverConnection(t *testing.T) (*Connection, *recordingDriverState) {
	t.Helper()

	registerRecordingDriver()

	dsn := fmt.Sprintf("recording-%d", recordingDriverDSNSequence.Add(1))
	state := &recordingDriverState{}

	recordingRegistry.mu.Lock()
	recordingRegistry.states[dsn] = state
	recordingRegistry.mu.Unlock()

	t.Cleanup(func() {
		recordingRegistry.mu.Lock()
		delete(recordingRegistry.states, dsn)
		recordingRegistry.mu.Unlock()
	})

	db, err := sql.Open(recordingDriverName, dsn)
	if err != nil {
		t.Fatalf("unable to open recording driver db: %v", err)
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

	return conn, state
}
