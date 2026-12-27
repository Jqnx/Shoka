package database

import (
	"database/sql"
	"strings"

	sqlite3 "github.com/mattn/go-sqlite3"
)

const (
	sqliteDriverName    = "shoka_sqlite3"
	titleSortFunction   = "shoka_title_sort_key"
	titleSortGroupLimit = 6

	// titleSortNoise is the separator ASCII trimmed after a title's leading
	// bracketed group(s). Opening delimiters are kept so an unconsumed group
	// cannot be split into a malformed key; digits and letters are never trimmed.
	titleSortNoise = " \t\r\n!\"#$%&')*+,-./:;=>?@\\]^_`|~}"
)

func init() {
	sql.Register(sqliteDriverName, &sqlite3.SQLiteDriver{
		ConnectHook: func(conn *sqlite3.SQLiteConn) error {
			return conn.RegisterFunc(titleSortFunction, titleSortKey, true)
		},
	})
}

// titleSortExpr orders by titleSortKey, which strips up to
// titleSortGroupLimit leading "[...]" / "(...)" groups and separator
// punctuation between them so bracketed prefixes do not control title order.
func titleSortExpr(column string) string {
	return titleSortFunction + "(" + column + ")"
}

// titleSortKey strips up to titleSortGroupLimit leading "[...]" / "(...)"
// groups, including separator punctuation between them. Alphanumeric tokens
// and an unconsumed group beyond the limit stay intact.
func titleSortKey(title string) string {
	base := strings.TrimLeft(title, " ")

	hasGroup := (strings.HasPrefix(base, "[") && strings.Contains(base, "]")) ||
		(strings.HasPrefix(base, "(") && strings.Contains(base, ")"))
	if !hasGroup {
		return base
	}

	stripped := base

	for range titleSortGroupLimit {
		switch {
		case strings.HasPrefix(stripped, "["):
			end := strings.IndexByte(stripped, ']')
			if end < 0 {
				return stripped
			}

			stripped = strings.TrimLeft(stripped[end+1:], titleSortNoise)
		case strings.HasPrefix(stripped, "("):
			end := strings.IndexByte(stripped, ')')
			if end < 0 {
				return stripped
			}

			stripped = strings.TrimLeft(stripped[end+1:], titleSortNoise)
		default:
			return stripped
		}
	}

	return stripped
}
