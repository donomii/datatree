package parquetdriver

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"time"
	"unicode/utf8"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/format"
)

// A group occupies a contiguous span of leaf columns. An absent group has
// one placeholder in each of those columns, including its repeated children.
type rowField struct {
	parquet.Node
	name       string
	first, end int
	children   []rowField
	unwrap     bool
}

func planRowField(node parquet.Node, name string, first int) rowField {
	field := rowField{Node: node, name: name, first: first, end: first}
	if node.Leaf() {
		field.end++
		return field
	}
	for _, child := range node.Fields() {
		branch := planRowField(child, child.Name(), field.end)
		field.children = append(field.children, branch)
		field.end = branch.end
	}
	logical := node.Type().LogicalType()
	if logical != nil && len(field.children) == 1 {
		_, list := logical.Value.(*format.ListType)
		_, mapping := logical.Value.(*format.MapType)
		field.unwrap = list || mapping
		item := &field.children[0]
		// Parquet's legacy LIST forms name a struct element "array" or "<list>_tuple".
		if list && len(item.children) == 1 && item.name != "array" && item.name != name+"_tuple" {
			item.unwrap = true
		}
	}
	return field
}

func newRowEncoder(schema *parquet.Schema) rowField {
	return planRowField(schema, schema.Name(), 0)
}

func (root rowField) encodeRow(row parquet.Row) ([]byte, error) {
	columns := make([][]parquet.Value, root.end)
	var layoutErr error
	row.Range(func(index int, values []parquet.Value) bool {
		if index >= len(columns) || values[0].Column() != index {
			layoutErr = fmt.Errorf("expected column %d of %d, got column %d", index, len(columns), values[0].Column())
			return false
		}
		columns[index] = values
		return true
	})
	if layoutErr != nil {
		return nil, layoutErr
	}
	result, err := root.encode(columns, 0, 0)
	if err != nil {
		return nil, err
	}
	for index, values := range columns {
		if len(values) != 0 {
			return nil, fmt.Errorf("Parquet column %d has %d extra values after reconstructing its row", index, len(values))
		}
	}
	return result, nil
}

func (field rowField) encode(columns [][]parquet.Value, definition, repetition int) (json.RawMessage, error) {
	if field.first == field.end || len(columns[field.first]) == 0 {
		return nil, fmt.Errorf("missing Parquet value for %q at column %d", field.name, field.first)
	}
	if field.Optional() || field.Repeated() {
		definition++
		if columns[field.first][0].DefinitionLevel() < definition {
			for column := field.first; column < field.end; column++ {
				if len(columns[column]) == 0 || !columns[column][0].IsNull() {
					return nil, fmt.Errorf("expected an absent value for %q in column %d", field.name, column)
				}
				columns[column] = columns[column][1:]
			}
			if field.Repeated() {
				return json.RawMessage("[]"), nil
			}
			return json.RawMessage("null"), nil
		}
	}
	if field.Repeated() {
		repetition++
		var items []json.RawMessage
		for {
			item, err := field.encodePresent(columns, definition, repetition)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
			if len(columns[field.first]) == 0 || columns[field.first][0].RepetitionLevel() < repetition {
				return json.Marshal(items)
			}
		}
	}
	return field.encodePresent(columns, definition, repetition)
}

func (field rowField) encodePresent(columns [][]parquet.Value, definition, repetition int) (json.RawMessage, error) {
	if field.Leaf() {
		value := columns[field.first][0]
		columns[field.first] = columns[field.first][1:]
		return encodeScalar(field.Node, value)
	}
	if field.unwrap {
		return field.children[0].encode(columns, definition, repetition)
	}
	object := make(map[string]json.RawMessage, len(field.children))
	for _, child := range field.children {
		if _, exists := object[child.name]; exists {
			return nil, fmt.Errorf("duplicate Parquet field %q in %q", child.name, field.name)
		}
		data, err := child.encode(columns, definition, repetition)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", child.name, err)
		}
		object[child.name] = data
	}
	return json.Marshal(object)
}

