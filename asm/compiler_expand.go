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
	"slices"
	"strings"

	"github.com/fjl/geas/internal/ast"
	"github.com/fjl/geas/internal/evm"
	"github.com/fjl/geas/internal/printer"
)

// expand appends a list of AST instructions to the program.
func (c *Compiler) expand(doc *ast.Document, prog *compilerProg) {
	for _, astSt := range doc.Statements {
		// Check for duplicate parameters in macro definitions.
		switch astSt := astSt.(type) {
		case *ast.ExpressionMacroDef:
			c.checkDuplicateParams(astSt, astSt.Params)
		case *ast.InstructionMacroDef:
			c.checkDuplicateParams(astSt, astSt.Params)
		}

		st := statementFromAST(astSt)
		if st == nil {
			continue
		}
		err := st.expand(c, doc, prog)
		if err != nil {
			c.errors.AddAt(astSt, err)
			var ne *notedError
			if errors.As(err, &ne) {
				c.errors.Add(ne.note)
			}
			continue
		}
	}
}

// expand creates an instruction for the label. For dotted labels, the instruction is
// empty (i.e. has size zero). For regular labels, a JUMPDEST is created.
func (li labelDefStatement) expand(c *Compiler, doc *ast.Document, prog *compilerProg) error {
	// Check for duplicate instantiation of global labels.
	if ast.IsGlobal(li.Ident) {
		if firstDef := prog.globalLabels[li.Ident]; firstDef != nil {
			err := ast.ErrLabelAlreadyDef(firstDef.def, li.LabelDef)
			if loc := firstDef.doc.CreationString(); loc != "" {
				err = fmt.Errorf("%w%s", err, loc)
			}
			return err
		}
	}

	prog.addLabel(li.LabelDef, doc)
	if !li.Dotted {
		inst := newInstruction(li, "JUMPDEST")
		prog.addInstruction(inst)
	}
	return nil
}

// expand creates an empty instruction for the pc label. The instruction has no output, it
// just serves as an anchor for checkPCLabels.
func (li pcLabelStatement) expand(c *Compiler, doc *ast.Document, prog *compilerProg) error {
	prog.addInstruction(newInstruction(li, ""))
	return nil
}

// expand appends the instruction to a program. This is also where basic validation is done.
func (op opcodeStatement) expand(c *Compiler, doc *ast.Document, prog *compilerProg) error {
	opcode := strings.ToUpper(op.Op)
	inst := newInstruction(op, opcode)

	switch {
	case ast.IsPush(opcode) && opcode != "PUSH0":
		// Note "PUSH" is not an opcode name, it is resolved by size later on.
		if opcode != "PUSH" {
			if _, err := prog.resolveOp(opcode); err != nil {
				return err
			}
		}
		if op.Arg == nil {
			return ecPushWithoutArgument
		}

	case evm.IsJump(opcode):
		if err := c.validateJumpArg(prog, doc, op.Arg); err != nil {
			return err
		}
		if _, err := prog.resolveOp(opcode); err != nil {
			return err
		}
		// 'JUMP @label' instructions turn into 'PUSH @label' + 'JUMP'.
		if op.Arg != nil {
			push := newInstruction(op, "PUSH")
			prog.addInstruction(push)
		}

	default:
		evmOp, err := prog.resolveOp(opcode)
		if err != nil {
			return err
		}
		// Arg is not expected.
		if op.Arg != nil {
			if opcode == "PUSH0" {
				return ecPushzeroWithArgument
			}
			return ecUnexpectedArgument
		}
		// Handle immediates.
		if evmOp.HasImmediate {
			if len(op.Immediates) == 0 {
				return ecMissingImmediate
			}
			imm, err := evmOp.EncodeImmediateArgs(op.Immediates)
			if err != nil {
				return fmt.Errorf("%s %v", evmOp.Name, err)
			}
			inst.data = []byte{imm}
			inst.dataSize = 1
		} else if len(op.Immediates) > 0 {
			return ecUnexpectedImmediate
		}
	}

	prog.addInstruction(inst)
	return nil
}

