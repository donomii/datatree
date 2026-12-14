package filters

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"datahumper/drivers_go/driverlib"
	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/ext/serdes"
)

const sqliteTestSchema = `CREATE TABLE "a""b" (name TEXT, payload BLOB, missing TEXT, count INTEGER);
INSERT INTO "a""b" VALUES ('actual text', x'504b030400ff', NULL, 42);
CREATE TABLE parent (id INTEGER PRIMARY KEY, label TEXT NOT NULL DEFAULT 'none', doc TEXT);
CREATE TABLE child (id INTEGER PRIMARY KEY AUTOINCREMENT, parent_id INTEGER REFERENCES parent(id) ON DELETE CASCADE, CONSTRAINT one UNIQUE (parent_id));
CREATE TABLE keyed (k TEXT PRIMARY KEY, v INTEGER) WITHOUT ROWID;
CREATE INDEX parent_label ON parent (label DESC) WHERE label <> 'none';
CREATE VIEW labels AS SELECT label FROM parent ORDER BY id;
CREATE TRIGGER parent_audit AFTER INSERT ON parent BEGIN SELECT 1; END;
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 2500) INSERT INTO parent (id, label, doc) SELECT i, 'label ' || i, '{"n":' || i || '}' FROM n;
INSERT INTO child (parent_id) VALUES (7);
INSERT INTO keyed VALUES ('b', 2), ('a', 1);
PRAGMA user_version = 12;`

func sqliteTestDatabase(t *testing.T) []byte {
	t.Helper()
	db, err := sqlite3.Open(":memory:")
	switch {
	case err != nil:
		t.Fatal(err)
	default:
	}
	defer db.Close()
	switch err := db.Exec(sqliteTestSchema); {
	case err != nil:
		t.Fatal(err)
	default:
	}
	raw, err := serdes.Serialize(db, "main")
	switch {
	case err != nil:
		t.Fatal(err)
	default:
	}
	return raw
}

// openTestChild reads a child's bytes and lists them with the given filter.
func openTestChild(t *testing.T, resources []driverlib.Resource, children map[string][]byte, name string, list driverlib.ListFunc) ([]driverlib.Resource, map[string][]byte) {
	t.Helper()
	resources, children, err := list(childBytes(t, resources, children, name))
	switch {
	case err != nil:
		t.Fatalf("cannot open %q: %v", name, err)
	default:
	}
	return resources, children
}

func TestSQLiteTablesRowsAndBinaryCells(t *testing.T) {
	raw := sqliteTestDatabase(t)
	snapshot := bytes.Clone(raw)
	resources, children := openTestChild(t, []driverlib.Resource{{Name: "db", Key: "db"}}, map[string][]byte{"db": raw}, "db", listSQLite)
	resources, children = openTestChild(t, resources, children, "[tables]", listSQLitePart)
	resources, children = openTestChild(t, resources, children, `a"b`, listSQLitePart)
	resources, children = openTestChild(t, resources, children, "[rows]", listSQLitePart)
	resources, children = openTestChild(t, resources, children, "[0]", listBundle)
	for name, want := range map[string][]byte{"[rowid]": []byte("1"), "name": []byte("actual text"), "payload": {0x50, 0x4b, 3, 4, 0, 255}, "missing": []byte("null"), "count": []byte("42")} {
		switch {
		case !bytes.Equal(childBytes(t, resources, children, name), want):
			t.Errorf("SQLite cell %s changed bytes", name)
		default:
		}
	}
	switch {
	case !bytes.Equal(raw, snapshot):
		t.Fatal("SQLite reader mutated input")
	default:
	}
}

func TestSQLiteDatabaseMetadataAndSchema(t *testing.T) {
	raw := sqliteTestDatabase(t)
	resources, children, err := listSQLite(raw)
	switch {
	case err != nil:
		t.Fatal(err)
	default:
	}
	var metadata sqliteDatabaseView
	switch err := json.Unmarshal(childBytes(t, resources, children, "[database]"), &metadata); {
	case err != nil:
		t.Fatal(err)
	case metadata.Tables != 5 || metadata.Views != 1 || metadata.Indexes != 2 || metadata.Triggers != 1:
		t.Fatalf("unexpected object counts: %+v", metadata)
	case metadata.UserVersion != 12 || metadata.TextEncoding != "UTF-8" || metadata.FileBytes != int64(len(raw)) || metadata.PageSize*metadata.PageCount != int64(len(raw)):
		t.Fatalf("unexpected header metadata: %+v", metadata)
	default:
	}
	schema := string(childBytes(t, resources, children, "[schema]"))
	switch {
	case !strings.Contains(schema, "CREATE VIEW labels") || !strings.Contains(schema, "CREATE TRIGGER parent_audit"):
		t.Fatalf("schema text is incomplete: %s", schema)
	default:
	}
	var catalog []sqliteCatalogEntry
	switch err := json.Unmarshal(childBytes(t, resources, children, "[sqlite_schema]"), &catalog); {
	case err != nil || len(catalog) != 9:
		t.Fatalf("unexpected sqlite_schema rows %d: %v", len(catalog), err)
	default:
	}
	indexes, indexChildren := openTestChild(t, resources, children, "[indexes]", listBundle)
	index, indexChildren := openTestChild(t, indexes, indexChildren, "parent_label", listBundle)
	switch info := string(childBytes(t, index, indexChildren, "[info]")); {
	case !strings.Contains(info, `"partial": true`) || !strings.Contains(info, "CREATE INDEX statement"):
		t.Fatalf("unexpected index info: %s", info)
	default:
	}
	views, viewChildren := openTestChild(t, resources, children, "[views]", listSQLitePart)
	view, viewChildren := openTestChild(t, views, viewChildren, "labels", listSQLitePart)
	rows, rowChildren := openTestChild(t, view, viewChildren, "[rows]", listSQLitePart)
	switch len(rows) {
	case 3:
	default:
		t.Fatalf("expected three pages of view rows, got %+v", rows)
	}
	page, pageChildren := openTestChild(t, rows, rowChildren, "[2000-2499]", listSQLitePart)
	row, cells := openTestChild(t, page, pageChildren, "[2499]", listBundle)
	switch got := string(childBytes(t, row, cells, "label")); got {
	case "label 2500":
	default:
		t.Fatalf("unexpected final view row label %q", got)
	}
}

