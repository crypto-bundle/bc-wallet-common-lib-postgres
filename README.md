# bc-wallet-common-lib-postgres

## Description

Library for managing PostgreSQL config and connection.

Library contains:

* common PostgreSQL config struct (`PostgresConfig`)
* connection manager (`Connection`) with connect-retry and health-check helpers
* small function-helpers for work with transaction statements

## Package layout

Driver-specific implementations live in packages named after the driver
they are built on, under the `pkg/postgres/` subtree:

* `pkg/postgres/sqlx` — implementation based on `github.com/jmoiron/sqlx`
  with the `github.com/lib/pq` driver. This is the original, backward-compatible
  implementation; it was moved from `pkg/postgres` without API or behavior changes.
* `pkg/postgres/pgx` — implementation based on `github.com/jackc/pgx/v5`,
  semantically identical to the sqlx one.

Import paths:

```
github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres/sqlx
github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres/pgx
```

When adding a new driver-specific implementation, place it in a package
named after that driver (`pkg/postgres/pgx`, and so on).

## Transaction helpers

Both packages expose the same set of nine transaction helper functions
with identical semantics (verified by mirrored unit-test suites run against
an identical scenario set):

| Function | Description |
| --- | --- |
| `BeginTx()` | Opens a new transaction and returns it to the caller. |
| `BeginTxWithRollbackOnError(ctx, callback)` | Runs the callback inside a read-committed transaction; rolls back automatically when the callback returns an error. |
| `BeginReadCommittedTxRollbackOnError(ctx, callback)` | Same as above with an explicit read-committed isolation level. |
| `BeginReadUncommittedTxRollbackOnError(ctx, callback)` | Runs the callback inside a read-uncommitted transaction; rolls back automatically on error. |
| `BeginContextualTxStatement(ctx)` | Opens a transaction and stores it in the returned context. |
| `CommitContextualTxStatement(ctx)` | Commits the transaction stored in the context. |
| `RollbackContextualTxStatement(ctx)` | Rolls back the transaction stored in the context. |
| `TryWithTransaction(ctx, func(stmt) error)` | Executes the callback with a statement executor — the transaction from the context when present, otherwise the raw connection/pool. |
| `MustWithTransaction(ctx, func(tx) error)` | Executes the callback strictly with the transaction from the context; fails when the context carries no transaction. |

## Choosing a driver

The semantics of both packages are identical — the mirrored test suites prove
that both implementations behave the same way on the same scenarios. The
difference is only in the signature types and in the underlying driver:

| | `sqlx` | `pgx` |
| --- | --- | --- |
| Connection handle | `Dbx *sqlx.DB` | `Pool *pgxpool.Pool` |
| Statement executor (`TryWithTransaction`) | `sqlx.Ext` | `Querier` (implemented by `*pgxpool.Pool` and `pgx.Tx`) |
| Transaction type (`MustWithTransaction`) | `*sqlx.Tx` | `pgx.Tx` |
| Underlying driver | `github.com/jmoiron/sqlx` + `github.com/lib/pq` | `github.com/jackc/pgx/v5` |

Rules of thumb:

* **Existing consumers** — stay on `pkg/postgres/sqlx`. Migration is an
  import-path replacement only, no code changes are required (see below).
* **New consumers** — start with `pkg/postgres/pgx`. It is built on the
  modern, actively maintained pgx v5 driver.
* Switching between the packages later does not require rewriting business
  logic: helper semantics are the same, only the statement-executor types in
  signatures differ.

## Migration

### For existing consumers (sqlx)

The sqlx-based implementation was moved from `pkg/postgres` to
`pkg/postgres/sqlx`. API signatures and behavior are unchanged — migration
is a matter of replacing the import path:

```go
import (
	// before
	// commonPostgres "github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres"

	// after
	commonPostgres "github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres/sqlx"
)
```

No other code changes are needed. The old `pkg/postgres` package was removed
without compatibility aliases.

Note: since v0.0.13 `NewConnection` requires a logger helper service as the
last constructor parameter (breaking change). Pass a non-nil implementation
(for example from `bc-wallet-common-lib-logger`) — both driver packages share
this constructor dependency.

### For new consumers (pgx)

New code should import the pgx-based package directly:

```go
import (
	commonPostgres "github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres/pgx"
)
```

The config struct (`PostgresConfig`), the `NewConnection` constructor
signature and all nine transaction helpers are the same as in the sqlx
package — only the statement-executor types differ (see the comparison table
above).

## Usage examples

### Config and connection (sqlx)