// resolveOp resolves an opcode name.
func (prog *compilerProg) resolveOp(op string) (*evm.Op, error) {
	if op := prog.Fork.OpByName(op); op != nil {
		return op, nil
	}
	remFork := prog.Fork.ForkWhereOpRemoved(op)
	if remFork != "" {
		return nil, fmt.Errorf("%w %s (target = %q; removed in fork %q)", ecUnknownOpcode, op, prog.Fork.Name(), remFork)
	}
	addedForks := evm.ForksWhereOpAdded(op)
	if len(addedForks) > 0 {
		list := strings.Join(addedForks, ", ")
		fork := "fork"
		if len(addedForks) > 1 {
			fork += "s"
		}
		return nil, fmt.Errorf("%w %s (target = %q; added in %s %q)", ecUnknownOpcode, op, prog.Fork.Name(), fork, list)
	}
	return nil, fmt.Errorf("%w %s", ecUnknownOpcode, op)
}

// validateJumpArg checks that argument to JUMP is a defined label. The argument can also
// be a macro parameter which ultimately resolves to a label literal.
func (c *Compiler) validateJumpArg(prog *compilerProg, doc *ast.Document, arg ast.Expr) error {
	if arg == nil {
		return nil // no argument is fine.
	}
	lref, doc, err := resolveJumpArg(prog.cur, doc, arg)
	if err != nil {
		return err
	}
	if lref.Dotted {
		return fmt.Errorf("%w %v", ecJumpToDottedLabel, lref)
	}

	li := prog.LookupLabel(lref.Ident, doc)
	if li == nil {
		return fmt.Errorf("%w %v", ecJumpToUndefinedLabel, lref)
	}
	if li.Dotted {
		return fmt.Errorf("%w %v", ecJumpToDottedLabel, lref)
	}
	return nil
}

// resolveJumpArg follows a chain of instruction macro parameters to the label
// reference they stand for. It returns the label and the document in which it
// must be looked up.
func resolveJumpArg(s *compilerSection, doc *ast.Document, arg ast.Expr) (*ast.LabelRefExpr, *ast.Document, error) {
	jumpArg := arg
	var lastVar *ast.VariableExpr
	for {
		v, ok := arg.(*ast.VariableExpr)
		if !ok {
			break
		}
		lastVar = v
		a := s.macroArgs
		if a == nil {
			return nil, nil, fmt.Errorf("%w $%s", ecUndefinedVariable, v.Ident)
		}
		i := slices.Index(a.def.Params, v.Ident)
		if i == -1 {
			return nil, nil, fmt.Errorf("%w $%s", ecUndefinedVariable, v.Ident)
		}
		arg, s = a.args[i], a.callsite
		doc = s.doc
	}

	lref, ok := arg.(*ast.LabelRefExpr)
	if !ok {
		err := fmt.Errorf("JUMP argument %s is not a label", exprString(jumpArg))
		if lastVar == nil {
			return nil, nil, err
		}
		return nil, nil, &notedError{
			err: err,
			note: &positionNote{
				pos: ast.StartPosition(arg),
				str: fmt.Sprintf("%s passed as argument $%s is not a literal label", exprString(arg), lastVar.Ident),
			},
		}
	}
	return lref, doc, nil
}

// exprString formats an expression as source text.
func exprString(e ast.Expr) string {
	var p printer.Printer
	var sb strings.Builder
	if err := p.Expr(&sb, e); err != nil {
		return fmt.Sprintf("<%v>", err)
	}
	return sb.String()
}

