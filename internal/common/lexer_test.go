package common_test

import (
	"testing"

	"github.com/graph-gophers/graphql-go/internal/common"
)

type consumeTestCase struct {
	description           string
	definition            string
	expected              string // expected description
	failureExpected       bool
	useStringDescriptions bool
}

// Note that these tests stop as soon as they parse the comments, so even though the rest of the file will fail to parse sometimes, the tests still pass
var consumeTests = []consumeTestCase{{
	description: "no string descriptions allowed in old mode",
	definition: `

# Comment line 1
#Comment line 2
,,,,,, # Commas are insignificant
"New style comments"
type Hello {
	world: String!
}`,
	expected:              "Comment line 1\nComment line 2\nCommas are insignificant",
	useStringDescriptions: false,
}, {
	description: "simple string descriptions allowed in new mode",
	definition: `

# Comment line 1
#Comment line 2
,,,,,, # Commas are insignificant
"New style comments"
type Hello {
	world: String!
}`,
	expected:              "New style comments",
	useStringDescriptions: true,
}, {
	description: "comment after description works",
	definition: `

# Comment line 1
#Comment line 2
,,,,,, # Commas are insignificant
type Hello {
	world: String!
}`,
	expected:              "",
	useStringDescriptions: true,
}, {
	description: "triple quote descriptions allowed in new mode",
	definition: `

# Comment line 1
#Comment line 2
,,,,,, # Commas are insignificant
"""
New style comments
Another line
"""
type Hello {
	world: String!
}`,
	expected:              "New style comments\nAnother line",
	useStringDescriptions: true,
}}

func TestConsume(t *testing.T) {
	for _, test := range consumeTests {
		t.Run(test.description, func(t *testing.T) {
			lex := common.NewLexer(test.definition, test.useStringDescriptions)

			err := lex.CatchSyntaxError(func() { lex.ConsumeWhitespace() })
			if test.failureExpected {
				if err == nil {
					t.Fatalf("schema should have been invalid; comment: %s", lex.DescComment())
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
			}

			if test.expected != lex.DescComment() {
				t.Errorf("wrong description value:\nwant: %q\ngot : %q", test.expected, lex.DescComment())
			}
		})
	}
}

var multilineStringTests = []consumeTestCase{
	{
		description:           "Oneline strings are okay",
		definition:            `"Hello World"`,
		expected:              "",
		failureExpected:       false,
		useStringDescriptions: true,
	},
	{
		description: "Multiline strings are not allowed",
		definition: `"Hello
				 World"`,
		expected:              `graphql: syntax error: literal not terminated (line 1, column 1)`,
		failureExpected:       true,
		useStringDescriptions: true,
	},
}

func TestMultilineString(t *testing.T) {
	for _, test := range multilineStringTests {
		t.Run(test.description, func(t *testing.T) {
			lex := common.NewLexer(test.definition, test.useStringDescriptions)

			err := lex.CatchSyntaxError(func() { lex.ConsumeWhitespace() })
			if test.failureExpected && err == nil {
				t.Fatalf("Test '%s' should fail", test.description)
			} else if test.failureExpected && err != nil {
				if test.expected != err.Error() {
					t.Fatalf("Test '%s' failed with wrong error: '%s'. Error should be: '%s'", test.description, err.Error(), test.expected)
				}
			}

			if !test.failureExpected && err != nil {
				t.Fatalf("Test '%s' failed with error: '%s'", test.description, err.Error())
			}
		})
	}
}

func TestParseLiteralNumbers(t *testing.T) {
	for _, tc := range []struct {
		input string
		valid bool
	}{
		{"0", true}, {"-0", true}, {"0.123", true}, {"1e3", true}, {"-1.5e2", true},
		{"9223372036854775807", true}, {"-9223372036854775808", true}, {"1.7976931348623157e308", true},
		{"0x10", false}, {"0b11", false}, {"0o17", false}, {"1_0", false}, {"0x1p2", false}, {"01", false}, {"1.", false},
		{"9223372036854775808", true}, {"-9223372036854775809", true}, {"1e999", false}, {"-true", false}, {`-"text"`, false}, {"-]", false},
		{"- 1", false}, {"-,1", false}, {"-#\n1", false}, {"1true", false}, {"1.2false", false}, {"1_", false}, {"1.2.3", false}, {"[1,-2 3.5]", true},
	} {
		t.Run(tc.input, func(t *testing.T) {
			lex := common.NewLexer(tc.input, false)
			err := lex.CatchSyntaxError(func() {
				lex.ConsumeWhitespace()
				common.ParseLiteral(lex, false)
			})
			if (err == nil) != tc.valid {
				t.Fatalf("valid: %t, got error: %v", tc.valid, err)
			}
		})
	}
}
