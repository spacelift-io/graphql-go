package query

import (
	"strings"
	"testing"

	"github.com/graph-gophers/graphql-go/internal/common"
)

func TestParseNestingDepth(t *testing.T) {
	nest := func(prefix, open, inner, end, suffix string) func(int) string {
		return func(depth int) string {
			return prefix + strings.Repeat(open, depth) + inner + strings.Repeat(end, depth) + suffix
		}
	}
	tests := map[string]struct {
		query func(int) string
		outer int
	}{
		"selection set":      {query: nest("", "{f", "", "}", "")},
		"inline fragment":    {query: nest("{", "...{", "f", "}", "}"), outer: 1},
		"list literal":       {query: nest("{f(a:", "[", "1", "]", ")}"), outer: 1},
		"object literal":     {query: nest("{f(a:", "{a:", "1", "}", ")}"), outer: 1},
		"list type":          {query: nest("query($a:", "[", "ID", "]", "){f}")},
		"directive argument": {query: nest("{f", "@d(a:1", "", ")", "}"), outer: 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(tt.query(common.MaxParserDepth - tt.outer)); err != nil {
				t.Fatalf("at the limit: %s", err)
			}
			_, err := Parse(tt.query(common.MaxParserDepth - tt.outer + 1))
			if err == nil || !strings.Contains(err.Message, "maximum nesting depth exceeded") {
				t.Fatalf("above the limit: %v", err)
			}
		})
	}
}
