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
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func formatPostgresDSN(params *connectionParams) string {
	return fmt.Sprintf("host=%s port=%d user=%s "+
		"password=%s dbname=%s sslmode=%s",
		params.host, params.port, params.user, params.password, params.database, params.sslMode)
}

type connectionParams struct {
	host     string
	user     string
	password string
	sslMode  string

	database string

	retryTimeOut time.Duration
	port         uint16
	retryCount   uint8
	maxOpenConn  uint8
	maxIdleConn  uint8

	debug bool
}

// Connection struct to store and manipulate postgres database connection...
type Connection struct {
	l  *slog.Logger
	e  errorFormatterService
	lh loggerHelperService

	Pool *pgxpool.Pool

	params *connectionParams
}

func (c *Connection) IsHealed(ctx context.Context) bool {
	err := c.Pool.Ping(ctx)
	if err != nil {
		return false
	}

	err = c.checkConnectionByQuery(ctx, c.Pool)

	return err == nil
}

func (c *Connection) checkConnectionByQuery(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT 1")
	if err != nil {
		return c.e.ErrorOnly(err)
	}

	defer func() {
		rows.Close()
	}()

	err = rows.Err()
	if err != nil {
		return c.e.ErrorOnly(err)
	}

	return nil
}

func (c *Connection) Close() error {
	c.Pool.Close()

	return nil
}

// Connect to postgres database...
func (c *Connection) Connect() (*Connection, error) {
	retryDecValue := uint8(1)
	retryCount := c.params.retryCount

	if retryCount == 0 {
		retryDecValue = 0
		retryCount = 1
	}

	try := 0

	var err error

	for i := retryCount; i != 0; i -= retryDecValue {
		pool, loopErr := c.tryConnect()
		if loopErr != nil {
			c.l.Error("unable to connect to database", c.lh.ErrorAttr(loopErr),
				slog.Int(ConnectionRetryCountTag, try))

			err = loopErr

			time.Sleep(c.params.retryTimeOut)

			continue
		}

		c.Pool = pool

		return c, nil
	}

	if err != nil {
		return nil, c.e.ErrorOnly(err)
	}

	return c, nil
}

func (c *Connection) tryConnect() (*pgxpool.Pool, error) {
	ctx := context.Background()

	poolConfig, err := pgxpool.ParseConfig(formatPostgresDSN(c.params))
	if err != nil {
		return nil, c.e.ErrorOnly(err)
	}

	poolConfig.MaxConns = int32(c.params.maxOpenConn)
	poolConfig.MinConns = int32(c.params.maxIdleConn)

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, c.e.ErrorOnly(err)
	}

	err = pool.Ping(ctx)
	if err != nil {
		return nil, c.e.ErrorOnly(err)
	}

	err = c.checkConnectionByQuery(ctx, pool)
	if err != nil {
		return nil, err
	}

	return pool, nil
}

// NewConnection creates a connection manager to postgres database.
// The loggerHelperService is a required dependency and must not be nil:
// it is stored directly and used for error attribute formatting during logging.
func NewConnection(logFactorySvc loggerService,
	errFormatterSvc errorFormatterService,
	cfgSvc DBConfigService,
	loggerHelper loggerHelperService,
) *Connection {
	conn := &Connection{
		e:  errFormatterSvc,
		l:  logFactorySvc.NewSlogNamedLoggerEntry("lib-postgres"),
		lh: loggerHelper,
		params: &connectionParams{
			host:     cfgSvc.GetDBHost(),
			port:     cfgSvc.GetDBPort(),
			user:     cfgSvc.GetDBUser(),
			password: cfgSvc.GetDBPassword(),
			database: cfgSvc.GetDBName(),

			retryCount:   cfgSvc.GetDBRetryCount(),
			retryTimeOut: time.Duration(cfgSvc.GetDBConnectTimeOut()) * time.Millisecond,

			maxOpenConn: cfgSvc.GetDBMaxOpenConns(),
			maxIdleConn: cfgSvc.GetDBMaxIdleConns(),

			debug: cfgSvc.IsDebug(),

			sslMode: cfgSvc.GetDBTLSMode(),
		},
		Pool: nil,
	}

	return conn
}
