package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"

	"datahumper/drivers_go/driverlib"
)

//go:embed testdata/rows.snappy.parquet
var parquetFixture []byte

func checkParquetBrowsing(store *Store) error {
	resources, err := loadFixtureDriver(store, "auto_driver", parquetFixture)
	if err != nil {
		return err
	}
	file, err := findResourceHandle(store, resources, "[detected document]", "parquet")
	if err != nil {
		return err
	}
	driver, _ := driverForKind(file.Kind)
	contents, err := store.loadDriverForHandle(driver, file)
	if err != nil {
		return err
	}
	if _, err := findResource(contents, "[schema]", "text"); err != nil {
		return err
	}
	source, err := findResourceHandle(store, contents, "[source bytes]", "raw")
	if err != nil {
		return err
	}
	raw, err := store.serveChildRange(source, 0, -1)
	if err != nil || !bytes.Equal(raw, parquetFixture) {
		return fmt.Errorf("Parquet source: got %d bytes and error %v, expected the original %d bytes", len(raw), err, len(parquetFixture))
	}
	page, err := findResourceHandleContaining(store, contents, "row group 2", "ndjson")
	if err != nil {
		return err
	}
	rows, err := store.loadDriverForHandle("ndjson_driver", page)
	if err != nil {
		return err
	}
	row, err := findResourceHandle(store, rows, "[line 2]", "json")
	if err != nil {
		return err
	}
	fields, err := store.loadDriverForHandle("json_driver", row)
	if err != nil {
		return err
	}
	_, err = findResource(fields, "id: 9007199254743042", "kv")
	return err
}

func gzipFixture(raw []byte, name string) ([]byte, error) {
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	writer.Name = name
	switch _, err := writer.Write(raw); {
	case err != nil:
		return nil, err
	default:
	}
	switch err := writer.Close(); {
	case err != nil:
		return nil, err
	default:
		return buffer.Bytes(), nil
	}
}

func makeFormatsFixture() ([]byte, error) {
	jsonGzip, err := gzipFixture([]byte(`{"answer":"actual bytes"}`), "data.json")
	switch {
	case err != nil:
		return nil, err
	default:
	}
	xml := []byte("<document><payload>" + base64.StdEncoding.EncodeToString(jsonGzip) + "</payload></document>")
	office, err := makeTestZip([]testZipEntry{{Name: "word/document.xml", Data: xml}})
	switch {
	case err != nil:
		return nil, err
	default:
	}
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	switch err := writer.WriteHeader(&tar.Header{Name: "document.docx", Mode: 0600, Size: int64(len(office))}); {
	case err != nil:
		return nil, err
	default:
	}
	switch _, err := writer.Write(office); {
	case err != nil:
		return nil, err
	default:
	}
	switch err := writer.Close(); {
	case err != nil:
		return nil, err
	default:
	}
	return gzipFixture(archive.Bytes(), "bundle.tar")
}

func checkFormatsComposition(store *Store, handle ChildHandle) error {
	path := []struct{ driver, name, kind string }{
		{"gzip_driver", "bundle.tar", "tar"},
		{"tar_driver", "document.docx", "archive"},
		{"zip_driver", "word/document.xml", "xml"},
		{"xml_driver", "payload", "xml"},
		{"xml_driver", "[text]", "text"},
		{"base64_driver", "[decoded Base64]", "gzip"},
		{"gzip_driver", "data.json", "json"},
		{"json_driver", "answer: actual bytes", "kv"},
		{"jsonstring_driver", "[decoded string]", "text"},
	}
	for _, step := range path {
		resources, err := store.loadDriverForHandle(step.driver, handle)
		switch {
		case err != nil:
			return fmt.Errorf("cannot compose %s: %v", step.driver, err)
		default:
		}
		next, err := findResourceHandle(store, resources, step.name, step.kind)
		switch {
		case err != nil:
			return fmt.Errorf("%s composition: %v", step.driver, err)
		default:
			handle = next
		}
	}
	raw, err := store.serveChildRange(handle, 0, -1)
	switch {
	case err != nil || string(raw) != "actual bytes":
		return fmt.Errorf("nested formats lost original value: %q %v", raw, err)
	default:
		return nil
	}
}

func checkAdditionalFilters(store *Store, directory string) error {
	if err := checkParquetBrowsing(store); err != nil {
		return fmt.Errorf("browsing Parquet: %w", err)
	}
	// Every advertised embedded filter must preserve even rejected input bytes.
	input := []byte("exact bytes\x00\xff\r\n")
	for _, format := range driverlib.AdditionalFilters() {
		resources, err := loadFixtureDriver(store, format.Driver, input)
		switch {
		case err != nil:
			return err
		default:
		}
		source, err := findResourceHandle(store, resources, "[source bytes]", "raw")
		switch {
		case err != nil:
			return fmt.Errorf("%s did not retain source: %v", format.Driver, err)
		default:
		}
		raw, err := store.serveChildRange(source, 0, -1)
		switch {
		case err != nil || !bytes.Equal(raw, input):
			return fmt.Errorf("%s source mismatch: %q %v", format.Driver, raw, err)
		default:
		}
	}
	fixture, err := makeFormatsFixture()
	switch {
	case err != nil:
		return err
	default:
	}
	path := filepath.Join(directory, "formats.tgz")
	switch err := os.WriteFile(path, fixture, 0600); {
	case err != nil:
		return err
	default:
	}
	resources, err := loadFixtureDriver(store, "directory_driver", []byte(directory))
	switch {
	case err != nil:
		return err
	default:
	}
	handle, err := findResourceHandle(store, resources, "formats.tgz", "gzip")
	switch {
	case err != nil:
		return err
	default:
		return checkFormatsComposition(store, handle)
	}
}