func encodeScalar(node parquet.Node, value parquet.Value) (json.RawMessage, error) {
	if value.IsNull() {
		return json.RawMessage("null"), nil
	}
	logical := node.Type().LogicalType()
	if logical != nil {
		switch annotation := logical.Value.(type) {
		case *format.DateType:
			return json.Marshal(time.Unix(int64(value.Int32())*86400, 0).UTC().Format(time.DateOnly))
		case *format.TimeType:
			count := value.Int64()
			if value.Kind() == parquet.Int32 {
				count = int64(value.Int32())
			}
			return parquetClock(count, annotation.Unit, annotation.IsAdjustedToUTC, false)
		case *format.TimestampType:
			return parquetClock(value.Int64(), annotation.Unit, annotation.IsAdjustedToUTC, true)
		case *format.DecimalType:
			return decimalJSON(value, annotation.Scale)
		case *format.StringType, *format.EnumType:
			if !utf8.Valid(value.ByteArray()) {
				return nil, fmt.Errorf("invalid UTF-8 in Parquet %s column", node.Type())
			}
			return json.Marshal(string(value.ByteArray()))
		case *format.JsonType:
			return json.Marshal(json.RawMessage(value.ByteArray()))
		case *format.IntType:
			if !annotation.IsSigned {
				if value.Kind() == parquet.Int32 {
					return json.Marshal(value.Uint32())
				}
				return json.Marshal(value.Uint64())
			}
		}
	}
	switch value.Kind() {
	case parquet.ByteArray, parquet.FixedLenByteArray:
		return json.Marshal(base64.StdEncoding.EncodeToString(value.ByteArray()))
	}
	text := value.String()
	switch text {
	case "NaN", "+Inf", "-Inf":
		return json.Marshal(text)
	default:
		return json.RawMessage(text), nil
	}
}

func parquetClock(count int64, unit format.TimeUnit, utc, timestamp bool) (json.RawMessage, error) {
	var fraction string
	switch unit.Value.(type) {
	case *format.MilliSeconds:
		fraction = ".000"
	case *format.MicroSeconds:
		fraction = ".000000"
	case *format.NanoSeconds:
		fraction = ".000000000"
	default:
		return nil, fmt.Errorf("missing or invalid Parquet time unit for value %d", count)
	}
	tick := int64(unit.Value.Duration())
	perSecond := int64(time.Second) / tick
	layout := time.TimeOnly + fraction
	if timestamp {
		layout = time.DateOnly + "T" + layout
	} else if count < 0 || count >= 86400*perSecond {
		return nil, fmt.Errorf("Parquet TIME value %d %s is outside a single day", count, unit.Value)
	}
	if utc {
		layout += "Z"
	}
	clock := time.Unix(count/perSecond, (count%perSecond)*tick).UTC()
	return json.Marshal(clock.Format(layout))
}

func decimalJSON(value parquet.Value, scale int32) (json.RawMessage, error) {
	var integer big.Int
	switch value.Kind() {
	case parquet.Int32:
		integer.SetInt64(int64(value.Int32()))
	case parquet.Int64:
		integer.SetInt64(value.Int64())
	case parquet.ByteArray, parquet.FixedLenByteArray:
		data := value.ByteArray()
		if len(data) == 0 {
			return nil, fmt.Errorf("empty byte array in Parquet DECIMAL")
		}
		integer.SetBytes(data)
		if data[0]&0x80 != 0 {
			integer.Sub(&integer, new(big.Int).Lsh(big.NewInt(1), uint(len(data))*8))
		}
	default:
		return nil, fmt.Errorf("unexpected physical type %s for Parquet DECIMAL", value.Kind())
	}
	return json.RawMessage(fmt.Sprintf("%se%d", integer.String(), -int64(scale))), nil
}
