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
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// This file contains a minimal in-memory PostgreSQL wire-protocol v3 server.
//
// pgxmock (github.com/pashagolub/pgxmock) cannot be used here because
// Connection.Pool is the concrete type *pgxpool.Pool, while pgxmock only
// provides interface-based fakes. A real *pgxpool.Pool is therefore created
// over net.Pipe, and this fake server answers the connection startup sequence
// and the simple-protocol queries ("begin", "commit", "rollback") that the
// transaction API issues. All queries without arguments are always executed
// by pgx through the simple protocol, so no extended-protocol emulation is
// required; any extended-protocol message is recorded as a protocol violation
// to fail the test loudly.

// fakeQueryExpectation is a single ordered server-side expectation for a
// simple-protocol query.
type fakeQueryExpectation struct {
	pattern   *regexp.Regexp
	queryErr  error
	fulfilled bool
}

// fakePgxServer is an in-memory PostgreSQL protocol server with
// sqlmock-style ordered expectations.
type fakePgxServer struct {
	mu         sync.Mutex
	expects    []*fakeQueryExpectation
	queries    []string
	violations []string
}

func newFakePgxServer() *fakePgxServer {
	return &fakePgxServer{}
}

// ExpectQuery registers an expectation that the next unmatched query matches
// pattern. If queryErr is non-nil, the server responds with an ErrorResponse
// instead of CommandComplete.
func (s *fakePgxServer) ExpectQuery(pattern string, queryErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.expects = append(s.expects, &fakeQueryExpectation{
		pattern:  regexp.MustCompile(pattern),
		queryErr: queryErr,
	})
}

// Queries returns the log of all queries observed by the server.
func (s *fakePgxServer) Queries() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := make([]string, len(s.queries))
	copy(result, s.queries)

	return result
}

// AssertExpectations verifies that every registered expectation was fulfilled
// and that no protocol violations occurred.
func (s *fakePgxServer) AssertExpectations(t *testing.T) {
	t.Helper()

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, violation := range s.violations {
		t.Errorf("fake pgx server protocol violation: %s", violation)
	}

	for _, exp := range s.expects {
		if !exp.fulfilled {
			t.Errorf("unfulfilled query expectation: %s", exp.pattern.String())
		}
	}
}

// DialFunc returns a pgx DialFunc that pipes every dial into a fresh server
// goroutine.
func (s *fakePgxServer) DialFunc() func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(_ context.Context, _, _ string) (net.Conn, error) {
		client, server := net.Pipe()

		go s.serveConn(server)

		return client, nil
	}
}

func (s *fakePgxServer) recordViolation(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.violations = append(s.violations, fmt.Sprintf(format, args...))
}

// matchExpectation consumes the first unfulfilled expectation matching the
// query, recording a violation when nothing matches.
func (s *fakePgxServer) matchExpectation(query string) *fakeQueryExpectation {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.queries = append(s.queries, query)

	for _, exp := range s.expects {
		if exp.fulfilled || !exp.pattern.MatchString(query) {
			continue
		}

		exp.fulfilled = true

		return exp
	}

	s.violations = append(s.violations,
		fmt.Sprintf("query %q matched no expectation", query))

	return nil
}

// serveConn handles a single client connection until it is closed.
func (s *fakePgxServer) serveConn(conn net.Conn) {
	defer func() {
		_ = conn.Close()
	}()

	for {
		// phase 1: first packet of a connection has no message type byte
		payload, err := readUntypedMessage(conn)
		if err != nil {
			return
		}

		code := binary.BigEndian.Uint32(payload)
		switch code {
		case sslRequestCode, gssENCRequestCode:
			// TLS/GSS negotiation declined
			if _, err := conn.Write([]byte{'N'}); err != nil {
				return
			}

			continue
		case cancelRequestCode:
			return
		}

		// regular startup message: protocol version + parameters
		if err := s.writeStartupOK(conn); err != nil {
			return
		}

		break
	}

	txStatus := byte('I')

	for {
		msgType, payload, err := readTypedMessage(conn)
		if err != nil {
			return
		}

		switch msgType {
		case 'Q':
			query := strings.TrimRight(string(payload), "\x00")

			if strings.TrimSpace(query) == "" {
				if err := writeMessages(conn,
					errorResponse("XX000", "empty query"),
					readyForQuery('I')); err != nil {
					return
				}

				continue
			}

			exp := s.matchExpectation(query)
			if exp != nil && exp.queryErr != nil {
				if err := writeMessages(conn,
					errorResponse("XX000", exp.queryErr.Error()),
					readyForQuery('I')); err != nil {
					return
				}

				continue
			}

			txStatus = nextTxStatus(query, txStatus)
			if err := writeMessages(conn,
				commandComplete(commandTag(query)),
				readyForQuery(txStatus)); err != nil {
				return
			}

		case 'X': // terminate
			return
		case 'S': // sync
			if err := writeMessages(conn, readyForQuery(txStatus)); err != nil {
				return
			}
		case 'P': // parse
			s.recordViolation("unexpected extended-protocol Parse message")
			if err := writeMessages(conn, parseComplete()); err != nil {
				return
			}
		case 'B': // bind
			s.recordViolation("unexpected extended-protocol Bind message")
			if err := writeMessages(conn, bindComplete()); err != nil {
				return
			}
		case 'D': // describe
			s.recordViolation("unexpected extended-protocol Describe message")
			if err := writeMessages(conn, noData()); err != nil {
				return
			}
		case 'E': // execute
			s.recordViolation("unexpected extended-protocol Execute message")
			if err := writeMessages(conn, commandComplete("SELECT 0")); err != nil {
				return
			}
		case 'C': // close
			s.recordViolation("unexpected extended-protocol Close message")
			if err := writeMessages(conn, closeComplete()); err != nil {
				return
			}
		case 'H': // flush
		default:
			s.recordViolation("unexpected message type %q", string(msgType))
		}
	}
}