// expand appends the output of an instruction macro call to the program.
func (inst macroCallStatement) expand(c *Compiler, doc *ast.Document, prog *compilerProg) error {
	name := inst.Ident
	def := prog.LookupInstrMacro(name, doc)
	if def == nil {
		return fmt.Errorf("%w %%%s", ecUndefinedInstrMacro, name)
	}

	// Prevent recursion and check args match.
	if !c.enterMacro(def) {
		return fmt.Errorf("%w %%%s", ecRecursiveCall, name)
	}
	defer c.exitMacro(def)
	if len(inst.Args) != len(def.Params) {
		return fmt.Errorf("%w, macro %%%s needs %d", ecInvalidArgumentCount, name, len(def.Params))
	}

	// Clone the macro's body document. This is a shallow clone for setting
	// Parent/Creation, which is done to for error location reporting reasons. Cloning the
	// document also means by-document caching does not treat all expansions of a macro as
	// the same code.
	macroDoc := *def.Body
	macroDoc.Parent = def.Document()
	macroDoc.Creation = inst

	// Arguments of instruction macros cannot be evaluated during expansion. They are
	// evaluated in a later pass where all intermediate arguments are processed. In order
	// to compute the value then, we need to keep track of macro argument expressions and
	// their origin document chain. An example:
	//
	// #define %MacroA(a) {
	//      %MacroB($a)
	// }
	// #define %MacroB(b) {
	//      push $b
	// }
	//
	// When the evaluator processes 'push $b' generated by MacroB, it first finds
	// that $b = $a. However, the expression $a must not be evaluated in the context of
	// MacroB, but in the context of MacroA, because that's where $a is defined.
	//
	// To keep track of this, we store the callsite of the macro along with the arguments
	// into the output section. The evaluator uses this callsite as the evaluation context
	// for variables.
	callsite := prog.currentSection()
	args := &instrMacroArgs{callsite: callsite, def: def, args: inst.Args}
	prog.pushSection(&macroDoc, args)
	defer prog.popSection()

	// Expand body.
	c.expand(&macroDoc, prog)
	return nil
}

func (c *Compiler) enterMacro(m *ast.InstructionMacroDef) bool {
	if _, onStack := c.macroStack[m]; onStack {
		return false
	}
	c.macroStack[m] = struct{}{}
	return true
}

func (c *Compiler) exitMacro(m *ast.InstructionMacroDef) {
	delete(c.macroStack, m)
}

// expand of #include appends the included file's instructions to the program.
// Note this accesses the documents parsed by the loader.
func (inst includeStatement) expand(c *Compiler, doc *ast.Document, prog *compilerProg) error {
	incdoc := prog.Program.IncludeDoc(inst.Include)
	if incdoc == nil {
		// The document is not in includes, so there must've been a parse error.
		// We can just ignore the statement here since the error was already reported.
		return nil
	}
	prog.pushSection(incdoc, prog.cur.macroArgs)
	defer prog.popSection()
	c.expand(incdoc, prog)
	return nil
}

// expand of #assemble performs compilation of the given assembly file.
func (inst assembleStatement) expand(c *Compiler, doc *ast.Document, prog *compilerProg) error {
	c.warnf(inst, "#assemble is deprecated, use #bytes assemble(...) instead")

	// Turn "#assemble x" into "#bytes assemble(x)".
	prog.addInstruction(&instruction{
		op: "#bytes",
		ast: bytesStatement{
			&ast.Bytes{
				Value: &ast.MacroCallExpr{
					Ident:   "assemble",
					Builtin: true,
					Args:    []ast.Expr{ast.MakeString(inst.Filename)},
				},
			},
		},
	})
	return nil
}

// expand of #bytes just adds a data instruction to the program.
func (inst bytesStatement) expand(c *Compiler, doc *ast.Document, prog *compilerProg) error {
	if inst.Label != nil {
		err := labelDefStatement{inst.Label}.expand(c, doc, prog)
		if err != nil {
			return err
		}
	}
	prog.addInstruction(newInstruction(inst, "#bytes"))
	return nil
}
