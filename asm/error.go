// Copyright 2023 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// The go-ethereum library is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with the go-ethereum library. If not, see <http://www.gnu.org/licenses/>.

package asm

import (
	"errors"
	"fmt"

	"github.com/fjl/geas/internal/ast"
)

// PositionError is an error containing a file position.
type PositionError interface {
	error
	Position() ast.Position
}

// compilerErrorCode represents an error detected by the compiler.
type compilerError int

const (
	ecPushOverflow256 compilerError = iota
	ecPushzeroWithArgument
	ecFixedSizePushOverflow
	ecVariablePushOverflow
	ecPushWithoutArgument
	ecUnexpectedArgument
	ecJumpToDottedLabel
	ecJumpToUndefinedLabel
	ecLabelInBytes
	ecUnknownOpcode
	ecUndefinedVariable
	ecUndefinedMacro
	ecUndefinedInstrMacro
	ecUndefinedBuiltinMacro
	ecRecursiveCall
	ecInvalidArgumentCount
	ecNegativeResult
	ecMissingImmediate
	ecUnexpectedImmediate
	ecDuplicateParam
	ecPCLabelMismatch
)

func (e compilerError) Error() string {
	switch e {
	case ecPushOverflow256:
		return "instruction argument > 256 bits"
	case ecPushzeroWithArgument:
		return "PUSH0 can't have argument"
	case ecFixedSizePushOverflow:
		return "instruction argument overflows explicitly given PUSH<n> size"
	case ecVariablePushOverflow:
		return "instruction argument overflows push"
	case ecUnexpectedArgument:
		return "only JUMP* and PUSH* support immediate arguments"
	case ecPushWithoutArgument:
		return "PUSH requires an immediate argument"
	case ecJumpToDottedLabel:
		return "JUMP to dotted label"
	case ecJumpToUndefinedLabel:
		return "JUMP to undefined label"
	case ecLabelInBytes:
		return "labels can't be used in #bytes"
	case ecUnknownOpcode:
		return "unknown op"
	case ecUndefinedVariable:
		return "undefined macro parameter"
	case ecUndefinedMacro:
		return "undefined macro"
	case ecUndefinedBuiltinMacro:
		return "undefined builtin macro"
	case ecUndefinedInstrMacro:
		return "undefined instruction macro"
	case ecRecursiveCall:
		return "recursive call of macro"
	case ecInvalidArgumentCount:
		return "invalid number of arguments"
	case ecNegativeResult:
		return "expression result is negative number"
	case ecMissingImmediate:
		return "missing immediate for opcode"
	case ecUnexpectedImmediate:
		return "unexpected immediate"
	case ecDuplicateParam:
		return "duplicate parameter"
	case ecPCLabelMismatch:
		return "PC value mismatch at label"
	default:
		return fmt.Sprintf("invalid error %d", e)
	}
}

// simpleWarning is a warning issued by the compiler.
type simpleWarning struct {
	pos ast.Position
	str string
}

func (e *simpleWarning) Error() string {
	return fmt.Sprintf("%v: warning: %s", e.pos, e.str)
}

func (e *simpleWarning) IsWarning() bool {
	return true
}

// notedError is an error with an attached note pointing to a related location.
// The compiler reports the note as a separate entry following the error.
type notedError struct {
	err  error
	note *positionNote
}

func (e *notedError) Error() string {
	return e.err.Error()
}

func (e *notedError) Unwrap() error {
	return e.err
}

// positionNote is a note about a source location.
type positionNote struct {
	pos ast.Position
	str string
}

func (n *positionNote) Error() string {
	return fmt.Sprintf("%v: note: %s", n.pos, n.str)
}

func (n *positionNote) Position() ast.Position {
	return n.pos
}

// unassignedLabelError signals use of a label that doesn't have a valid PC.
type unassignedLabelError struct {
	lref *ast.LabelRefExpr
}

func (e unassignedLabelError) Error() string {
	return fmt.Sprintf("%v not instantiated in program", e.lref)
}

// Warning is implemented by errors that could also be just a warning.
type Warning interface {
	error
	IsWarning() bool
}

// IsWarning reports whether an error is a warning.
func IsWarning(err error) bool {
	var w Warning
	return errors.As(err, &w) && w.IsWarning()
}
