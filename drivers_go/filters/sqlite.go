package filters

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"datahumper/drivers_go/driverlib"
	"github.com/ncruces/go-sqlite3"
	_ "github.com/ncruces/go-sqlite3/embed"
	"github.com/ncruces/go-sqlite3/ext/serdes"
)

// listSQLite shows a database as its metadata, complete schema, the
// sqlite_schema catalog, and groups of tables, views, indexes and triggers.
func listSQLite(raw []byte) ([]driverlib.Resource, map[string][]byte, error) {
	db, err := openSQLite(raw)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	defer db.Close()
	catalog, err := sqliteCatalog(db)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	metadata, err := sqliteDatabaseMetadata(db, raw, catalog)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	children := map[string][]byte{}
	resources := appendChild(nil, children, "[database]", "json", metadata)
	resources = appendSQLiteSchema(resources, children, catalog)
	resources = appendSQLiteGroups(resources, children, catalog, raw)
	resources, err = appendSQLiteIndexes(resources, children, db, catalog, "")
	switch {
	case err != nil:
		return nil, nil, err
	default:
		return appendSQLiteTriggers(resources, children, catalog, ""), children, nil
	}
}

// openSQLite restores a snapshot into an isolated, query-only memory database.
func openSQLite(raw []byte) (*sqlite3.Conn, error) {
	switch {
	case !bytes.HasPrefix(raw, []byte("SQLite format 3\x00")):
		return nil, fmt.Errorf("cannot browse SQLite: expected a SQLite 3 database header")
	default:
	}
	db, err := sqlite3.Open(":memory:")
	switch {
	case err != nil:
		return nil, fmt.Errorf("cannot create isolated SQLite reader: %v", err)
	default:
	}
	switch err := serdes.Deserialize(db, "main", raw); {
	case err != nil:
		db.Close()
		return nil, fmt.Errorf("cannot read SQLite snapshot (a complete standalone database is required): %v", err)
	default:
	}
	switch _, err := db.Config(sqlite3.DBCONFIG_DEFENSIVE, true); {
	case err != nil:
		db.Close()
		return nil, fmt.Errorf("cannot enable defensive SQLite browsing: %v", err)
	default:
	}
	switch err := db.Exec("PRAGMA trusted_schema=OFF; PRAGMA query_only=ON; PRAGMA temp_store=MEMORY;"); {
	case err != nil:
		db.Close()
		return nil, fmt.Errorf("cannot enforce read-only SQLite browsing: %v", err)
	default:
		return db, nil
	}
}

// sqliteCell converts one result column to exact bytes and a routing kind.
func sqliteCell(statement *sqlite3.Stmt, column int) (driverlib.ByteEntry, error) {
	kind := "json"
	var data []byte
	switch statement.ColumnType(column) {
	case sqlite3.NULL:
		data = []byte("null")
	case sqlite3.INTEGER:
		data = []byte(strconv.FormatInt(statement.ColumnInt64(column), 10))
	case sqlite3.FLOAT:
		data = []byte(strconv.FormatFloat(statement.ColumnFloat(column), 'g', -1, 64))
		kind = "text"
	case sqlite3.TEXT:
		data = bytes.Clone(statement.ColumnRawText(column))
		kind = sqliteTextKind(data)
	case sqlite3.BLOB:
		data = statement.ColumnBlob(column, nil)
		kind = driverlib.DetectKind(data)
	default:
		return driverlib.ByteEntry{}, fmt.Errorf("unexpected SQLite column type for %s", statement.ColumnName(column))
	}
	return driverlib.ByteEntry{Name: statement.ColumnName(column), Kind: kind, Data: data}, nil
}

// sqliteTextKind lets JSON text cells open as JSON; other text stays text.
func sqliteTextKind(data []byte) string {
	trimmed := bytes.TrimSpace(data)
	switch {
	case len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(trimmed):
		return "json"
	default:
		return "text"
	}
}

func sqliteQuote(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func encodeBundle(entries []driverlib.ByteEntry) ([]byte, error) {
	return json.Marshal(driverlib.ByteBundle{Format: "datatree-bytes-v1", Entries: entries})
}

func listBundle(raw []byte) ([]driverlib.Resource, map[string][]byte, error) {
	var bundle driverlib.ByteBundle
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&bundle)
	switch {
	case err != nil || bundle.Format != "datatree-bytes-v1":
		return nil, nil, fmt.Errorf("cannot read Datatree byte bundle: expected datatree-bytes-v1: %v", err)
	default:
	}
	var trailing json.RawMessage
	switch err := decoder.Decode(&trailing); err {
	case io.EOF:
	default:
		return nil, nil, fmt.Errorf("cannot read byte bundle: unexpected trailing data: %v", err)
	}
	var resources []driverlib.Resource
	children := map[string][]byte{}
	for _, entry := range bundle.Entries {
		valid := entry.Kind == "raw" || entry.Kind == "file" || entry.Kind == "zip"
		for _, format := range driverlib.FilterCatalog() {
			valid = valid || entry.Kind == format.Kind
		}
		switch valid {
		case false:
			return nil, nil, fmt.Errorf("cannot read byte bundle entry %q: invalid data kind %q", entry.Name, entry.Kind)
		default:
			resources = appendChild(resources, children, entry.Name, entry.Kind, entry.Data)
		}
	}
	return resources, children, nil
}

func listJSONString(raw []byte) ([]driverlib.Resource, map[string][]byte, error) {
	var value string
	switch err := json.Unmarshal(raw, &value); {
	case err != nil:
		return nil, nil, fmt.Errorf("cannot decode JSON string: %v", err)
	default:
		return single("[decoded string]", driverlib.DetectKind([]byte(value)), []byte(value))
	}
}
