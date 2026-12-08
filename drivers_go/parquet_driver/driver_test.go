package parquetdriver

import (
	"bytes"
	"os"
	"testing"

	"datahumper/drivers_go/driverlib"
	"github.com/parquet-go/parquet-go"
)

func TestEmptyParquetFile(t *testing.T) {
	var file bytes.Buffer
	type record struct {
		ID int64 `parquet:"id"`
	}
	if err := parquet.Write(&file, []record{}); err != nil {
		t.Fatal(err)
	}
	var view fileView
	resources, children, err := view.list(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(resources) != 3 || resources[0].Name != "Rows: 0" || resources[1].Name != "Row groups: 0" || len(view.pages) != 0 {
		t.Fatalf("unexpected resources for an empty file: %+v", resources)
	}
	if !bytes.Contains(children["[schema]"], []byte("int64 id")) {
		t.Fatalf("expected id column in empty file's schema, got %s", children["[schema]"])
	}
}

func parquetFixture(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/rows.snappy.parquet")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRejectedParquetRetainsSource(t *testing.T) {
	fixture := parquetFixture(t)
	for _, input := range [][]byte{[]byte("not parquet"), fixture[:len(fixture)-4]} {
		var view fileView
		resources, children, err := driverlib.WithSource(view.list)(input)
		if err != nil || len(resources) != 2 || resources[0].Kind != "error" || resources[1].Name != "[source bytes]" {
			t.Fatalf("expected a read error and original source for %d bytes, got %+v, %v", len(input), resources, err)
		}
		key := resources[1].Key
		source, err := view.read(key, children[key], 0, -1)
		if err != nil || !bytes.Equal(source, input) {
			t.Fatalf("retained %d of %d source bytes: %v", len(source), len(input), err)
		}
	}
}

func TestParquetPageRange(t *testing.T) {
	var view fileView
	_, children, err := view.list(parquetFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	const key = "[row group 2: rows 2049–2050]"
	stored, exists := children[key]
	if !exists || stored != nil || view.cached != nil {
		t.Fatalf("expected lazy page %q, exists=%t stored=%d cached=%d", key, exists, len(stored), len(view.cached))
	}
	first := `{"id":9007199254743041,"label":"sample","payload":"AP8=","tags":["one",null,"two"]}`
	second := `{"id":9007199254743042,"label":null,"payload":"AP8=","tags":null}`
	want := []byte(first + "\n" + second + "\n")
	for _, span := range [][2]int64{{15, 24}, {70, 25}, {70, -1}, {0, -1}, {int64(len(want)), 1}} {
		data, err := view.read(key, stored, span[0], span[1])
		expected := driverlib.SliceRange(want, span[0], span[1])
		if err != nil || !bytes.Equal(data, expected) {
			t.Errorf("page %q range %v = %q, %v; want %q", key, span, data, err, expected)
		}
	}
}
