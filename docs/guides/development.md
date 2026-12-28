# Developing dsqlsea

## Building

For local development, install `dsql` under an alias. We suggest `dsql-dev`.

```
go build -o ~/go/bin/dsql-dev ./cmd/dsql
```

Install `sqlc-gen-json` to avoid test failure.

```
go build -o ~/go/bin/sqlc-gen-json ./cmd/sqlc-gen-json
```

## Running Tests

```
go test ./...
```

To run the tests in the examples folder, use the `examples` tag.

```
go test --tags=examples ./...
```

These tests require locally-running database instances. Run these databases
using [Docker Compose](https://docs.docker.com/compose/).

```
docker compose up -d
```

The tests use the following environment variables to connect to the
database

### For PostgreSQL

```
Variable     Default Value
-------------------------
PG_HOST      127.0.0.1
PG_PORT      5432
PG_USER      postgres
PG_PASSWORD  mysecretpassword
PG_DATABASE  dinotest
```

### For MySQL

```
Variable     Default Value
-------------------------
MYSQL_HOST      127.0.0.1
MYSQL_PORT      3306
MYSQL_USER      root
MYSQL_ROOT_PASSWORD  mysecretpassword
MYSQL_DATABASE  dinotest
```

## Releasing

Each merge to `main` updates a draft on the
[Releases page](https://github.com/theoriginalstove/dsqlsea/releases) with the
merged pull request and the next version. To release, review the draft and
publish it. Publishing creates the tag, and the `release` workflow checks that
the published version installs correctly.

The next version comes from pull request titles:

| Title | Bump |
| --- | --- |
| `feat: ...` | minor |
| `feat!: ...` or any other type with `!` | minor until v1.0.0 |
| `fix: ...` and all other types | patch |

There is no version number to update in the source. `dsql version` and the
header in generated files report the git tag, or a pseudo-version such as
`v0.3.1-0.20261227233022-139f40d0091d` when built from an untagged commit.