```go
package main

import (
	"github.com/crypto-bundle/bc-wallet-common-lib-errors/pkg/errformatter"
	"github.com/crypto-bundle/bc-wallet-common-lib-logger/pkg/logger"
	commonPostgres "github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres/sqlx"
)

func main() {
	pgConfig := &commonPostgres.PostgresConfig{
		DBHost:     "127.0.0.1",
		DBPort:     5432,
		DBName:     "app_db",
		DBUsername: "app_user",
		DBPassword: "app_password",
		DBSSLMode:  "prefer",
	}

	pgConn := commonPostgres.NewConnection(loggerSvc,
		errformatter.NewScopedErrorFormatter("lib-postgres"),
		pgConfig,
		loggerHelperSvc)
	_, err := pgConn.Connect()
	if err != nil {
		panic(err)
	}
}
```

`loggerSvc` is a logger builder service (for example from
`bc-wallet-common-lib-logger`), `errformatter.NewScopedErrorFormatter` comes
from `bc-wallet-common-lib-errors`. The config is usually prepared by
`bc-wallet-common-lib-configs` from environment variables or Vault secrets —
any value implementing `DBConfigService` works.

`loggerHelperSvc` is a logger helper service and a **required** constructor
dependency in both packages (for example from `bc-wallet-common-lib-logger`):
it formats error attributes in log records and must not be nil.
`NewConnection` accepts it as the last parameter.

### Config and connection (pgx)

```go
package main

import (
	"github.com/crypto-bundle/bc-wallet-common-lib-errors/pkg/errformatter"
	"github.com/crypto-bundle/bc-wallet-common-lib-logger/pkg/logger"
	commonPostgres "github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres/pgx"
)

func main() {
	pgConfig := &commonPostgres.PostgresConfig{
		DBHost:     "127.0.0.1",
		DBPort:     5432,
		DBName:     "app_db",
		DBUsername: "app_user",
		DBPassword: "app_password",
		DBSSLMode:  "prefer",
	}

	pgConn := commonPostgres.NewConnection(loggerSvc,
		errformatter.NewScopedErrorFormatter("lib-postgres"),
		pgConfig,
		loggerHelperSvc)
	_, err := pgConn.Connect()
	if err != nil {
		panic(err)
	}
}
```

### TryWithTransaction (sqlx)

`TryWithTransaction` reuses the transaction from the context when the code
runs inside a transactional callback, otherwise it falls back to the
connection:

```go
err := pgConn.TryWithTransaction(ctx, func(stmt sqlx.Ext) error {
	row := stmt.QueryRowx(`SELECT "uuid" FROM "wallets" WHERE "uuid" = $1`, walletUUID)

	var uuid string
	err := row.Scan(&uuid)
	if err != nil {
		return err
	}

	return nil
})
if err != nil {
	return err
}
```

### TryWithTransaction (pgx)

The pgx version passes a `Querier` — the pool or the in-context transaction:

```go
err := pgConn.TryWithTransaction(ctx, func(stmt commonPostgres.Querier) error {
	row := stmt.QueryRow(ctx, `SELECT "uuid" FROM "wallets" WHERE "uuid" = $1`, walletUUID)

	var uuid string
	err := row.Scan(&uuid)
	if err != nil {
		return err
	}

	return nil
})
if err != nil {
	return err
}
```

### Transaction with automatic rollback (both packages)

```go
err := pgConn.BeginTxWithRollbackOnError(ctx, func(txStmtCtx context.Context) error {
	// runs inside a read-committed transaction;
	// any returned error rolls the transaction back
	err := updateWalletStmt(txStmtCtx, walletUUID)
	if err != nil {
		return err
	}

	return insertAuditRecordStmt(txStmtCtx, walletUUID)
})
if err != nil {
	return err
}
```

### Contextual transaction statements (both packages)

```go
txStmtCtx, err := pgConn.BeginContextualTxStatement(ctx)
if err != nil {
	return err
}

err = updateWalletStmt(txStmtCtx, walletUUID)
if err != nil {
	_ = pgConn.RollbackContextualTxStatement(txStmtCtx)

	return err
}

err = pgConn.CommitContextualTxStatement(txStmtCtx)
if err != nil {
	return err
}
```

`TryWithTransaction`/`MustWithTransaction` called with `txStmtCtx` will use
the open transaction.

## Contributors

* Author and maintainer - [@gudron (Alex V Kotelnikov)](https://github.com/gudron)

## Licence

* **bc-wallet-common-lib-postgres** is licensed under the [MIT NON-AI](./LICENSE) License.
