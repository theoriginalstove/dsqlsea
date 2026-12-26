// Package sqliteext registers the SQLite extensions that dsql relies on.
package sqliteext

import (
	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

func init() {
	// AutoExtension is process-wide and appends on every call, so it must be
	// called exactly once. Keeping it in this package's init guarantees that
	// no matter how many packages import it.
	sqlite3.AutoExtension(fts5.Register)
}
