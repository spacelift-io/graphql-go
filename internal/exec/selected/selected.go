package selected

import (
	"context"
	stderrors "errors"
	"fmt"
	"reflect"
	"sync"

	"github.com/graph-gophers/graphql-go/ast"
	"github.com/graph-gophers/graphql-go/errors"
	"github.com/graph-gophers/graphql-go/internal/exec/packer"
	"github.com/graph-gophers/graphql-go/internal/exec/resolvable"
	"github.com/graph-gophers/graphql-go/internal/query"
	"github.com/graph-gophers/graphql-go/introspection"
)

type Request struct {
	Schema             *ast.Schema
	Doc                *ast.ExecutableDefinition
	Vars               map[string]interface{}
	Mu                 sync.Mutex
	Errs               []*errors.QueryError
	AllowIntrospection bool

	// MaxSelections caps the number of selections processed while flattening
	// the operation. Zero or a negative value means DefaultMaxSelections.
	MaxSelections int

	expanded int
	argCosts map[*ast.Field]int
	varCosts map[string]int
}

// DefaultMaxSelections bounds the number of selections processed while
// flattening one operation.
const DefaultMaxSelections = 100_000

// ErrTooManySelections is wrapped by the error returned when an operation
// expands to more selections than allowed.
var ErrTooManySelections = stderrors.New("too many selections")

// maxSelectionErrors matches upstream's limit on variable validation errors.
const maxSelectionErrors = 20

type selectionLimitPanic struct{}

type selectionErrorLimitPanic struct{}

func (r *Request) limit() int {
	if r.MaxSelections <= 0 {
		return DefaultMaxSelections
	}
	return r.MaxSelections
}

func (r *Request) countSelection() {
	r.count(1)
}

func (r *Request) count(n int) {
	r.expanded += n
	if r.expanded > r.limit() {
		panic(selectionLimitPanic{})
	}
}

// deserializeArgs counts the size of the arguments when a fragment repeats the field,
// and the size of a variable each time it is used again.
// Each copy gets its own arguments because resolvers may modify them.
func (r *Request) deserializeArgs(field *ast.Field) map[string]interface{} {
	args := make(map[string]interface{})
	if len(field.Arguments) == 0 {
		return args
	}
	for _, arg := range field.Arguments {
		args[arg.Name.Name] = arg.Value.Deserialize(r.Vars)
	}
	if r.argCosts == nil {
		r.argCosts = make(map[*ast.Field]int)
	}
	cost, repeated := r.argCosts[field]
	if !repeated {
		for _, arg := range field.Arguments {
			r.countReusedVariables(arg.Value)
		}
	} else if cost == 0 {
		cost = argCost(args)
	}
	r.argCosts[field] = cost
	r.count(cost)
	return args
}

func (r *Request) countReusedVariables(value ast.Value) {
	switch value := value.(type) {
	case *ast.Variable:
		cost, reused := r.varCosts[value.Name]
		if reused && cost == 0 {
			cost = argCost(r.Vars[value.Name])
		}
		if r.varCosts == nil {
			r.varCosts = make(map[string]int)
		}
		r.varCosts[value.Name] = cost
		r.count(cost)
	case *ast.ListValue:
		for _, v := range value.Values {
			r.countReusedVariables(v)
		}
	case *ast.ObjectValue:
		for _, f := range value.Fields {
			r.countReusedVariables(f.Value)
		}
	}
}

func argCost(value interface{}) int {
	cost := 1
	switch value := value.(type) {
	case map[string]interface{}:
		for _, v := range value {
			cost += argCost(v)
		}
	case []interface{}:
		for _, v := range value {
			cost += argCost(v)
		}
	case string:
		cost += len(value) / 64
	}
	return cost
}

func (r *Request) AddError(err *errors.QueryError) {
	r.Mu.Lock()
	r.Errs = append(r.Errs, err)
	r.Mu.Unlock()
}

func (r *Request) addSelectionError(err error) {
	if len(r.Errs) >= maxSelectionErrors {
		panic(selectionErrorLimitPanic{})
	}
	r.AddError(errors.Errorf("%s", err))
}

func ApplyOperation(r *Request, s *resolvable.Schema, op *ast.OperationDefinition) (sels []Selection, err *errors.QueryError) {
	defer func() {
		switch v := recover().(type) {
		case nil:
		case selectionLimitPanic:
			sels, err = nil, &errors.QueryError{
				Err:     ErrTooManySelections,
				Message: fmt.Sprintf("query expands to too many selections (limit %d)", r.limit()),
			}
		case selectionErrorLimitPanic:
			sels, err = nil, errors.Errorf("%s (stopped after %d errors)", r.Errs[0].Message, maxSelectionErrors)
			err.Err = r.Errs[0].Err
		default:
			panic(v)
		}
	}()
	var obj *resolvable.Object
	switch op.Type {
	case query.Query:
		obj = s.Query.(*resolvable.Object)
	case query.Mutation:
		obj = s.Mutation.(*resolvable.Object)
	case query.Subscription:
		obj = s.Subscription.(*resolvable.Object)
	}
	return applySelectionSet(r, s, obj, op.Selections), nil
}

