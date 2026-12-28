package graphql_test

import (
	"strings"
	"testing"

	graphql "github.com/graph-gophers/graphql-go"
)

func TestValidationErrorLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
		rule  string
	}{
		{name: "unknown fields", query: "{ root { " + strings.Repeat("a b ", 60) + "} }", rule: "FieldsOnCorrectType"},
		{name: "undefined variables", query: "query A { ...F } query B { ...F } fragment F on Query { thing(ids: [" + strings.Repeat("$v ", 60) + "]) { id } }", rule: "NoUndefinedVariables"},
		{name: "unknown variable types", query: "query A(" + strings.Repeat("$v: X ", 60) + ") { root { id } }", rule: "KnownTypeNames"},
		{name: "unused variables after undefined variables", query: "query A(" + strings.Repeat("$u: ID ", 60) + ") { thing(ids: [" + strings.Repeat("$v ", 60) + "]) { id } }", rule: "NoUndefinedVariables"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := graphql.MustParseSchema("schema { query: Query } type Query { root: Thing thing(ids: [ID]): Thing } type Thing { id: ID! }", nil)
			errs := s.Validate(tc.query)
			if len(errs) != 101 {
				t.Fatalf("expected 100 errors and the limit error, got %d", len(errs))
			}
			found := false
			for _, err := range errs[:100] {
				found = found || err.Rule == tc.rule
			}
			if !found {
				t.Fatalf("expected a %s error, got: %v", tc.rule, errs)
			}
			if errs[100].Rule != "MaxValidationErrors" {
				t.Fatalf("expected the limit error last, got: %v", errs[100])
			}
		})
	}
}
