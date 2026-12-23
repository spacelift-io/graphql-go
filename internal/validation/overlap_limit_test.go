package validation

import (
	"fmt"
	"strings"
	"testing"

	"github.com/graph-gophers/graphql-go/ast"
	"github.com/graph-gophers/graphql-go/internal/query"
)

func validateOverlapUntilAborted(c *context, a, b ast.Selection) {
	defer func() {
		if c.aborted {
			recover()
		}
	}()
	c.validateOverlap(a, b, nil, nil)
}

func TestOverlapLimitStopsNestedComparisons(t *testing.T) {
	var children strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&children, "f%d: id ", i)
	}

	doc, err := query.Parse(fmt.Sprintf("{ root { x: child { %s } x: child { %s } } }", children.String(), children.String()))
	if err != nil {
		t.Fatal(err)
	}
	root := doc.Operations[0].Selections[0].(*ast.Field)
	c := newContext(nil, doc, 0, 0, 1)
	validateOverlapUntilAborted(c, root.SelectionSet[0], root.SelectionSet[1])

	if !c.aborted || c.overlapPairsObserved != 1 || len(c.overlapValidated) != 2 {
		t.Fatalf("limit hit=%v, comparisons=%d, cached pairs=%d", c.aborted, c.overlapPairsObserved, len(c.overlapValidated))
	}
	if len(c.errs) != 1 || c.errs[0].Rule != "OverlapValidationLimitExceeded" {
		t.Fatalf("expected overlap limit error, got %v", c.errs)
	}
}

func TestOverlapLimitCountsRepeatedComparisons(t *testing.T) {
	doc, err := query.Parse("{ id id }")
	if err != nil {
		t.Fatal(err)
	}
	a, b := doc.Operations[0].Selections[0], doc.Operations[0].Selections[1]
	c := newContext(nil, doc, 0, 0, 1)
	validateOverlapUntilAborted(c, a, b)
	validateOverlapUntilAborted(c, a, b)
	if !c.aborted || c.overlapPairsObserved != 1 {
		t.Fatalf("limit hit=%v, comparisons=%d", c.aborted, c.overlapPairsObserved)
	}
}
