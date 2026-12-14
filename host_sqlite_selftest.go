package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/ext/serdes"
)

func makeSQLiteFixture() ([]byte, error) {
	db, err := sqlite3.Open(":memory:")
	switch {
	case err != nil:
		return nil, fmt.Errorf("cannot create SQLite fixture database: %v", err)
	default:
	}
	defer db.Close()
	switch err := db.Exec(`CREATE TABLE items (name TEXT, payload BLOB); INSERT INTO items VALUES ('first', x'00ff'), ('second item', x'01');`); {
	case err != nil:
		return nil, fmt.Errorf("cannot fill SQLite fixture database: %v", err)
	default:
		return serdes.Serialize(db, "main")
	}
}

// checkSQLiteTree opens a database file from a directory and walks its lazily
// assembled parts through separate driver processes down to one cell.
func checkSQLiteTree(store *Store, directory string) error {
	fixture, err := makeSQLiteFixture()
	switch {
	case err != nil:
		return err
	default:
	}
	switch err := os.WriteFile(filepath.Join(directory, "fixture.sqlite"), fixture, 0600); {
	case err != nil:
		return fmt.Errorf("cannot write SQLite fixture: %v", err)
	default:
	}
	resources, err := loadFixtureDriver(store, "directory_driver", []byte(directory))
	switch {
	case err != nil:
		return err
	default:
	}
	handle, err := findResourceHandle(store, resources, "fixture.sqlite", "sqlite")
	switch {
	case err != nil:
		return err
	default:
	}
	path := []struct{ driver, name, kind string }{
		{"sqlite_driver", "[tables]", "sqlitepart"},
		{"sqlitepart_driver", "items", "sqlitepart"},
		{"sqlitepart_driver", "[rows]", "sqlitepart"},
		{"sqlitepart_driver", "[1]", "bundle"},
		{"bundle_driver", "name", "text"},
	}
	for _, step := range path {
		resources, err = store.loadDriverForHandle(step.driver, handle)
		switch {
		case err != nil:
			return fmt.Errorf("cannot open SQLite step %s: %v", step.driver, err)
		default:
		}
		handle, err = findResourceHandle(store, resources, step.name, step.kind)
		switch {
		case err != nil:
			return fmt.Errorf("SQLite step %s: %v", step.driver, err)
		default:
		}
	}
	raw, err := store.serveChildRange(handle, 0, -1)
	switch {
	case err != nil || string(raw) != "second item":
		return fmt.Errorf("SQLite tree lost a cell value: expected %q, got %q (error %v)", "second item", raw, err)
	default:
		return nil
	}
}
