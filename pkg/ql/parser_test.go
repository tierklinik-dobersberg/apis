package ql

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParser_Basic(t *testing.T) {
	query := "(completed = true AND dueTime<=now) OR dueTime >= startOfWeek"

	completedField := FieldSpec{
		Name:         "completed",
		TypeResolver: BooleanType(),
	}
	dueTimeField := FieldSpec{
		Name: "dueTime",
	}

	p := NewParser(query, FieldList{completedField, dueTimeField})

	res, err := p.Parse()
	require.NoError(t, err)

	expected := &Operation{
		LeftNode: &Operation{
			LeftNode: &Expression{
				Field:      &completedField,
				Comparator: "=",
				Value:      true,
				Literal:    "true",
			},
			Gate: "AND",
			RightNode: &Expression{
				Field:      &dueTimeField,
				Comparator: "<=",
				Value:      "now",
				Literal:    "now",
			},
		},
		Gate: "OR",
		RightNode: &Expression{
			Field:      &dueTimeField,
			Comparator: ">=",
			Value:      "startOfWeek",
			Literal:    "startOfWeek",
		},
	}

	require.Equal(t, true, res.(*Operation).LeftNode.(*Operation).LeftNode.(*Expression).Value)

	// FieldSpec contains a TypeResolver func which cannot be compared using
	// reflection so compare the string representation instead.
	assert.Equal(t, expected.String(), res.String())
}
