package filters

import (
	"fmt"
	"strings"

	"datahumper/drivers_go/driverlib"
	"github.com/ncruces/go-sqlite3"
)

// sqliteRowPage is the most rows or pages one listing shows; larger ranges
// split into lazily opened pages of rows.
const sqliteRowPage = int64(1000)

// sqliteRows lists a range of a table's or view's rows, or pages over it.
func sqliteRows(db *sqlite3.Conn, database []byte, selector sqliteSelector) ([]driverlib.Resource, map[string][]byte, error) {
	total := selector.Limit
	switch {
	case total <= 0:
		count, err := sqliteCount(db, selector.Name)
		switch {
		case err != nil:
			return nil, nil, err
		default:
			total = count
		}
	default:
	}
	switch {
	case total > sqliteRowPage:
		resources, children := sqliteRowPages(database, selector, total)
		return resources, children, nil
	default:
		return sqliteRowRange(db, selector, total)
	}
}

// sqliteRowPages splits rows into at most sqliteRowPage pages, each named by
// the zero-based positions of its first and last rows.
func sqliteRowPages(database []byte, selector sqliteSelector, total int64) ([]driverlib.Resource, map[string][]byte) {
	span := sqliteRowPage
	for (total+span-1)/span > sqliteRowPage {
		span *= sqliteRowPage
	}
	var resources []driverlib.Resource
	children := map[string][]byte{}
	for start := int64(0); start < total; start += span {
		count := min(span, total-start)
		first := selector.Offset + start
		page := sqliteSelector{Part: "rows", Name: selector.Name, Offset: first, Limit: count}
		resources = appendSQLitePart(resources, children, fmt.Sprintf("[%d-%d]", first, first+count-1), page, database)
	}
	return resources, children
}

func sqliteRowRange(db *sqlite3.Conn, selector sqliteSelector, total int64) ([]driverlib.Resource, map[string][]byte, error) {
	rowid := sqliteRowidColumn(db, selector.Name)
	query := "SELECT * FROM " + sqliteQuote(selector.Name)
	switch rowid {
	case "":
	default:
		query = "SELECT " + rowid + ` AS "[rowid]", * FROM ` + sqliteQuote(selector.Name) + " ORDER BY " + rowid
	}
	query += fmt.Sprintf(" LIMIT %d OFFSET %d", total, selector.Offset)
	var resources []driverlib.Resource
	children := map[string][]byte{}
	position := selector.Offset
	err := sqliteEach(db, query, nil, func(statement *sqlite3.Stmt) error {
		row, err := sqliteRow(statement)
		switch {
		case err != nil:
			return fmt.Errorf("cannot read row %d of SQLite object %q: %v", position, selector.Name, err)
		default:
			resources = appendChild(resources, children, fmt.Sprintf("[%d]", position), "bundle", row)
			position++
			return nil
		}
	})
	return resources, children, err
}

func sqliteRow(statement *sqlite3.Stmt) ([]byte, error) {
	var cells []driverlib.ByteEntry
	for column := 0; column < statement.ColumnCount(); column++ {
		cell, err := sqliteCell(statement, column)
		switch {
		case err != nil:
			return nil, err
		default:
			cells = append(cells, cell)
		}
	}
	return encodeBundle(cells)
}

// sqliteRowidColumn names the rowid of an ordinary rowid table, choosing an
// alias that no declared column shadows; views and WITHOUT ROWID or virtual
// tables have none.
func sqliteRowidColumn(db *sqlite3.Conn, name string) string {
	storage := ""
	withoutRowid := true
	switch err := sqliteEach(db, "SELECT type, wr FROM pragma_table_list(?1) WHERE schema = 'main'", []string{name}, func(statement *sqlite3.Stmt) error {
		storage, withoutRowid = statement.ColumnText(0), statement.ColumnBool(1)
		return nil
	}); {
	case err != nil || storage != "table" || withoutRowid:
		return ""
	default:
	}
	columns, err := sqliteColumns(db, name)
	switch {
	case err != nil:
		return ""
	default:
	}
	for _, alias := range []string{"rowid", "oid", "_rowid_"} {
		shadowed := false
		for _, column := range columns {
			shadowed = shadowed || strings.EqualFold(column.Name, alias)
		}
		switch shadowed {
		case false:
			return alias
		default:
		}
	}
	return ""
}
