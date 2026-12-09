package ql

import (
	"time"

	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testFields() FieldList {
	return FieldList{
		FieldSpec{Name: "a"},
		FieldSpec{Name: "b"},
		FieldSpec{Name: "c"},
		FieldSpec{Name: "d"},
	}
}

func TestParser_Grouping(t *testing.T) {
	cases := map[string]string{
		"a = 1":                                 `a = "1"`,
		"(a = 1)":                               `a = "1"`,
		"((a = 1))":                             `a = "1"`,
		"a=1":                                   `a = "1"`,
		"(a=1)":                                 `a = "1"`,
		"a = 1 AND b = 2":                       `(a = "1" AND b = "2")`,
		"a = 1 AND b = 2 OR c = 3":              `((a = "1" AND b = "2") OR c = "3")`,
		"a = 1 AND (b = 2 OR c = 3)":            `(a = "1" AND (b = "2" OR c = "3"))`,
		"a = 1 AND (b = 2 OR c = 3) OR d = 4":   `((a = "1" AND (b = "2" OR c = "3")) OR d = "4")`,
		"a=1 AND (b=2 OR c=3) OR d=4":           `((a = "1" AND (b = "2" OR c = "3")) OR d = "4")`,
		"(a = 1 OR b = 2) AND (c = 3 OR d = 4)": `((a = "1" OR b = "2") AND (c = "3" OR d = "4"))`,
		`a = "" AND b = 2`:                      `(a = "" AND b = "2")`,
		`(a = "") OR b = 2`:                     `(a = "" OR b = "2")`,
		`a = "hello world"`:                     `a = "hello world"`,
	}

	for query, expected := range cases {
		t.Run(query, func(t *testing.T) {
			res, err := NewParser(query, testFields()).Parse()
			require.NoError(t, err)
			assert.Equal(t, expected, res.String())
		})
	}
}

func TestParser_Errors(t *testing.T) {
	cases := []string{
		"",
		"a = 1 AND",
		"(a = 1 AND)",
		"(a = 1",
		"a = 1)",
		"a = 1) OR b = 2",
		"(a = 1)) OR b = 2",
		"a = 1 AND !b = 2",
		"a = 1 ! OR b = 2",
		"a = (b = 1)",
		"unknown = 1",
		"a 1",
		"a = 1 b = 2",
		"AND a = 1",
	}

	for _, query := range cases {
		t.Run(query, func(t *testing.T) {
			res, err := NewParser(query, testFields()).Parse()
			assert.Error(t, err, "parsed as %v", res)
		})
	}
}

func TestParser_TypeResolver(t *testing.T) {
	fields := FieldList{
		FieldSpec{Name: "n", TypeResolver: IntType()},
		FieldSpec{Name: "x", TypeResolver: NullableType(nil)},
	}

	res, err := NewParser("n >= 10", fields).Parse()
	require.NoError(t, err)
	require.Equal(t, int64(10), res.(*Expression).Value)

	_, err = NewParser("n >= ten", fields).Parse()
	require.Error(t, err)

	res, err = NewParser("x = null", fields).Parse()
	require.NoError(t, err)
	require.Nil(t, res.(*Expression).Value)
}

func TestLexer_Tokens(t *testing.T) {
	l := NewLexerFromString(`a!=b >= <= < > = % ( ) "quoted str" and OR !x`)

	var got []Token
	for {
		tok := l.Scan()
		if tok.Token == WS {
			continue
		}
		got = append(got, tok.Token)
		if tok.Token == EOF {
			break
		}
	}

	assert.Equal(t, []Token{
		STRING, NOT_EQUAL, STRING,
		GREATER_THAN_EQUAL, LESS_THAN_EQUAL, LESS_THAN, GREATER_THAN, EQUAL, PERCENT,
		OPEN_BRACKET, CLOSE_BRACKET, STRING, AND, OR, OTHER, STRING, EOF,
	}, got)
}

func TestTimeKeywordTypeUsesLocation(t *testing.T) {
	// pick a location that is far away from the local timezone of the test
	// runner so the date may differ.
	loc, err := time.LoadLocation("Pacific/Kiritimati")
	require.NoError(t, err)

	v, err := TimeStartKeywordType(loc).ResolveType("startOfDay")
	require.NoError(t, err)

	ts := v.(time.Time)
	assert.Equal(t, loc, ts.Location())
	assert.Equal(t, 0, ts.Hour())

	y, m, d := time.Now().In(loc).Date()
	assert.Equal(t, time.Date(y, m, d, 0, 0, 0, 0, loc), ts)
}
