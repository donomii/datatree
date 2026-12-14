package filters

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"datahumper/drivers_go/driverlib"
	"github.com/ncruces/go-sqlite3"
)

// sqliteCatalogEntry is one row of the sqlite_schema table. SQL is null for
// automatic indexes.
type sqliteCatalogEntry struct {
	Type     string  `json:"type"`
	Name     string  `json:"name"`
	Table    string  `json:"tbl_name"`
	RootPage int64   `json:"rootpage"`
	SQL      *string `json:"sql"`
}

// sqliteDatabaseView is the [database] metadata: the 100-byte file header
// decoded field by field, the reader's SQLite version and object counts.
type sqliteDatabaseView struct {
	FileBytes              int64  `json:"file_bytes"`
	PageSize               int64  `json:"page_size"`
	PageCount              int64  `json:"page_count"`
	FreelistPages          int64  `json:"freelist_pages"`
	FirstFreelistTrunkPage int64  `json:"first_freelist_trunk_page"`
	ReservedBytesPerPage   int64  `json:"reserved_bytes_per_page"`
	TextEncoding           string `json:"text_encoding"`
	JournalMode            string `json:"journal_mode"`
	AutoVacuum             string `json:"auto_vacuum"`
	UserVersion            int64  `json:"user_version"`
	ApplicationID          int64  `json:"application_id"`
	SchemaCookie           int64  `json:"schema_cookie"`
	SchemaFormat           int64  `json:"schema_format"`
	DefaultPageCacheSize   int64  `json:"default_page_cache_size"`
	FileChangeCounter      int64  `json:"file_change_counter"`
	VersionValidFor        int64  `json:"version_valid_for"`
	WrittenBySQLite        string `json:"written_by_sqlite"`
	ReadWithSQLite         string `json:"read_with_sqlite"`
	Tables                 int    `json:"tables"`
	Views                  int    `json:"views"`
	Indexes                int    `json:"indexes"`
	Triggers               int    `json:"triggers"`
}

// sqliteEach runs a query with text parameters and calls row for each result.
func sqliteEach(db *sqlite3.Conn, query string, params []string, row func(*sqlite3.Stmt) error) error {
	statement, _, err := db.Prepare(query)
	switch {
	case err != nil:
		return fmt.Errorf("cannot prepare SQLite query %q: %v", query, err)
	default:
	}
	defer statement.Close()
	for index, value := range params {
		switch err := statement.BindText(index+1, value); {
		case err != nil:
			return fmt.Errorf("cannot bind parameter %d (%q) to SQLite query %q: %v", index+1, value, query, err)
		default:
		}
	}
	for statement.Step() {
		switch err := row(statement); {
		case err != nil:
			return err
		default:
		}
	}
	switch err := statement.Err(); {
	case err != nil:
		return fmt.Errorf("cannot finish SQLite query %q with parameters %q: %v", query, params, err)
	default:
		return nil
	}
}

func sqliteNullableText(statement *sqlite3.Stmt, column int) *string {
	switch statement.ColumnType(column) {
	case sqlite3.NULL:
		return nil
	default:
		value := statement.ColumnText(column)
		return &value
	}
}

// sqliteCatalog reads sqlite_schema in creation order.
func sqliteCatalog(db *sqlite3.Conn) ([]sqliteCatalogEntry, error) {
	var entries []sqliteCatalogEntry
	err := sqliteEach(db, "SELECT type, name, tbl_name, rootpage, sql FROM sqlite_schema ORDER BY rowid", nil, func(statement *sqlite3.Stmt) error {
		entries = append(entries, sqliteCatalogEntry{Type: statement.ColumnText(0), Name: statement.ColumnText(1), Table: statement.ColumnText(2), RootPage: statement.ColumnInt64(3), SQL: sqliteNullableText(statement, 4)})
		return nil
	})
	return entries, err
}

// sqliteCatalogOf returns entries of one type, optionally only those that
// belong to one table, sorted by name.
func sqliteCatalogOf(catalog []sqliteCatalogEntry, kind string, table string) []sqliteCatalogEntry {
	var selected []sqliteCatalogEntry
	for _, entry := range catalog {
		switch {
		case entry.Type == kind && (table == "" || entry.Table == table):
			selected = append(selected, entry)
		default:
		}
	}
	sort.SliceStable(selected, func(left, right int) bool { return selected[left].Name < selected[right].Name })
	return selected
}

func sqliteDatabaseMetadata(db *sqlite3.Conn, raw []byte, catalog []sqliteCatalogEntry) ([]byte, error) {
	view, err := sqliteHeader(raw)
	switch {
	case err != nil:
		return nil, err
	default:
	}
	switch err := sqliteEach(db, "SELECT sqlite_version()", nil, func(statement *sqlite3.Stmt) error {
		view.ReadWithSQLite = statement.ColumnText(0)
		return nil
	}); {
	case err != nil:
		return nil, err
	default:
	}
	view.Tables, view.Views = len(sqliteCatalogOf(catalog, "table", "")), len(sqliteCatalogOf(catalog, "view", ""))
	view.Indexes, view.Triggers = len(sqliteCatalogOf(catalog, "index", "")), len(sqliteCatalogOf(catalog, "trigger", ""))
	return json.MarshalIndent(view, "", "  ")
}