func TestSQLiteTableMetadata(t *testing.T) {
	resources, children, err := listSQLite(sqliteTestDatabase(t))
	switch {
	case err != nil:
		t.Fatal(err)
	default:
	}
	tables, tableChildren := openTestChild(t, resources, children, "[tables]", listSQLitePart)
	child, childChildren := openTestChild(t, tables, tableChildren, "child", listSQLitePart)
	switch keys := string(childBytes(t, child, childChildren, "[foreign keys]")); {
	case !strings.Contains(keys, `"table": "parent"`) || !strings.Contains(keys, `"on_delete": "CASCADE"`):
		t.Fatalf("unexpected foreign keys: %s", keys)
	default:
	}
	parent, parentChildren := openTestChild(t, tables, tableChildren, "parent", listSQLitePart)
	switch columns := string(childBytes(t, parent, parentChildren, "[columns]")); {
	case !strings.Contains(columns, `"default": "'none'"`) || !strings.Contains(columns, `"primary_key_position": 1`):
		t.Fatalf("unexpected columns: %s", columns)
	default:
	}
	switch info := string(childBytes(t, parent, parentChildren, "[info]")); {
	case !strings.Contains(info, `"rows": 2500`) || !strings.Contains(info, `"triggers": 1`):
		t.Fatalf("unexpected table info: %s", info)
	default:
	}
	keyed, keyedChildren := openTestChild(t, tables, tableChildren, "keyed", listSQLitePart)
	switch info := string(childBytes(t, keyed, keyedChildren, "[info]")); {
	case !strings.Contains(info, `"without_rowid": true`):
		t.Fatalf("unexpected WITHOUT ROWID info: %s", info)
	default:
	}
	rows, rowChildren := openTestChild(t, keyed, keyedChildren, "[rows]", listSQLitePart)
	row, cells := openTestChild(t, rows, rowChildren, "[0]", listBundle)
	switch got := string(childBytes(t, row, cells, "k")); got {
	case "a":
	default:
		t.Fatalf("WITHOUT ROWID rows should follow primary key order, got first key %q", got)
	}
}

func TestSQLitePartsAreSelfContainedAndRejectForgery(t *testing.T) {
	raw := sqliteTestDatabase(t)
	resources, children, err := listSQLite(raw)
	switch {
	case err != nil:
		t.Fatal(err)
	default:
	}
	part := childBytes(t, resources, children, "[tables]")
	switch {
	case driverlib.DetectKind(part) != "sqlitepart" || !bytes.HasSuffix(part, raw):
		t.Fatal("a SQLite part must be detectable and carry the complete database")
	default:
	}
	for _, forged := range [][]byte{[]byte("datatree-sqlite-part-v1\n{\"part\":\"drop\"}\n" + string(raw)), []byte("datatree-sqlite-part-v1\n{\"part\":\"rows\",\"name\":\"missing\"}\n" + string(raw)), []byte("datatree-sqlite-part-v1\n{\"part\":\"tables\",\"extra\":1}\n" + string(raw))} {
		switch _, _, err := listSQLitePart(forged); {
		case err == nil:
			t.Fatalf("accepted invalid SQLite part %q", forged[:60])
		default:
		}
	}
	middle := readRange(t, resources, children, "[tables]", 10, 30)
	switch {
	case !bytes.Equal(middle, part[10:40]):
		t.Fatal("ranged reads of a SQLite part do not match its complete bytes")
	default:
	}
}

func readRange(t *testing.T, resources []driverlib.Resource, children map[string][]byte, name string, offset int64, length int64) []byte {
	t.Helper()
	for _, resource := range resources {
		switch resource.Name {
		case name:
			data, err := readFilterChild(resource.Key, children[resource.Key], offset, length)
			switch {
			case err != nil:
				t.Fatal(err)
			default:
				return data
			}
		default:
		}
	}
	t.Fatalf("child %q missing", name)
	return nil
}

func TestBundlesRejectProviderDescriptors(t *testing.T) {
	for _, kind := range []string{"aws", "github", "directory", "aws-action-start", "unknown"} {
		raw, err := encodeBundle([]driverlib.ByteEntry{{Name: "forged", Kind: kind, Data: []byte("data")}})
		switch {
		case err != nil:
			t.Fatal(err)
		default:
		}
		_, _, err = listBundle(raw)
		switch {
		case err == nil:
			t.Fatalf("accepted provider/control kind %s", kind)
		default:
		}
	}
}