func (s *fakePgxServer) writeStartupOK(conn net.Conn) error {
	return writeMessages(conn,
		authenticationOK(),
		parameterStatus("server_version", "15.0"),
		parameterStatus("standard_conforming_strings", "on"),
		parameterStatus("client_encoding", "UTF8"),
		backendKeyData(),
		readyForQuery('I'))
}

const (
	sslRequestCode    = 80877103
	gssENCRequestCode = 80877104
	cancelRequestCode = 80877102
)

// nextTxStatus tracks the transaction status reported via ReadyForQuery.
func nextTxStatus(query string, current byte) byte {
	fields := strings.Fields(query)
	if len(fields) == 0 {
		return current
	}

	first := strings.ToLower(fields[0])

	switch first {
	case "begin", "start":
		return 'T'
	case "commit", "rollback", "end", "abort":
		return 'I'
	default:
		return current
	}
}

func commandTag(query string) string {
	return strings.ToUpper(strings.Fields(query)[0])
}

func readFull(conn net.Conn, buf []byte) error {
	_, err := io.ReadFull(conn, buf)

	return err
}

// readUntypedMessage reads the length-prefixed first packet of a connection
// (startup, SSLRequest, GSSENCRequest or CancelRequest).
func readUntypedMessage(conn net.Conn) ([]byte, error) {
	lenBuf := make([]byte, 4)
	if err := readFull(conn, lenBuf); err != nil {
		return nil, err
	}

	payloadLen := binary.BigEndian.Uint32(lenBuf) - 4
	if payloadLen < 4 || payloadLen > 1<<20 {
		return nil, fmt.Errorf("invalid untyped message length: %d", payloadLen)
	}

	payload := make([]byte, payloadLen)
	if err := readFull(conn, payload); err != nil {
		return nil, err
	}

	return payload, nil
}

// readTypedMessage reads a regular type-prefixed backend message.
func readTypedMessage(conn net.Conn) (byte, []byte, error) {
	header := make([]byte, 5)
	if err := readFull(conn, header); err != nil {
		return 0, nil, err
	}

	payloadLen := binary.BigEndian.Uint32(header[1:]) - 4
	if payloadLen > 1<<20 {
		return 0, nil, fmt.Errorf("invalid typed message length: %d", payloadLen)
	}

	payload := make([]byte, payloadLen)
	if err := readFull(conn, payload); err != nil {
		return 0, nil, err
	}

	return header[0], payload, nil
}

// appendMessage appends a type-prefixed message to buf.
func appendMessage(buf []byte, msgType byte, payload []byte) []byte {
	buf = append(buf, msgType)

	lenBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBuf, uint32(len(payload)+4))
	buf = append(buf, lenBuf...)

	return append(buf, payload...)
}

func writeMessages(conn net.Conn, messages ...[]byte) error {
	buf := make([]byte, 0, 256)
	for _, msg := range messages {
		// every message is a complete type-prefixed frame built by appendMessage
		buf = append(buf, msg...)
	}

	_, err := conn.Write(buf)

	return err
}

func authenticationOK() []byte {
	payload := make([]byte, 4)
	binary.BigEndian.PutUint32(payload, 0)

	return appendMessage(nil, 'R', payload)
}

func parameterStatus(name, value string) []byte {
	payload := append([]byte(name), 0)
	payload = append(payload, value...)
	payload = append(payload, 0)

	return appendMessage(nil, 'S', payload)
}

func backendKeyData() []byte {
	payload := make([]byte, 8)
	binary.BigEndian.PutUint32(payload, 12345)
	binary.BigEndian.PutUint32(payload[4:], 67890)

	return appendMessage(nil, 'K', payload)
}

func readyForQuery(txStatus byte) []byte {
	return appendMessage(nil, 'Z', []byte{txStatus})
}

func commandComplete(tag string) []byte {
	return appendMessage(nil, 'C', append([]byte(tag), 0))
}

func parseComplete() []byte {
	return appendMessage(nil, '1', nil)
}

func bindComplete() []byte {
	return appendMessage(nil, '2', nil)
}

func closeComplete() []byte {
	return appendMessage(nil, '3', nil)
}

func noData() []byte {
	return appendMessage(nil, 'n', nil)
}

// errorResponse builds a PostgreSQL ErrorResponse message with severity ERROR
// and the given SQLSTATE code.
func errorResponse(code, message string) []byte {
	payload := make([]byte, 0, 64)
	payload = append(payload, 'S')
	payload = append(payload, "ERROR"...)
	payload = append(payload, 0)
	payload = append(payload, 'V')
	payload = append(payload, "ERROR"...)
	payload = append(payload, 0)
	payload = append(payload, 'C')
	payload = append(payload, code...)
	payload = append(payload, 0)
	payload = append(payload, 'M')
	payload = append(payload, message...)
	payload = append(payload, 0)
	payload = append(payload, 0)

	return appendMessage(nil, 'E', payload)
}
