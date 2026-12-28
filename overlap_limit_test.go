package graphql_test

import (
	"math"
	"strings"
	"testing"

	graphql "github.com/graph-gophers/graphql-go"
)

const overlapLimitSchema = `schema { query: Query } type Query { root: Thing } type Thing { id: ID! name: String }`

func TestOverlapValidationLimit(t *testing.T) {
	// 316 fields of each name make 99,540 comparisons, 317 make 100,172.
	belowDefault := "{ root { " + strings.Repeat("id name ", 316) + "} }"
	aboveDefault := "{ root { " + strings.Repeat("id name ", 317) + "} }"

	for _, tc := range []struct {
		name     string
		opts     []graphql.SchemaOpt
		query    string
		exceeded bool
	}{
		{name: "at limit", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(3)}, query: "{ root { id id id } }"},
		{name: "above limit", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(2)}, query: "{ root { id id id } }", exceeded: true},
		{name: "different response names are not compared", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(1)}, query: "{ root { a: id b: id c: id d: name } }"},
		{name: "different response names in repeated fields are not compared", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(3)}, query: "{ root { a: id b: id } root { a: id b: id } }"},
		{name: "subfields without a match", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(2)}, query: "{ root { a: id b: id } root { c: id d: id } }", exceeded: true},
		{name: "inline fragments", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(3)}, query: "{ root { ... { id name } ... { id name } } }", exceeded: true},
		{name: "fragment definition", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(1)}, query: "{ root { ...F } } fragment F on Thing { id id id }", exceeded: true},
		{name: "shared across operations", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(1)}, query: "query A { root { id id } } query B { root { id id } }", exceeded: true},
		{name: "below default", query: belowDefault},
		{name: "above default", query: aboveDefault, exceeded: true},
		{name: "zero selects the default", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(0)}, query: aboveDefault, exceeded: true},
		{name: "negative selects the default", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(-1)}, query: aboveDefault, exceeded: true},
		{name: "raised limit", opts: []graphql.SchemaOpt{graphql.OverlapValidationLimit(math.MaxInt)}, query: aboveDefault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := graphql.MustParseSchema(overlapLimitSchema, nil, tc.opts...).Validate(tc.query)
			if !tc.exceeded {
				if len(errs) != 0 {
					t.Fatalf("unexpected validation errors: %v", errs)
				}
				return
			}
			if len(errs) != 1 || errs[0].Rule != "OverlapValidationLimitExceeded" {
				t.Fatalf("expected overlap limit error, got %v", errs)
			}
		})
	}
}
