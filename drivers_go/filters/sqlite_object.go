package filters

import (
	"encoding/json"
	"fmt"

	"datahumper/drivers_go/driverlib"
	"github.com/ncruces/go-sqlite3"
)

// sqliteObjectView is the [info] of one table or view.
type sqliteObjectView struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	Storage      string `json:"storage"`
	RootPage     int64  `json:"rootpage"`
	Columns      int    `json:"columns"`
	Rows         *int64 `json:"rows,omitempty"`
	RowsError    string `json:"rows_error,omitempty"`
	WithoutRowid bool   `json:"without_rowid"`
	Strict       bool   `json:"strict"`
	Indexes      int    `json:"indexes"`
	Triggers     int    `json:"triggers"`
}

// sqliteColumnView is one row of PRAGMA table_xinfo.
type sqliteColumnView struct {
	Position     int64   `json:"position"`
	Name         string  `json:"name"`
	DeclaredType string  `json:"declared_type"`
	NotNull      bool    `json:"not_null"`
	Default      *string `json:"default"`
	PrimaryKey   int64   `json:"primary_key_position"`
	Hidden       string  `json:"hidden,omitempty"`
}

// sqliteForeignKeyView is one row of PRAGMA foreign_key_list.
type sqliteForeignKeyView struct {
	ID       int64   `json:"id"`
	Sequence int64   `json:"sequence"`
	Table    string  `json:"table"`
	From     string  `json:"from"`
	To       *string `json:"to"`
	OnUpdate string  `json:"on_update"`
	OnDelete string  `json:"on_delete"`
	Match    string  `json:"match"`
}

// sqliteObject lists one table or view: schema, info, columns, indexes,
// foreign keys, triggers and its rows.
func sqliteObject(db *sqlite3.Conn, database []byte, kind string, name string) ([]driverlib.Resource, map[string][]byte, error) {
	catalog, err := sqliteCatalog(db)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	entry, found := sqliteFind(catalog, kind, name)
	switch {
	case !found:
		return nil, nil, fmt.Errorf("cannot open SQLite %s %q: it is not in sqlite_schema", kind, name)
	default:
	}
	columns, err := sqliteColumns(db, name)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	children := map[string][]byte{}
	var resources []driverlib.Resource
	switch {
	case entry.SQL != nil:
		resources = appendChild(resources, children, "[schema]", "text", []byte(*entry.SQL+";\n"))
	default:
	}
	resources = appendChild(resources, children, "[info]", "json", sqliteObjectInfo(db, catalog, entry, len(columns)))
	resources = appendChild(resources, children, "[columns]", "json", sqliteJSON(json.MarshalIndent(columns, "", "  ")))
	resources, err = appendSQLiteIndexes(resources, children, db, catalog, name)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	resources, err = appendSQLiteForeignKeys(resources, children, db, entry)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	resources = appendSQLiteTriggers(resources, children, catalog, name)
	return appendSQLitePart(resources, children, "[rows]", sqliteSelector{Part: "rows", Name: name}, database), children, nil
}

func sqliteFind(catalog []sqliteCatalogEntry, kind string, name string) (sqliteCatalogEntry, bool) {
	for _, entry := range catalog {
		switch {
		case entry.Type == kind && entry.Name == name:
			return entry, true
		default:
		}
	}
	return sqliteCatalogEntry{}, false
}

// sqliteJSON accepts json.MarshalIndent results for fixed metadata structs,
// which cannot fail to encode.
func sqliteJSON(encoded []byte, err error) []byte {
	switch {
	case err != nil:
		panic(fmt.Sprintf("cannot encode SQLite metadata as JSON: %v", err))
	default:
		return encoded
	}
}

// sqliteObjectInfo summarizes storage and counts; a failed row count is
// reported in the info rather than hiding the object.
func sqliteObjectInfo(db *sqlite3.Conn, catalog []sqliteCatalogEntry, entry sqliteCatalogEntry, columns int) []byte {
	view := sqliteObjectView{Name: entry.Name, Type: entry.Type, Storage: entry.Type, RootPage: entry.RootPage, Columns: columns}
	view.Indexes, view.Triggers = len(sqliteCatalogOf(catalog, "index", entry.Name)), len(sqliteCatalogOf(catalog, "trigger", entry.Name))
	err := sqliteEach(db, "SELECT type, wr, strict FROM pragma_table_list(?1) WHERE schema = 'main'", []string{entry.Name}, func(statement *sqlite3.Stmt) error {
		view.Storage, view.WithoutRowid, view.Strict = statement.ColumnText(0), statement.ColumnBool(1), statement.ColumnBool(2)
		return nil
	})
	switch {
	case err != nil:
		view.Storage = fmt.Sprintf("unknown: %v", err)
	default:
	}
	rows, err := sqliteCount(db, entry.Name)
	switch {
	case err != nil:
		view.RowsError = err.Error()
	default:
		view.Rows = &rows
	}
	return sqliteJSON(json.MarshalIndent(view, "", "  "))
}

func sqliteCount(db *sqlite3.Conn, name string) (int64, error) {
	var count int64
	err := sqliteEach(db, "SELECT count(*) FROM "+sqliteQuote(name), nil, func(statement *sqlite3.Stmt) error {
		count = statement.ColumnInt64(0)
		return nil
	})
	return count, err
}

func sqliteColumns(db *sqlite3.Conn, name string) ([]sqliteColumnView, error) {
	hidden := map[int64]string{0: "", 1: "hidden virtual-table column", 2: "generated virtual column", 3: "generated stored column"}
	columns := []sqliteColumnView{}
	err := sqliteEach(db, `SELECT cid, name, type, "notnull", dflt_value, pk, hidden FROM pragma_table_xinfo(?1)`, []string{name}, func(statement *sqlite3.Stmt) error {
		column := sqliteColumnView{Position: statement.ColumnInt64(0), Name: statement.ColumnText(1), DeclaredType: statement.ColumnText(2), NotNull: statement.ColumnBool(3)}
		column.Default, column.PrimaryKey = sqliteNullableText(statement, 4), statement.ColumnInt64(5)
		label, known := hidden[statement.ColumnInt64(6)]
		switch {
		case known:
			column.Hidden = label
		default:
			column.Hidden = fmt.Sprintf("unknown hidden value %d", statement.ColumnInt64(6))
		}
		columns = append(columns, column)
		return nil
	})
	return columns, err
}

func appendSQLiteForeignKeys(resources []driverlib.Resource, children map[string][]byte, db *sqlite3.Conn, entry sqliteCatalogEntry) ([]driverlib.Resource, error) {
	var keys []sqliteForeignKeyView
	err := sqliteEach(db, `SELECT id, seq, "table", "from", "to", on_update, on_delete, "match" FROM pragma_foreign_key_list(?1)`, []string{entry.Name}, func(statement *sqlite3.Stmt) error {
		keys = append(keys, sqliteForeignKeyView{ID: statement.ColumnInt64(0), Sequence: statement.ColumnInt64(1), Table: statement.ColumnText(2), From: statement.ColumnText(3), To: sqliteNullableText(statement, 4), OnUpdate: statement.ColumnText(5), OnDelete: statement.ColumnText(6), Match: statement.ColumnText(7)})
		return nil
	})
	switch {
	case err != nil:
		return nil, err
	case len(keys) == 0:
		return resources, nil
	default:
		return appendChild(resources, children, "[foreign keys]", "json", sqliteJSON(json.MarshalIndent(keys, "", "  "))), nil
	}
}
