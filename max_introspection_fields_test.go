package graphql_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	graphql "github.com/graph-gophers/graphql-go"
	"github.com/graph-gophers/graphql-go/example/starwars"
)

func nestedIntrospectionQuery(depth int) string {
	return "{ __schema { types { " + strings.Repeat("fields { type { ", depth) + "name" + strings.Repeat(" } }", depth) + " } } }"
}

func TestMaxIntrospectionFields(t *testing.T) {
	const sdl = "schema { query: Query } type Query { hello: String! }"

	for _, tc := range []struct {
		name     string
		opts     []graphql.SchemaOpt
		query    string
		exceeded bool
	}{
		{name: "below default", query: nestedIntrospectionQuery(3)},
		{name: "above default", query: strings.Replace(fragmentChainQuery("{ __schema { types", "__Type", "name", 15), " } ", " } } } ", 1), exceeded: true},
		{name: "custom limit", opts: []graphql.SchemaOpt{graphql.MaxIntrospectionFields(10)}, query: nestedIntrospectionQuery(1), exceeded: true},
		{name: "raised limit", opts: []graphql.SchemaOpt{graphql.MaxIntrospectionFields(math.MaxInt)}, query: nestedIntrospectionQuery(3)},
		{name: "long string", opts: []graphql.SchemaOpt{graphql.MaxIntrospectionFields(10)}, query: `{ __type(name: "String") { description } }`},
		{name: "many long strings", opts: []graphql.SchemaOpt{graphql.MaxIntrospectionFields(10)}, query: `{ __type(name: "String") { a: description b: description c: description d: description } }`, exceeded: true},
		{name: "list items", opts: []graphql.SchemaOpt{graphql.MaxIntrospectionFields(10)}, query: "{ __schema { types { name @skip(if: true) } } }", exceeded: true},
		{name: "long alias", opts: []graphql.SchemaOpt{graphql.MaxIntrospectionFields(10)}, query: "{ __schema { queryType { " + strings.Repeat("a", 1000) + ": name } } }", exceeded: true},
		{name: "root fields", opts: []graphql.SchemaOpt{graphql.MaxIntrospectionFields(2)}, query: `{ a: __type(name: "None") { name } b: __type(name: "None") { name } c: __type(name: "None") { name } }`, exceeded: true},
		{name: "after another field", opts: []graphql.SchemaOpt{graphql.MaxIntrospectionFields(4)}, query: "{ hello __schema { __schema { __typename } a: __typename b: __typename c: __typename } }", exceeded: true},
		{name: "other fields do not count", opts: []graphql.SchemaOpt{graphql.MaxIntrospectionFields(1)}, query: "{ a: hello b: hello c: __typename d: __typename }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := graphql.MustParseSchema(sdl, &helloWorldResolver1{}, tc.opts...)
			resp := s.Exec(context.Background(), tc.query, "", nil)
			if !tc.exceeded {
				if len(resp.Errors) != 0 {
					t.Fatalf("unexpected errors: %v", resp.Errors)
				}
				return
			}
			if len(resp.Errors) != 1 || !errors.Is(resp.Errors[0], graphql.ErrTooManyIntrospectionFields) {
				t.Fatalf("expected an introspection limit error, got: %v", resp.Errors)
			}
			if string(resp.Data) != "null" {
				t.Fatalf("expected no data, got %d bytes", len(resp.Data))
			}
		})
	}
}

func TestMaxIntrospectionFieldsInsideTypeCondition(t *testing.T) {
	s := graphql.MustParseSchema(starwars.Schema, &starwars.Resolver{}, graphql.MaxIntrospectionFields(2))
	const selections = ` { ... on Droid { a: __type(name: "None") { name } b: __type(name: "None") { name } c: __type(name: "None") { name } } } }`

	resp := s.Exec(context.Background(), "{ hero"+selections, "", nil)
	if len(resp.Errors) != 1 || !errors.Is(resp.Errors[0], graphql.ErrTooManyIntrospectionFields) {
		t.Fatalf("expected an introspection limit error, got: %v", resp.Errors)
	}

	resp = s.Exec(context.Background(), "{ hero(episode: EMPIRE)"+selections, "", nil)
	if len(resp.Errors) != 0 {
		t.Fatalf("a type condition that does not match should not count, got: %v", resp.Errors)
	}
}

type countingResolver struct{ calls int }

func (r *countingResolver) Change() bool { r.calls++; return true }

func TestMaxIntrospectionFieldsStopsLaterMutations(t *testing.T) {
	const sdl = "schema { query: Query mutation: Mutation } type Query { change: Boolean! } type Mutation { change: Boolean! }"
	r := &countingResolver{}
	s := graphql.MustParseSchema(sdl, r, graphql.MaxIntrospectionFields(1))
	resp := s.Exec(context.Background(), "mutation { __schema { __typename } change }", "", nil)
	if len(resp.Errors) != 1 || !errors.Is(resp.Errors[0], graphql.ErrTooManyIntrospectionFields) {
		t.Fatalf("expected an introspection limit error, got: %v", resp.Errors)
	}
	if r.calls != 0 {
		t.Fatalf("expected no call after the limit, got %d", r.calls)
	}
}

func TestToJSONIgnoresMaxIntrospectionFields(t *testing.T) {
	s := graphql.MustParseSchema("schema { query: Query } type Query { hello: String! }", &helloWorldResolver1{}, graphql.MaxIntrospectionFields(1))
	if _, err := s.ToJSON(); err != nil {
		t.Fatal(err)
	}
}
