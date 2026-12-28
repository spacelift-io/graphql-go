package graphql_test

import (
	"testing"

	graphql "github.com/graph-gophers/graphql-go"
)

func TestSharedFragmentVariables(t *testing.T) {
	s := graphql.MustParseSchema("schema { query: Query } type Query { thing(id: ID): String }", nil)

	vars := map[string]interface{}{"v": "1"}

	if errs := s.ValidateWithVariables("query A($v: ID!) { ...F } query B($v: ID) { ...F } fragment F on Query { thing(id: $v) }", vars); len(errs) != 0 {
		t.Fatalf("both types fit the argument, got: %v", errs)
	}

	errs := s.ValidateWithVariables("query A($v: ID!) { ...F } query B($v: Int) { ...F } fragment F on Query { thing(id: $v) }", vars)
	if len(errs) != 1 || errs[0].Rule != "VariablesInAllowedPosition" {
		t.Fatalf("expected one error for operation B, got: %v", errs)
	}
}
