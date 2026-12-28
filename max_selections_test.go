package graphql_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	graphql "github.com/graph-gophers/graphql-go"
)

func fragmentChainQuery(operation, typeName, field string, n int) string {
	q := fmt.Sprintf("%s { ...f%d } fragment f0 on %s { %s }", operation, n, typeName, field)
	for i := 1; i <= n; i++ {
		q += fmt.Sprintf(" fragment f%d on %s { ...f%d ...f%d }", i, typeName, i-1, i-1)
	}
	return q
}

func TestMaxSelections(t *testing.T) {
	const sdl = "schema { query: Query } type Query { hello: String! }"

	for _, tc := range []struct {
		name     string
		opts     []graphql.SchemaOpt
		chain    int
		exceeded bool
	}{
		{name: "below default", chain: 4},
		{name: "above default", chain: 17, exceeded: true},
		{name: "custom limit", opts: []graphql.SchemaOpt{graphql.MaxSelections(10)}, chain: 4, exceeded: true},
		{name: "negative selects the default", opts: []graphql.SchemaOpt{graphql.MaxSelections(-1)}, chain: 17, exceeded: true},
		{name: "raised limit", opts: []graphql.SchemaOpt{graphql.MaxSelections(math.MaxInt)}, chain: 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := graphql.MustParseSchema(sdl, &helloWorldResolver1{}, tc.opts...)
			resp := s.Exec(context.Background(), fragmentChainQuery("query", "Query", "hello", tc.chain), "", nil)
			if !tc.exceeded {
				if len(resp.Errors) != 0 {
					t.Fatalf("unexpected errors: %v", resp.Errors)
				}
				return
			}
			if len(resp.Errors) != 1 || !errors.Is(resp.Errors[0], graphql.ErrTooManySelections) {
				t.Fatalf("expected a selection limit error, got: %v", resp.Errors)
			}
		})
	}
}

func TestSelectionErrorLimit(t *testing.T) {
	s := graphql.MustParseSchema("schema { query: Query } type Query { hello: String! }", &helloWorldResolver1{})
	vars := map[string]interface{}{"v": "invalid"}

	for _, tc := range []struct{ fields, errs int }{{20, 20}, {21, 1}} {
		q := "query($v: Boolean!) {"
		for i := 0; i < tc.fields; i++ {
			q += fmt.Sprintf(" a%d: hello @include(if: $v)", i)
		}
		resp := s.Exec(context.Background(), q+" }", "", vars)
		if len(resp.Errors) != tc.errs {
			t.Fatalf("%d fields: expected %d errors, got %d", tc.fields, tc.errs, len(resp.Errors))
		}
	}
}

func TestMaxSelectionsSubscription(t *testing.T) {
	const sdl = `
		schema { query: Query subscription: Subscription }
		type Query { hello: String! }
		type Subscription { helloSaid: HelloSaidEvent! }
		type HelloSaidEvent { msg: String! }
	`
	s := graphql.MustParseSchema(sdl, &rootResolver{helloSaidResolver: &helloSaidResolver{upstream: closedUpstream()}}, graphql.MaxSelections(5))

	c, err := s.Subscribe(context.Background(), fragmentChainQuery("subscription", "Subscription", "helloSaid { msg }", 3), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp := (<-c).(*graphql.Response)
	if len(resp.Errors) != 1 || !errors.Is(resp.Errors[0], graphql.ErrTooManySelections) {
		t.Fatalf("expected a selection limit error, got: %v", resp.Errors)
	}

	s = graphql.MustParseSchema(sdl, &rootResolver{helloSaidResolver: &helloSaidResolver{upstream: closedUpstream()}})
	q := "subscription($v: Boolean!) { helloSaid {"
	for i := 0; i < 21; i++ {
		q += fmt.Sprintf(" a%d: msg @include(if: $v)", i)
	}
	c, err = s.Subscribe(context.Background(), q+" } }", "", map[string]interface{}{"v": "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	if resp := (<-c).(*graphql.Response); len(resp.Errors) != 1 || !strings.Contains(resp.Errors[0].Message, "stopped after 20 errors") {
		t.Fatalf("expected only the error that stopped the selection, got: %v", resp.Errors)
	}
}

type listArgResolver struct{}

func (*listArgResolver) Hello(struct{ List []int32 }) string { return "hi" }

func TestMaxSelectionsCountsRepeatedArguments(t *testing.T) {
	s := graphql.MustParseSchema("schema { query: Query } type Query { hello(list: [Int!]!): String! }", &listArgResolver{}, graphql.MaxSelections(1000))
	vars := map[string]interface{}{"list": make([]interface{}, 200)}
	for i := range vars["list"].([]interface{}) {
		vars["list"].([]interface{})[i] = int32(1)
	}
	literal := "[" + strings.Repeat("1 ", 200) + "]"

	for _, tc := range []struct {
		name, operation, list string
		chain                 int
		exceeded              bool
	}{
		{name: "one copy", operation: "query", list: literal},
		{name: "few copies", operation: "query", list: literal, chain: 2},
		{name: "many copies", operation: "query", list: literal, chain: 3, exceeded: true},
		{name: "many copies of a variable", operation: "query($list: [Int!]!)", list: "$list", chain: 3, exceeded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := s.Exec(context.Background(), fragmentChainQuery(tc.operation, "Query", "hello(list: "+tc.list+")", tc.chain), "", vars)
			if !tc.exceeded {
				if len(resp.Errors) != 0 {
					t.Fatalf("unexpected errors: %v", resp.Errors)
				}
				return
			}
			if len(resp.Errors) != 1 || !errors.Is(resp.Errors[0], graphql.ErrTooManySelections) {
				t.Fatalf("expected a selection limit error, got: %v", resp.Errors)
			}
		})
	}
}

type variableArgResolver struct{ listArgResolver }

func (*variableArgResolver) Find(struct{ Filter struct{ A, B []int32 } }) string { return "hi" }

func TestMaxSelectionsCountsReusedVariables(t *testing.T) {
	const sdl = `
		schema { query: Query }
		type Query { hello(list: [Int!]!): String! find(filter: Filter!): String! }
		input Filter { a: [Int!]! b: [Int!]! }
	`
	s := graphql.MustParseSchema(sdl, &variableArgResolver{}, graphql.MaxSelections(1000))
	list := make([]interface{}, 300)
	for i := range list {
		list[i] = int32(1)
	}

	for _, tc := range []struct {
		name, selections string
		exceeded         bool
	}{
		{name: "one use", selections: "a: hello(list: $list)"},
		{name: "few uses", selections: "a: hello(list: $list) b: hello(list: $list)"},
		{name: "many uses", selections: "a: hello(list: $list) b: hello(list: $list) c: hello(list: $list) d: hello(list: $list) e: hello(list: $list)", exceeded: true},
		{name: "many uses inside input objects", selections: "a: find(filter: {a: $list, b: $list}) b: find(filter: {a: $list, b: $list}) c: hello(list: $list)", exceeded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := s.Exec(context.Background(), "query($list: [Int!]!) { "+tc.selections+" }", "", map[string]interface{}{"list": list})
			if !tc.exceeded {
				if len(resp.Errors) != 0 {
					t.Fatalf("unexpected errors: %v", resp.Errors)
				}
				return
			}
			if len(resp.Errors) != 1 || !errors.Is(resp.Errors[0], graphql.ErrTooManySelections) {
				t.Fatalf("expected a selection limit error, got: %v", resp.Errors)
			}
		})
	}
}
