# bc-wallet-common-lib-postgres

## Description 

Library for manage postgresql config and connection.

Library contains:
* common postgresql config struct
* connection manager
* small function-helpers for work with transaction statement

## Package layout

Driver-specific implementations live in packages named after the driver
they are built on, under the `pkg/postgres/` subtree:

* `pkg/postgres/sqlx` — implementation based on `github.com/jmoiron/sqlx` and `github.com/lib/pq`.

The import path of the sqlx-based package is:

```
github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres/sqlx
```

When adding a new driver-specific implementation (for example, `pgx`),
place it in a package named after that driver (`pkg/postgres/pgx`, and so on).

### Migration for existing consumers

The sqlx-based implementation was moved from `pkg/postgres` to `pkg/postgres/sqlx`.
The API signatures and behavior are unchanged — migration is a matter of replacing
the import path:

```go
import (
	// before
	// commonPostgres "github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres"

	// after
	commonPostgres "github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres/sqlx"
)
```

## Usage example

Examples of create connection and write database communication code

### Config and connection
```go
package main

import (
	commonEnvConfig "github.com/crypto-bundle/bc-wallet-common-lib-configs/pkg/envconfig"
    commonPostgres "github.com/crypto-bundle/bc-wallet-common-lib-postgres/pkg/postgres/sqlx"
	commonVault "github.com/crypto-bundle/bc-wallet-common-lib-vault/pkg/vault"
	commonVaultTokenClient "github.com/crypto-bundle/bc-wallet-common-lib-vault/pkg/vault/client/token"
)

type VaultWrappedConfig struct {
	*commonVault.BaseConfig
	*commonVaultTokenClient.AuthConfig
}

func main() {
	// vault prepare 
	vaultSrv, err := commonVault.NewService(ctx, vaultCfg, vaultClientSrv)
	if err != nil {
		panic(err)
	}

	_, err = vaultSrv.Login(ctx)
	if err != nil {
		panic(err)
	}

	pgConfig := commonPostgres.PostgresConfig{}
	pgCfgPreparerSrv := commonEnvConfig.NewConfigManager()
	err = pgCfgPreparerSrv.PrepareTo(pgConfig).With(vaultSrv).Do(ctx)
	if err != nil {
		panic(err)
	}

	pgConn := commonPostgres.NewConnection(loggerSvc, errFormatterSvc, pgConfig, loggerHelperSvc)
	_, err = pgConn.Connect()
	if err != nil {
		panic(err)
	}
}


```

## Contributors

* Author and maintainer - [@gudron (Alex V Kotelnikov)](https://github.com/gudron)

## Licence

* **bc-wallet-common-lib-postgres** is licensed under the [MIT NON-AI](./LICENSE) License.