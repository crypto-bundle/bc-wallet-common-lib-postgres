# Change Log

## [v0.0.16] - 27.12.2026
### Changed
* Migrated the linting configuration to golangci-lint v2
* Aligned the linting configuration Go version with the module toolchain

## [v0.0.15] - 27.12.2026
### Changed
* Migrated the library to Go 1.27.5 (CBDL-0159)

### Security
* Updated PostgreSQL driver dependencies fixing known vulnerability issues, including a critical memory-safety flaw (CBDL-0159)
* Removed a vulnerable indirect cryptographic dependency from the dependency graph entirely (CBDL-0159)

## [v0.0.14] - 27.12.2026
### Added
* Added full documentation for the sqlx and pgx packages — driver selection guide, package naming convention and migration instructions (import-only path change for existing consumers; pgx recommended for new consumers)
  * Documented the required logger helper service constructor dependency for both packages — `NewConnection` examples, `doc.go` notes and migration guidance
* Documented driver-specific package naming convention in README — each implementation package is named after its PostgreSQL driver (e.g., sqlx, pgx)
* Added new driver package `pkg/postgres/pgx` — pgx v5 (`github.com/jackc/pgx/v5`) implementation of the transactional API, semantically identical to `pkg/postgres/sqlx`:
  * All 9 transaction helper functions (BeginTx, BeginTxWithRollbackOnError, BeginReadCommittedTxRollbackOnError, BeginReadUncommittedTxRollbackOnError, BeginContextualTxStatement, CommitContextualTxStatement, RollbackContextualTxStatement, TryWithTransaction, MustWithTransaction)
  * Connection management via `pgxpool.Pool` with the same retry/connect/heal semantics as the sqlx implementation
  * Mirror integration of logger helper service — local `loggerHelperService` interface, required `loggerHelper` parameter in `NewConnection` (last), `ErrorAttr`-based error logging in `Connect()` and rollback warning paths, `NewMockLoggerHelper` mock
  * `Querier` statement-executor interface
  * pgx-native error handling (`pgx.ErrNoRows`) and transaction isolation level options (`pgx.TxOptions`)
* Added dependency on `github.com/jackc/pgx/v5` (v5.7.4) required by the new pgx driver package
* Added mirrored unit-test suites for the sqlx and pgx transaction packages — 38 scenarios per package, proving semantic equivalence of both implementations on an identical scenario set:
  * Successful transaction commit
  * Automatic rollback when an error occurs
  * Read committed and read uncommitted isolation levels
  * Contextual statements — error contracts and detection of unclosed-statement leaks
  * Try/Must transaction helpers error paths
  * Tests are fully isolated from a real database: a go-sqlmock based recording driver for the sqlx package, and a fake PostgreSQL wire-protocol server over net.Pipe for the pgx package
* Added test-only dependency on `github.com/DATA-DOG/go-sqlmock` required by the sqlx package tests

### Changed
* Moved sqlx implementation of transaction management from `pkg/postgres` to `pkg/postgres/sqlx`. API and behaviour are unchanged — migration requires only replacement of the import path (`.../pkg/postgres` -> `.../pkg/postgres/sqlx`)
* Updated README with the new import path

### Removed
* Removed `pkg/postgres` package without compatibility aliases — it is fully replaced by `pkg/postgres/sqlx`

### Fixed
* Fixed read-uncommitted contextual transaction in the sqlx package — the transaction is now properly stored in the callback context, so contextual statement helpers work inside the callback. No API or signature changes

## [v0.0.13] - 27.12.2026
### Added
* Integrated logger helper service for error attribute formatting in log records
  * Added local `loggerHelperService` interface
  * Added required `loggerHelper` parameter to `NewConnection`
    * Breaking change: `NewConnection` signature changed, last parameter is logger helper service

## [v0.0.12] - 06.05.2025
### Changed
* Added internal error formatter service
  * Added default error formatter
  * Added flow of replacement default formatter by external from application level 

## [v0.0.11] - 07.03.2025
### Changed
* Added support of Go 1.23
* Updated License
  * Copyright - new year 2025
  * Added License banner to *.go files
  * Added License of Bitnami PostgreSQL Helm Chart
* Added support of last version of lib-errors/lib-tinyerrors
* Added linter and fixed up all linter issues

## [v0.0.10] - 03.10.2024
### Added
* Added support of lib-errors
* Added support of lib-logger
* Added linters checks, also fixed all linters issues

## [v0.0.9] - 21.06.2024
### Changed
* Removed zap.Logger dependency. Replaced by std logger
* Fixed bug in postgres DSN format in connection flow
* Added License banner to all *.go files
* Changed MIT License to MIT NON-AI License

## [v0.0.8] - 16.04.2024
### Changed
* Bump golang version 1.19 -> 1.22

## [v0.0.7] - 15.04.2024
### Changed
* Changed env variables name for supporting kubernetes naming standard:
  * DB_HOST -> POSTGRESQL_SERVICE_HOST
  * DB_PORT -> POSTGRESQL_SERVICE_PORT

## [v0.0.6] - 14.04.2024
### Added
* Added support of healthcheck flow, which required by [lib-healthcheck](https://github.com/crypto-bundle/bc-wallet-common-lib-healthcheck)

## [v0.0.5] - 09.02.2024
### Changed
* Added info about helm-chart to [CHANGELOG.md](./CHANGELOG.md) file
* Added deployment commands of helm-chart to Makefile
* Tx-statement changes
  * Added _BeginReadCommittedTxRollbackOnError_ helper function
  * Added _BeginReadUncommittedTxRollbackOnError_ helper function
* Changed content of LICENSE file
* Fixed mistake in code examples
* Changed go-namespace

## [v0.0.4] - 08.05.2023
### Added
* Added PostgreSQL helm-chart for local development. Chart cloned from [official Bitnami repository](https://github.com/bitnami/charts/tree/main/bitnami/postgresql)

## [v0.0.3] - 22.04.2023 19:48 MSK
### Changed
* Modified PostgresSQL connection config - added _secret_ golang tag.
* Some changes in [README.me](./README.md) file
  * Added contributors sections
  * Added code-examples
* Tx-statement changes
  * Helper function _BeginTxWithUnlessCommittedRollback_ renamed to _BeginTxWithRollbackOnError_

## [v0.0.2] - 06.02.2023 22:04 MSK
### Changed
* Lib-postgresl moved to another repository - https://github.com/crypto-bundle/bc-wallet-common-lib-postgres
* Added MIT license
* Transactional-statement helper-functions changes
  * Added BeginTxWithUnlessCommittedRollback helper
### Fixed
* Bug in tx-statement management - missing err return

## [v0.0.1] - 08.03.2022 00:48 MSK
### Added
* Added Postgresql connection wrapper 
* Added transactional-statement helper functions