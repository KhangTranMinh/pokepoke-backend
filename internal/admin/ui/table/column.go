// Package table is the columns, filters and paging of the tables of /admin.
package table

// Column is a table column: its header and a plain-English explanation, shown
// as the header's tooltip and in the legend under the table.
type Column struct{ Name, Help string }