type Selection interface {
	isSelection()
}

type SchemaField struct {
	resolvable.Field
	Alias       string
	Args        map[string]interface{}
	PackedArgs  reflect.Value
	Sels        []Selection
	Async       bool
	FixedResult reflect.Value
}

func (f *SchemaField) Resolve(ctx context.Context, resolver reflect.Value) (output interface{}, err error) {
	var args interface{}

	if f.ArgsPacker != nil {
		args = f.PackedArgs.Interface()
	}

	return f.Field.Resolve(ctx, resolver, args)
}

type TypeAssertion struct {
	resolvable.TypeAssertion
	Sels []Selection
}

type TypenameField struct {
	resolvable.Object
	Alias string
}

func (*SchemaField) isSelection()   {}
func (*TypeAssertion) isSelection() {}
func (*TypenameField) isSelection() {}

func applySelectionSet(r *Request, s *resolvable.Schema, e *resolvable.Object, sels []ast.Selection) (flattenedSels []Selection) {
	for _, sel := range sels {
		r.countSelection()
		switch sel := sel.(type) {
		case *ast.Field:
			field := sel
			if skipByDirective(r, field.Directives) {
				continue
			}

			switch field.Name.Name {
			case "__typename":
				// __typename is available even though r.AllowIntrospection == false
				// because it is necessary when using union types and interfaces: https://graphql.org/learn/schema/#union-types
				flattenedSels = append(flattenedSels, &TypenameField{
					Object: *e,
					Alias:  field.Alias.Name,
				})

			case "__schema":
				if r.AllowIntrospection {
					flattenedSels = append(flattenedSels, &SchemaField{
						Field:       s.Meta.FieldSchema,
						Alias:       field.Alias.Name,
						Sels:        applySelectionSet(r, s, s.Meta.Schema, field.SelectionSet),
						Async:       true,
						FixedResult: reflect.ValueOf(introspection.WrapSchema(r.Schema)),
					})
				}

			case "__type":
				if r.AllowIntrospection {
					p := packer.ValuePacker{ValueType: reflect.TypeOf("")}
					v, err := p.Pack(r.deserializeArgs(field)["name"])
					if err != nil {
						r.addSelectionError(err)
						return nil
					}

					var resolvedType *introspection.Type
					t, ok := r.Schema.Types[v.String()]
					if ok {
						resolvedType = introspection.WrapType(t)
					}

					flattenedSels = append(flattenedSels, &SchemaField{
						Field:       s.Meta.FieldType,
						Alias:       field.Alias.Name,
						Sels:        applySelectionSet(r, s, s.Meta.Type, field.SelectionSet),
						Async:       true,
						FixedResult: reflect.ValueOf(resolvedType),
					})
				}

			case "_service":
				if r.AllowIntrospection {
					flattenedSels = append(flattenedSels, &SchemaField{
						Field:       s.Meta.FieldService,
						Alias:       field.Alias.Name,
						Sels:        applySelectionSet(r, s, s.Meta.Service, field.SelectionSet),
						Async:       true,
						FixedResult: reflect.ValueOf(introspection.WrapService(r.Schema)),
					})
				}

			default:
				fe := e.Fields[field.Name.Name]

				var args map[string]interface{}
				var packedArgs reflect.Value
				if fe.ArgsPacker != nil {
					args = r.deserializeArgs(field)
					var err error
					packedArgs, err = fe.ArgsPacker.Pack(args)
					if err != nil {
						r.addSelectionError(err)
						return
					}
				}

				fieldSels := applyField(r, s, fe.ValueExec, field.SelectionSet)
				flattenedSels = append(flattenedSels, &SchemaField{
					Field:      *fe,
					Alias:      field.Alias.Name,
					Args:       args,
					PackedArgs: packedArgs,
					Sels:       fieldSels,
					Async:      fe.HasContext || fe.ArgsPacker != nil || len(fe.Visitors.Interceptors) > 0 || fe.HasError || HasAsyncSel(fieldSels),
				})
			}

		case *ast.InlineFragment:
			frag := sel
			if skipByDirective(r, frag.Directives) {
				continue
			}
			flattenedSels = append(flattenedSels, applyFragment(r, s, e, &frag.Fragment)...)

		case *ast.FragmentSpread:
			spread := sel
			if skipByDirective(r, spread.Directives) {
				continue
			}
			flattenedSels = append(flattenedSels, applyFragment(r, s, e, &r.Doc.Fragments.Get(spread.Name.Name).Fragment)...)

		default:
			panic("invalid type")
		}
	}
	return
}