// sqliteHeader decodes the database header documented at sqlite.org/fileformat.html.
func sqliteHeader(raw []byte) (sqliteDatabaseView, error) {
	switch {
	case len(raw) < 100:
		return sqliteDatabaseView{}, fmt.Errorf("cannot read SQLite header: expected at least 100 bytes, got %d", len(raw))
	default:
	}
	word := func(offset int) int64 { return int64(binary.BigEndian.Uint32(raw[offset : offset+4])) }
	view := sqliteDatabaseView{FileBytes: int64(len(raw)), PageSize: int64(binary.BigEndian.Uint16(raw[16:18])), ReservedBytesPerPage: int64(raw[20])}
	switch view.PageSize {
	case 1:
		view.PageSize = 65536
	default:
	}
	view.FileChangeCounter, view.PageCount, view.FirstFreelistTrunkPage, view.FreelistPages = word(24), word(28), word(32), word(36)
	view.SchemaCookie, view.SchemaFormat, view.DefaultPageCacheSize = word(40), word(44), int64(int32(word(48)))
	view.UserVersion, view.ApplicationID, view.VersionValidFor = int64(int32(word(60))), int64(int32(word(68))), word(92)
	view.TextEncoding = sqliteEncodingName(word(56))
	view.JournalMode = sqliteJournalName(raw[18], raw[19])
	view.AutoVacuum = sqliteAutoVacuumName(word(52), word(64))
	version := word(96)
	view.WrittenBySQLite = fmt.Sprintf("%d.%d.%d", version/1000000, version/1000%1000, version%1000)
	return view, nil
}

func sqliteEncodingName(code int64) string {
	switch code {
	case 1:
		return "UTF-8"
	case 2:
		return "UTF-16le"
	case 3:
		return "UTF-16be"
	default:
		return fmt.Sprintf("unknown (header value %d; expected 1, 2 or 3)", code)
	}
}

func sqliteJournalName(write byte, read byte) string {
	switch {
	case write == 2 && read == 2:
		return "wal"
	case write == 1 && read == 1:
		return "rollback"
	default:
		return fmt.Sprintf("unknown (write version %d, read version %d; expected 1 or 2)", write, read)
	}
}

func sqliteAutoVacuumName(largestRoot int64, incremental int64) string {
	switch {
	case largestRoot == 0:
		return "none"
	case incremental != 0:
		return "incremental"
	default:
		return "full"
	}
}

// appendSQLiteSchema adds the complete schema text and the sqlite_schema rows.
func appendSQLiteSchema(resources []driverlib.Resource, children map[string][]byte, catalog []sqliteCatalogEntry) []driverlib.Resource {
	var statements []string
	for _, entry := range catalog {
		switch {
		case entry.SQL != nil:
			statements = append(statements, *entry.SQL+";\n")
		default:
		}
	}
	switch {
	case len(catalog) == 0:
		return resources
	default:
	}
	encoded, err := json.MarshalIndent(catalog, "", "  ")
	switch {
	case err != nil:
		panic(fmt.Sprintf("cannot encode %d sqlite_schema rows: %v", len(catalog), err))
	default:
	}
	resources = appendChild(resources, children, "[schema]", "text", []byte(strings.Join(statements, "\n")))
	return appendChild(resources, children, "[sqlite_schema]", "json", encoded)
}

// appendSQLiteGroups adds lazily opened [tables] and [views] groups.
func appendSQLiteGroups(resources []driverlib.Resource, children map[string][]byte, catalog []sqliteCatalogEntry, database []byte) []driverlib.Resource {
	for _, group := range []struct{ name, kind, part string }{{"[tables]", "table", "tables"}, {"[views]", "view", "views"}} {
		switch {
		case len(sqliteCatalogOf(catalog, group.kind, "")) > 0:
			resources = appendSQLitePart(resources, children, group.name, sqliteSelector{Part: group.part}, database)
		default:
		}
	}
	return resources
}

// sqliteObjectGroup lists every table or view by name as its own part.
func sqliteObjectGroup(db *sqlite3.Conn, database []byte, kind string) ([]driverlib.Resource, map[string][]byte, error) {
	catalog, err := sqliteCatalog(db)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	var resources []driverlib.Resource
	children := map[string][]byte{}
	for _, entry := range sqliteCatalogOf(catalog, kind, "") {
		resources = appendSQLitePart(resources, children, entry.Name, sqliteSelector{Part: kind, Name: entry.Name}, database)
	}
	return resources, children, nil
}
