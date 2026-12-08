package parquetdriver

import (
	"bytes"
	"io"
	"math"
	"testing"

	"github.com/parquet-go/parquet-go"
)

func TestNestedRowValues(t *testing.T) {
	type record struct {
		Number uint64           `parquet:"number"`
		Note   *string          `parquet:"note,optional"`
		Grid   [][]int32        `parquet:"grid,list" parquet-element:",list"`
		Tags   map[int32]string `parquet:"tags"`
		Bytes  []byte           `parquet:"bytes"`
	}
	var buf bytes.Buffer
	note := "readable"
	sample := []record{
		{Number: math.MaxUint64, Grid: [][]int32{{1, 2}, {}, {3}}, Tags: map[int32]string{4: "four"}, Bytes: []byte{0xff, 0}},
		{Note: &note},
	}
	if err := parquet.Write(&buf, sample); err != nil {
		t.Fatal(err)
	}
	file, err := parquet.OpenFile(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reader := file.RowGroups()[0].Rows()
	defer reader.Close()
	rows := make([]parquet.Row, len(sample))
	if n, err := reader.ReadRows(rows); n != len(rows) || (err != nil && err != io.EOF) {
		t.Fatalf("read %d of %d Parquet rows: %v", n, len(rows), err)
	}
	want := []string{
		`{"bytes":"/wA=","grid":[[1,2],[],[3]],"note":null,"number":18446744073709551615,"tags":[{"key":4,"value":"four"}]}`,
		`{"bytes":"","grid":[],"note":"readable","number":0,"tags":[]}`,
	}
	encoder := newRowEncoder(file.Schema())
	for index, row := range rows {
		data, err := encoder.encodeRow(row)
		if err != nil || string(data) != want[index] {
			t.Errorf("row %d: got %s (%v), want %s", index+1, data, err, want[index])
		}
	}
}

func TestParquetLogicalNumbers(t *testing.T) {
	value := parquet.FixedLenByteArrayValue([]byte{0xff, 0x38})
	decimal, err := encodeScalar(parquet.Decimal(2, 4, parquet.FixedLenByteArrayType(2)), value)
	if err != nil || string(decimal) != "-200e-2" {
		t.Errorf("decimal = %s, %v; want -200e-2", decimal, err)
	}
	number, err := encodeScalar(parquet.Leaf(parquet.FloatType), parquet.FloatValue(float32(math.Inf(1))))
	if err != nil || string(number) != `"+Inf"` {
		t.Errorf("float = %s, %v; want +Inf as JSON string", number, err)
	}
}

func TestParquetCalendarValues(t *testing.T) {
	examples := []struct {
		node  parquet.Node
		value parquet.Value
		want  string
	}{
		{parquet.Date(), parquet.Int32Value(-1), `"1969-12-31"`},
		{parquet.TimeAdjusted(parquet.Millisecond, true), parquet.Int32Value(3723000), `"01:02:03.000Z"`},
		{parquet.TimeAdjusted(parquet.Microsecond, false), parquet.Int64Value(3723000001), `"01:02:03.000001"`},
		{parquet.TimestampAdjusted(parquet.Nanosecond, true), parquet.Int64Value(-1), `"1969-12-31T23:59:59.999999999Z"`},
		{parquet.TimestampAdjusted(parquet.Millisecond, false), parquet.Int64Value(1), `"1970-01-01T00:00:00.001"`},
	}
	for _, example := range examples {
		data, err := encodeScalar(example.node, example.value)
		if err != nil || string(data) != example.want {
			t.Errorf("%v value %s: got %s (%v), want %s", example.node.Type(), example.value, data, err, example.want)
		}
	}
}
