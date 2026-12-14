package filters

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"datahumper/drivers_go/driverlib"
)

// sqlitePartMagic starts every generated SQLite part. The selector line and
// the complete database snapshot follow it, so a part is self-contained bytes
// that any later filter step can reopen.
const sqlitePartMagic = "datatree-sqlite-part-v1\n"

// sqlitePartKeyPrefix marks child keys whose bytes are assembled on demand from
// the selector in the key and the shared database snapshot in the value.
const sqlitePartKeyPrefix = "\x00datatree:sqlite-part:"

// sqliteSelector names one part of a SQLite database: the tables or views
// group, one table or view, or a range of one object's rows.
type sqliteSelector struct {
	Part   string `json:"part"`
	Name   string `json:"name,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	Limit  int64  `json:"limit,omitempty"`
}

// appendSQLitePart adds a lazily assembled part child. The database bytes are
// shared, not copied, until the host reads the child.
func appendSQLitePart(resources []driverlib.Resource, children map[string][]byte, name string, selector sqliteSelector, database []byte) []driverlib.Resource {
	encoded, err := json.Marshal(selector)
	switch {
	case err != nil:
		panic(fmt.Sprintf("cannot encode SQLite part selector %+v for %q: %v", selector, name, err))
	default:
	}
	key := sqlitePartKeyPrefix + string(encoded)
	children[key] = database
	size := int64(len(sqlitePartHeader(encoded)) + len(database))
	return append(resources, driverlib.Resource{Name: name, Kind: "sqlitepart", Key: key, Size: size})
}

func sqlitePartHeader(selector []byte) []byte {
	return []byte(sqlitePartMagic + string(selector) + "\n")
}

// readFilterChild serves stored children, assembling SQLite parts on demand.
func readFilterChild(key string, value []byte, offset int64, length int64) ([]byte, error) {
	switch {
	case strings.HasPrefix(key, sqlitePartKeyPrefix):
		header := sqlitePartHeader([]byte(strings.TrimPrefix(key, sqlitePartKeyPrefix)))
		return sliceJoined(header, value, offset, length), nil
	default:
		return driverlib.SliceRange(value, offset, length), nil
	}
}

// sliceJoined reads a range of head followed by tail without copying tail when
// the range lies entirely inside it.
func sliceJoined(head []byte, tail []byte, offset int64, length int64) []byte {
	headSize := int64(len(head))
	switch {
	case offset >= headSize:
		return driverlib.SliceRange(tail, offset-headSize, length)
	default:
		joined := append(bytes.Clone(head), tail...)
		return driverlib.SliceRange(joined, offset, length)
	}
}

// parseSQLitePart splits a generated part into its selector and database.
func parseSQLitePart(raw []byte) (sqliteSelector, []byte, error) {
	var selector sqliteSelector
	switch {
	case !bytes.HasPrefix(raw, []byte(sqlitePartMagic)):
		return selector, nil, fmt.Errorf("cannot open SQLite part: expected bytes starting with %q, got %d bytes without it", strings.TrimSpace(sqlitePartMagic), len(raw))
	default:
	}
	rest := raw[len(sqlitePartMagic):]
	line := bytes.IndexByte(rest, '\n')
	switch {
	case line < 0:
		return selector, nil, fmt.Errorf("cannot open SQLite part: the selector line has no terminating newline in %d bytes", len(rest))
	default:
	}
	decoder := json.NewDecoder(bytes.NewReader(rest[:line]))
	decoder.DisallowUnknownFields()
	switch err := decoder.Decode(&selector); {
	case err != nil:
		return selector, nil, fmt.Errorf("cannot open SQLite part: selector %q is not a valid selector: %v", rest[:line], err)
	default:
		return selector, rest[line+1:], nil
	}
}

// listSQLitePart opens one generated part of a database.
func listSQLitePart(raw []byte) ([]driverlib.Resource, map[string][]byte, error) {
	selector, database, err := parseSQLitePart(raw)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	db, err := openSQLite(database)
	switch {
	case err != nil:
		return nil, nil, err
	default:
	}
	defer db.Close()
	switch selector.Part {
	case "tables":
		return sqliteObjectGroup(db, database, "table")
	case "views":
		return sqliteObjectGroup(db, database, "view")
	case "table", "view":
		return sqliteObject(db, database, selector.Part, selector.Name)
	case "rows":
		return sqliteRows(db, database, selector)
	default:
		return nil, nil, fmt.Errorf("cannot open SQLite part: unknown part %q (expected tables, views, table, view or rows)", selector.Part)
	}
}
