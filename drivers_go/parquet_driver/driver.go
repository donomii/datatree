package parquetdriver

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"

	"datahumper/drivers_go/driverlib"
	"github.com/parquet-go/parquet-go"
)

type rowPage struct {
	group int
	start int64
	count int64
}

type fileView struct {
	file      *parquet.File
	encoder   rowField
	pages     map[string]rowPage
	cachedKey string
	cached    []byte
}

func Run() {
	var view fileView
	driverlib.RunWithReader("Parquet driver", driverlib.WithSource(view.list), view.read)
}

// A decoder panic must become a child read error so the original file stays available.
func catchParquetError(operation string, err *error) {
	if failure := recover(); failure != nil {
		*err = fmt.Errorf("%s: %v", operation, failure)
	}
}

func (view *fileView) list(raw []byte) (resources []driverlib.Resource, children map[string][]byte, err error) {
	defer catchParquetError("cannot open Parquet file", &err)
	size := len(raw)
	if size < 12 {
		return nil, nil, fmt.Errorf("cannot open Parquet file: got %d bytes, expected a header, footer length and footer magic", size)
	}
	footerBytes := int64(binary.LittleEndian.Uint32(raw[size-8:]))
	if footerBytes <= 0 || footerBytes > int64(size-12) {
		return nil, nil, fmt.Errorf("invalid Parquet footer: declared %d bytes, available %d", footerBytes, size-12)
	}
	file, err := parquet.OpenFile(bytes.NewReader(raw), int64(size), parquet.SkipPageIndex(true), parquet.SkipBloomFilters(true))
	if err != nil {
		return nil, nil, fmt.Errorf("cannot open %d-byte Parquet file: %w", size, err)
	}
	*view = fileView{file: file, encoder: newRowEncoder(file.Schema()), pages: make(map[string]rowPage)}
	total := file.NumRows()
	if total < 0 {
		return nil, nil, fmt.Errorf("invalid Parquet file row count %d", total)
	}
	resources = driverlib.AppendKV(resources, "Rows", strconv.FormatInt(total, 10))
	resources = driverlib.AppendKV(resources, "Row groups", strconv.Itoa(len(file.RowGroups())))
	schema := []byte(file.Schema().String())
	resources = append(resources, driverlib.Resource{Name: "[schema]", Kind: "text", Size: int64(len(schema))})
	children = map[string][]byte{"[schema]": schema}

	// Limit links per file plus one partial page per physical row group.
	const usualPageRows, maxFullPages = 100, 2048
	pageRows := max(int64(usualPageRows), 1+(total-1)/maxFullPages)
	var priorRows int64
	for groupIndex, group := range file.RowGroups() {
		count := group.NumRows()
		if count < 0 || count > total-priorRows {
			return nil, nil, fmt.Errorf("Parquet row group %d declares %d rows after %d of %d file rows", groupIndex+1, count, priorRows, total)
		}
		for start := int64(0); start < count; {
			page := rowPage{group: groupIndex, start: start, count: min(pageRows, count-start)}
			name := fmt.Sprintf("[row group %d: rows %d–%d]", groupIndex+1, priorRows+start+1, priorRows+start+page.count)
			view.pages[name] = page
			children[name] = nil
			resources = append(resources, driverlib.Resource{Name: name, Kind: "ndjson", Size: -1})
			start += page.count
		}
		priorRows += count
	}
	if priorRows != total {
		return nil, nil, fmt.Errorf("Parquet row groups contain %d rows, file footer declares %d", priorRows, total)
	}
	return resources, children, nil
}

func (view *fileView) read(key string, stored []byte, offset, length int64) ([]byte, error) {
	page, ok := view.pages[key]
	if !ok {
		return driverlib.SliceRange(stored, offset, length), nil
	}
	if key != view.cachedKey {
		data, err := view.decodePage(page)
		if err != nil {
			return nil, fmt.Errorf("cannot read Parquet %s: %w", key, err)
		}
		view.cachedKey, view.cached = key, data
	}
	return driverlib.SliceRange(view.cached, offset, length), nil
}

func (view *fileView) decodePage(page rowPage) (data []byte, err error) {
	defer catchParquetError("decoding Parquet rows", &err)
	group := view.file.RowGroups()[page.group]
	for index, chunk := range view.file.Metadata().RowGroups[page.group].Columns {
		if chunk.FilePath != "" {
			return nil, fmt.Errorf("column %d refers to external Parquet file %q", index+1, chunk.FilePath)
		}
		if page.start > 0 && chunk.OffsetIndexOffset != 0 {
			offset, length := chunk.OffsetIndexOffset, int64(chunk.OffsetIndexLength)
			if offset < 0 || length <= 0 || length > view.file.Size()-offset {
				return nil, fmt.Errorf("column %d offset index at %d with length %d lies outside the %d-byte file", index+1, offset, length, view.file.Size())
			}
			if _, err := group.ColumnChunks()[index].OffsetIndex(); err != nil {
				return nil, err
			}
		}
	}
	reader := group.Rows()
	defer func() {
		if closeErr := reader.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	if err := reader.SeekToRow(page.start); err != nil {
		return nil, err
	}
	var output bytes.Buffer
	var batch [32]parquet.Row
	for consumed := int64(0); consumed < page.count; {
		n, readErr := reader.ReadRows(batch[:min(int64(len(batch)), page.count-consumed)])
		for index, row := range batch[:n] {
			record, err := view.encoder.encodeRow(row)
			if err != nil {
				return nil, fmt.Errorf("encoding row %d of row group %d: %w", page.start+consumed+int64(index)+1, page.group+1, err)
			}
			output.Write(record)
			output.WriteByte('\n')
		}
		consumed += int64(n)
		if readErr == io.EOF && consumed == page.count {
			break
		} else if readErr != nil {
			return nil, fmt.Errorf("decoded %d of %d requested rows: %w", consumed, page.count, readErr)
		} else if n == 0 {
			return nil, fmt.Errorf("decoded %d of %d requested rows: %w", consumed, page.count, io.ErrNoProgress)
		}
	}
	return output.Bytes(), nil
}
