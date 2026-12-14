package filters

import (
	"encoding/json"
	"fmt"

	"datahumper/drivers_go/driverlib"
	"github.com/ncruces/go-sqlite3"
)

// sqliteIndexView is the [info] of one index, from PRAGMA index_list.
type sqliteIndexView struct {
	Name    string `json:"name"`
	Table   string `json:"table"`
	Unique  bool   `json:"unique"`
	Origin  string `json:"origin"`
	Partial bool   `json:"partial"`
}

// sqliteIndexColumnView is one row of PRAGMA index_xinfo.
type sqliteIndexColumnView struct {
	Position    int64   `json:"position"`
	TableColumn int64   `json:"table_column"`
	Name        *string `json:"name"`
	Descending  bool    `json:"descending"`
	Collation   string  `json:"collation"`
	Key         bool    `json:"key"`
}

// appendSQLiteIndexes adds an [indexes] bundle; each index holds its schema,
// info and indexed columns. An empty table name selects every index.
func appendSQLiteIndexes(resources []driverlib.Resource, children map[string][]byte, db *sqlite3.Conn, catalog []sqliteCatalogEntry, table string) ([]driverlib.Resource, error) {
	var entries []driverlib.ByteEntry
	for _, index := range sqliteCatalogOf(catalog, "index", table) {
		data, err := sqliteIndex(db, index)
		switch {
		case err != nil:
			return nil, err
		default:
			entries = append(entries, driverlib.ByteEntry{Name: index.Name, Kind: "bundle", Data: data})
		}
	}
	return appendSQLiteBundle(resources, children, "[indexes]", entries)
}

func sqliteIndex(db *sqlite3.Conn, index sqliteCatalogEntry) ([]byte, error) {
	info := sqliteIndexView{Name: index.Name, Table: index.Table}
	err := sqliteEach(db, `SELECT "unique", origin, partial FROM pragma_index_list(?1) WHERE name = ?2`, []string{index.Table, index.Name}, func(statement *sqlite3.Stmt) error {
		info.Unique, info.Origin, info.Partial = statement.ColumnBool(0), sqliteIndexOrigin(statement.ColumnText(1)), statement.ColumnBool(2)
		return nil
	})
	switch {
	case err != nil:
		return nil, err
	default:
	}
	columns := []sqliteIndexColumnView{}
	err = sqliteEach(db, "SELECT seqno, cid, name, \"desc\", coll, \"key\" FROM pragma_index_xinfo(?1)", []string{index.Name}, func(statement *sqlite3.Stmt) error {
		columns = append(columns, sqliteIndexColumnView{Position: statement.ColumnInt64(0), TableColumn: statement.ColumnInt64(1), Name: sqliteNullableText(statement, 2), Descending: statement.ColumnBool(3), Collation: statement.ColumnText(4), Key: statement.ColumnBool(5)})
		return nil
	})
	switch {
	case err != nil:
		return nil, err
	default:
	}
	var entries []driverlib.ByteEntry
	switch {
	case index.SQL != nil:
		entries = append(entries, driverlib.ByteEntry{Name: "[schema]", Kind: "text", Data: []byte(*index.SQL + ";\n")})
	default:
	}
	entries = append(entries, driverlib.ByteEntry{Name: "[info]", Kind: "json", Data: sqliteJSON(json.MarshalIndent(info, "", "  "))})
	entries = append(entries, driverlib.ByteEntry{Name: "[columns]", Kind: "json", Data: sqliteJSON(json.MarshalIndent(columns, "", "  "))})
	return encodeBundle(entries)
}

func sqliteIndexOrigin(code string) string {
	switch code {
	case "c":
		return "CREATE INDEX statement"
	case "u":
		return "UNIQUE constraint"
	case "pk":
		return "PRIMARY KEY constraint"
	default:
		return fmt.Sprintf("unknown origin %q", code)
	}
}

// appendSQLiteTriggers adds a [triggers] bundle of trigger statements. An
// empty table name selects every trigger.
func appendSQLiteTriggers(resources []driverlib.Resource, children map[string][]byte, catalog []sqliteCatalogEntry, table string) []driverlib.Resource {
	var entries []driverlib.ByteEntry
	for _, trigger := range sqliteCatalogOf(catalog, "trigger", table) {
		statement := ""
		switch {
		case trigger.SQL != nil:
			statement = *trigger.SQL + ";\n"
		default:
		}
		entries = append(entries, driverlib.ByteEntry{Name: trigger.Name, Kind: "text", Data: []byte(statement)})
	}
	resources, err := appendSQLiteBundle(resources, children, "[triggers]", entries)
	switch {
	case err != nil:
		panic(fmt.Sprintf("cannot encode %d SQLite triggers: %v", len(entries), err))
	default:
		return resources
	}
}

func appendSQLiteBundle(resources []driverlib.Resource, children map[string][]byte, name string, entries []driverlib.ByteEntry) ([]driverlib.Resource, error) {
	switch {
	case len(entries) == 0:
		return resources, nil
	default:
	}
	data, err := encodeBundle(entries)
	switch {
	case err != nil:
		return nil, err
	default:
		return appendChild(resources, children, name, "bundle", data), nil
	}
}
