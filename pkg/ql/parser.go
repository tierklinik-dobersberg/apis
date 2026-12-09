package ql

import (
	"errors"
	"fmt"
	"strings"
)

// Parser represents a parser, including a scanner and the underlying raw input.
//
// The grammar understood by the parser is:
//
//	query      := term ( gate term )*
//	term       := "(" query ")" | expression
//	expression := field comparator value
//	gate       := "AND" | "OR"
//
// Gates do not have a precedence and are evaluated from left to right, i.e.
// "a = 1 AND b = 2 OR c = 3" is parsed as "(a = 1 AND b = 2) OR c = 3".
type Parser struct {
	s   *Lexer
	raw string
	buf TokenStack

	schema FieldProvider
}

// NewParser returns a new instance of Parser.
func NewParser(s string, spec FieldProvider) *Parser {
	return &Parser{
		s:      NewLexer(strings.NewReader(s)),
		raw:    s,
		schema: spec,
	}
}

// Parse takes the raw string and returns the root node of the AST.
// The returned node is either an *Expression or an *Operation with both,
// LeftNode and RightNode, set.
func (p *Parser) Parse() (Node, error) {
	node, err := p.parseQuery(0)
	if err != nil {
		return nil, err
	}

	if tok, lit := p.scanIgnoreWhitespace(); tok != EOF {
		return nil, fmt.Errorf("unexpected token %s", describeToken(tok, lit))
	}

	return node, nil
}

// parseQuery parses a sequence of terms joined by gates. depth is the current
// bracket nesting level and is used to detect unbalanced brackets.
func (p *Parser) parseQuery(depth int) (Node, error) {
	left, err := p.parseTerm(depth)
	if err != nil {
		return nil, err
	}

	for {
		tok, lit := p.scanIgnoreWhitespace()

		switch {
		case tok == EOF:
			if depth > 0 {
				return nil, errors.New("missing closing bracket")
			}
			p.unscan(TokenInfo{Token: tok, Literal: lit})
			return left, nil

		case tok == CLOSE_BRACKET:
			if depth == 0 {
				return nil, errors.New("unexpected closing bracket")
			}
			p.unscan(TokenInfo{Token: tok, Literal: lit})
			return left, nil

		case isTokenGate(tok):
			right, err := p.parseTerm(depth)
			if err != nil {
				return nil, fmt.Errorf("after %s: %w", lit, err)
			}

			left = &Operation{
				LeftNode:  left,
				Gate:      lit,
				RightNode: right,
			}

		default:
			return nil, fmt.Errorf("expected AND or OR, got %s", describeToken(tok, lit))
		}
	}
}

// parseTerm parses either a bracketed query or a single expression.
func (p *Parser) parseTerm(depth int) (Node, error) {
	tok, lit := p.scanIgnoreWhitespace()

	switch tok {
	case OPEN_BRACKET:
		node, err := p.parseQuery(depth + 1)
		if err != nil {
			return nil, err
		}

		if tok, lit := p.scanIgnoreWhitespace(); tok != CLOSE_BRACKET {
			return nil, fmt.Errorf("expected closing bracket, got %s", describeToken(tok, lit))
		}

		return node, nil

	case STRING:
		p.unscan(TokenInfo{Token: tok, Literal: lit})
		return p.parseExpression()

	case EOF:
		return nil, errors.New("unexpected end of query, expected expression")

	default:
		return nil, fmt.Errorf("expected expression, got %s", describeToken(tok, lit))
	}
}

// parseExpression parses a "field comparator value" expression.
func (p *Parser) parseExpression() (Node, error) {
	tok, lit := p.scanIgnoreWhitespace()
	if tok != STRING {
		return nil, fmt.Errorf("expected field, got %s", describeToken(tok, lit))
	}

	spec := p.schema.LookupField(lit)
	if spec == nil {
		return nil, fmt.Errorf("invalid or unsupported field name %q", lit)
	}

	exp := &Expression{
		Field: spec,
	}

	tok, lit = p.scanIgnoreWhitespace()
	if !isTokenComparator(tok) {
		return nil, fmt.Errorf("expected comparator after field %q, got %s", spec.Name, describeToken(tok, lit))
	}
	exp.Comparator = lit

	tok, lit = p.scanIgnoreWhitespace()
	if tok != STRING {
		return nil, fmt.Errorf("expected value for field %q, got %s", spec.Name, describeToken(tok, lit))
	}

	exp.Literal = lit
	exp.Value = lit

	if spec.TypeResolver != nil {
		value, err := spec.TypeResolver.ResolveType(lit)
		if err != nil {
			return nil, fmt.Errorf("invalid value %q for field %q: %w", lit, spec.Name, err)
		}

		exp.Value = value
	}

	return exp, nil
}

func describeToken(tok Token, lit string) string {
	switch tok {
	case EOF:
		return "end of query"
	case STRING:
		return fmt.Sprintf("%q", lit)
	}

	if lit != "" {
		return fmt.Sprintf("%q", lit)
	}

	if name, ok := TokenLookup[tok]; ok {
		return name
	}

	return fmt.Sprintf("token(%d)", tok)
}

// scan returns the next token from the underlying scanner.
// If a token has been unscanned then read that instead.
func (p *Parser) scan() (tok Token, lit string) {
	// If we have a token on the buffer, then return it.
	if p.buf.Len() != 0 {
		// Can ignore the error since it's not empty.
		tokenInf, _ := p.buf.Pop()
		return tokenInf.Token, tokenInf.Literal
	}

	// Otherwise read the next token from the scanner.
	tokenInf := p.s.Scan()
	return tokenInf.Token, tokenInf.Literal
}

// scanIgnoreWhitespace scans the next non-whitespace token.
func (p *Parser) scanIgnoreWhitespace() (tok Token, lit string) {
	tok, lit = p.scan()
	for tok == WS {
		tok, lit = p.scan()
	}
	return tok, lit
}

// unscan pushes the previously read tokens back onto the buffer.
func (p *Parser) unscan(tok TokenInfo) {
	p.buf.Push(tok)
}
