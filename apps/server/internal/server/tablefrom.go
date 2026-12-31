package server

import (
	"fmt"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// TableFromRows creates a table of text columns from a header and rows, in one transaction (a
// CSV file or a Google Sheet). Blank headers become "Column N" and repeated ones get " (2)".
func (d *Ops) TableFromRows(name string, header []string, data [][]string) (core.Table, error) {
	var t core.Table
	err := d.Store.Tx(func(tx *store.Store) error {
		var err error
		if t, err = tx.CreateTable(name); err != nil {
			return err
		}
		names := columnNames(header, data)
		cols := make([]core.Column, len(names))
		for i, n := range names {
			if cols[i], err = tx.AddColumn(t.ID, n, core.ColumnConfig{Type: "text"}); err != nil {
				return err
			}
		}
		cells := make([]map[string]core.Cell, len(data))
		for ri, row := range data {
			cells[ri] = map[string]core.Cell{}
			for i, col := range cols {
				if i < len(row) {
					if v := strings.TrimSpace(row[i]); v != "" {
						cells[ri][col.ID] = core.Text(v)
					}
				}
			}
		}
		_, err = tx.AddRows(t.ID, cells)
		return err
	})
	if err != nil {
		return core.Table{}, err
	}
	n := len(data)
	t.RowCount = &n
	return t, nil
}

// columnNames is the columns a table made from header and data gets. Rows can be wider than the
// header (Google drops a header's empty cells at its end): every column with data gets one, named
// "Column N" when its header is empty, and a repeated name gets " (2)", " (3)"...
func columnNames(header []string, data [][]string) []string {
	header = append([]string(nil), header...)
	for _, row := range data {
		for len(header) < len(row) {
			header = append(header, "")
		}
	}
	seen := map[string]int{}
	names := make([]string, len(header))
	for i, h := range header {
		n := strings.TrimSpace(h)
		if n == "" {
			n = fmt.Sprintf("Column %d", i+1)
		}
		k := strings.ToLower(n)
		count := seen[k]
		seen[k] = count + 1
		if count > 0 {
			n = fmt.Sprintf("%s (%d)", n, count+1)
		}
		names[i] = n
	}
	return names
}