func applyFragment(r *Request, s *resolvable.Schema, e *resolvable.Object, frag *ast.Fragment) []Selection {
	if frag.On.Name != e.Name {
		t := r.Schema.Resolve(frag.On.Name)
		face, ok := t.(*ast.InterfaceTypeDefinition)
		if !ok && frag.On.Name != "" {
			a, ok2 := e.TypeAssertions[frag.On.Name]
			if !ok2 {
				panic(fmt.Errorf("%q does not implement %q", frag.On, e.Name)) // TODO proper error handling
			}

			return []Selection{&TypeAssertion{
				TypeAssertion: *a,
				Sels:          applySelectionSet(r, s, a.TypeExec.(*resolvable.Object), frag.Selections),
			}}
		}
		// check if the fragment is on an interface which the current resolvable type implements
		// see the second test in [TestFragments] in the graphql_test.go file.
		if _, found := e.Interfaces[frag.On.Name]; found {
			return applyInterfaceFragment(r, s, e, frag)
		}
		if ok && len(face.PossibleTypes) > 0 {
			sels := []Selection{}
			for _, t := range face.PossibleTypes {
				if t.Name == e.Name {
					return applySelectionSet(r, s, e, frag.Selections)
				}

				if a, ok := e.TypeAssertions[t.Name]; ok {
					sels = append(sels, &TypeAssertion{
						TypeAssertion: *a,
						Sels:          applySelectionSet(r, s, a.TypeExec.(*resolvable.Object), frag.Selections),
					})
				}
			}
			if len(sels) == 0 {
				panic(fmt.Errorf("%q does not implement %q", e.Name, frag.On)) // TODO proper error handling
			}
			return sels
		}
	}
	return applySelectionSet(r, s, e, frag.Selections)
}

func applyInterfaceFragment(r *Request, s *resolvable.Schema, e *resolvable.Object, frag *ast.Fragment) []Selection {
	// if the fragment is on an interface the object type implements, then filter out
	// selections for any fragments that don't match this type.
	var sels []ast.Selection
	for _, sel := range frag.Selections {
		switch sel := sel.(type) {
		case *ast.Field:
			sels = append(sels, sel)
		case *ast.InlineFragment:
			if sel.On.Name != e.Name {
				if _, ok := e.Interfaces[sel.On.Name]; !ok {
					r.countSelection()
					continue
				}
			}
			sels = append(sels, sel)
		case *ast.FragmentSpread:
			f := &r.Doc.Fragments.Get(sel.Name.Name).Fragment
			if f.On.Name != e.Name {
				if _, ok := e.Interfaces[f.On.Name]; !ok {
					r.countSelection()
					continue
				}
			}
			sels = append(sels, sel)
		}
	}
	return applySelectionSet(r, s, e, sels)
}

func applyField(r *Request, s *resolvable.Schema, e resolvable.Resolvable, sels []ast.Selection) []Selection {
	switch e := e.(type) {
	case *resolvable.Object:
		return applySelectionSet(r, s, e, sels)
	case *resolvable.List:
		return applyField(r, s, e.Elem, sels)
	case *resolvable.Scalar:
		return nil
	default:
		panic("unreachable")
	}
}

func skipByDirective(r *Request, directives ast.DirectiveList) bool {
	if d := directives.Get("skip"); d != nil {
		p := packer.ValuePacker{ValueType: reflect.TypeOf(false)}
		v, err := p.Pack(d.Arguments.MustGet("if").Deserialize(r.Vars))
		if err != nil {
			r.addSelectionError(err)
		}
		if err == nil && v.Bool() {
			return true
		}
	}

	if d := directives.Get("include"); d != nil {
		p := packer.ValuePacker{ValueType: reflect.TypeOf(false)}
		v, err := p.Pack(d.Arguments.MustGet("if").Deserialize(r.Vars))
		if err != nil {
			r.addSelectionError(err)
		}
		if err == nil && !v.Bool() {
			return true
		}
	}

	return false
}

func HasAsyncSel(sels []Selection) bool {
	for _, sel := range sels {
		switch sel := sel.(type) {
		case *SchemaField:
			if sel.Async {
				return true
			}
		case *TypeAssertion:
			if HasAsyncSel(sel.Sels) {
				return true
			}
		case *TypenameField:
			// sync
		default:
			panic("unreachable")
		}
	}
	return false
}
