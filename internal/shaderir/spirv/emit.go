package spirv

import (
	"fmt"
	"go/constant"
	"strings"

	"github.com/nsgo-dev/nsgo/internal/shaderir"
)

type localSlot struct {
	ptrID    uint32
	irType   shaderir.Type
	spvType  uint32
	isPtrArg bool // true when ptrID is an OpFunctionParameter of pointer type
}

type lexicalScope struct {
	block      *shaderir.Block
	locals     map[int]localSlot
	forVarIdx  int
	hasForVar  bool
	forVarSlot localSlot
}

type loopTarget struct {
	mergeLabel    uint32
	continueLabel uint32
	hasBreak      bool
}

type ptrInfo struct {
	ptrID          uint32
	storageClass   uint32
	irType         shaderir.Type
	pointeeSpvType uint32
	isLayout       bool
	isUniform      bool
	isMemObj       bool
}

type funcEmitter struct {
	b          *builder
	fn         *shaderir.Func // nil for compute entry point
	fnID       uint32
	retIRType  shaderir.Type
	retSpvType uint32

	paramInstrs []uint32
	entryLabel  uint32
	varInstrs   []uint32
	bodyInstrs  []uint32

	curBlockID uint32
	terminated bool
	scopes     []lexicalScope
	loops      []loopTarget
}

func (b *builder) emitHelperFunc(f *shaderir.Func) error {
	fnID := b.funcIDs[f.Index]
	retSpvType, err := b.logicalType(f.Return)
	if err != nil {
		return fmt.Errorf("spirv: helper F%d return type: %w", f.Index, err)
	}
	paramSpvTypes := make([]uint32, 0, len(f.InParams)+len(f.OutParams))
	for i, pt := range f.InParams {
		tid, err := b.logicalType(pt)
		if err != nil {
			return fmt.Errorf("spirv: helper F%d param %d: %w", f.Index, i, err)
		}
		paramSpvTypes = append(paramSpvTypes, tid)
	}
	for i, ot := range f.OutParams {
		tid, err := b.logicalType(ot)
		if err != nil {
			return fmt.Errorf("spirv: helper F%d out param %d: %w", f.Index, i, err)
		}
		paramSpvTypes = append(paramSpvTypes, b.ptrType(storageClassFunction, tid))
	}
	fnTypeID := b.funcType(retSpvType, paramSpvTypes...)

	fe := &funcEmitter{
		b:          b,
		fn:         f,
		fnID:       fnID,
		retIRType:  f.Return,
		retSpvType: retSpvType,
		entryLabel: b.allocID(),
	}
	fe.curBlockID = fe.entryLabel

	paramScope := lexicalScope{locals: map[int]localSlot{}}
	for i, pt := range f.InParams {
		paramID := b.allocID()
		emitOp(&fe.paramInstrs, opFunctionParameter, paramSpvTypes[i], paramID)
		if pt.IsPtr() {
			deref := pt.Deref()
			derefSpv, err := b.logicalType(deref)
			if err != nil {
				return err
			}
			paramScope.locals[i] = localSlot{
				ptrID:    paramID,
				irType:   deref,
				spvType:  derefSpv,
				isPtrArg: true,
			}
		} else {
			// Copy value parameters into mutable Function variables so assignments
			// or taking addresses of parameters work uniformly.
			varID := fe.allocLocalVar(paramSpvTypes[i])
			emitOp(&fe.bodyInstrs, opStore, varID, paramID)
			paramScope.locals[i] = localSlot{
				ptrID:   varID,
				irType:  pt,
				spvType: paramSpvTypes[i],
			}
		}
	}
	for i, ot := range f.OutParams {
		idx := len(f.InParams) + i
		paramID := b.allocID()
		emitOp(&fe.paramInstrs, opFunctionParameter, paramSpvTypes[idx], paramID)
		otSpv, err := b.logicalType(ot)
		if err != nil {
			return err
		}
		paramScope.locals[idx] = localSlot{
			ptrID:    paramID,
			irType:   ot,
			spvType:  otSpv,
			isPtrArg: true,
		}
	}
	fe.scopes = append(fe.scopes, paramScope)

	if err := fe.emitBlock(f.Block); err != nil {
		return fmt.Errorf("spirv: helper F%d: %w", f.Index, err)
	}
	if !fe.terminated {
		if f.Return.Main == shaderir.None {
			fe.emit(opReturn)
		} else {
			fe.emit(opUnreachable)
		}
		fe.terminated = true
	}

	fe.writeTo(&b.functions, fnTypeID)
	return nil
}

func (b *builder) emitComputeEntry(entryID uint32, ws [3]uint32) error {
	voidID := b.voidType()
	fnTypeID := b.funcType(voidID)

	fe := &funcEmitter{
		b:          b,
		fnID:       entryID,
		retIRType:  shaderir.Type{Main: shaderir.None},
		retSpvType: voidID,
		entryLabel: b.allocID(),
	}
	fe.curBlockID = fe.entryLabel

	if err := fe.emitWorkgroupZeroInit(ws); err != nil {
		return err
	}
	if err := fe.emitBlock(b.p.ComputeFunc.Block); err != nil {
		return err
	}
	if !fe.terminated {
		fe.emit(opReturn)
		fe.terminated = true
	}

	fe.writeTo(&b.functions, fnTypeID)
	return nil
}

func (fe *funcEmitter) writeTo(dst *[]uint32, fnTypeID uint32) {
	emitOp(dst, opFunction, fe.retSpvType, fe.fnID, functionControlNone, fnTypeID)
	*dst = append(*dst, fe.paramInstrs...)
	emitOp(dst, opLabel, fe.entryLabel)
	*dst = append(*dst, fe.varInstrs...)
	*dst = append(*dst, fe.bodyInstrs...)
	emitOp(dst, opFunctionEnd)
}

func (fe *funcEmitter) emit(op uint16, operands ...uint32) {
	emitOp(&fe.bodyInstrs, op, operands...)
	if fe.b.preciseMath && len(operands) >= 2 {
		switch op {
		case opFAdd, opFSub, opFMul, opFDiv,
			opVectorTimesScalar, opMatrixTimesScalar,
			opVectorTimesMatrix, opMatrixTimesVector, opMatrixTimesMatrix,
			opDot:
			fe.b.addDecorate(operands[1], decorNoContraction)
		}
	}
}

func (fe *funcEmitter) startBlock(labelID uint32) {
	fe.emit(opLabel, labelID)
	fe.curBlockID = labelID
	fe.terminated = false
}

func (fe *funcEmitter) allocLocalVar(pointeeSpvType uint32) uint32 {
	ptrTypeID := fe.b.ptrType(storageClassFunction, pointeeSpvType)
	varID := fe.b.allocID()
	emitOp(&fe.varInstrs, opVariable, ptrTypeID, varID, storageClassFunction)
	return varID
}

// emitWorkgroupZeroInit zeroes all var<workgroup> variables before the compute
// body executes (as WGSL guarantees and Vulkan does not), followed by a
// workgroup barrier.
func (fe *funcEmitter) emitWorkgroupZeroInit(ws [3]uint32) error {
	if len(fe.b.p.Workgroups) == 0 {
		return nil
	}
	lidxVar, err := fe.b.builtinInputVar(shaderir.BuiltinLocalInvocationIndex)
	if err != nil {
		return err
	}
	u32T := fe.b.uintType()
	boolT := fe.b.boolType()
	lidx := fe.b.allocID()
	fe.emit(opLoad, u32T, lidx, lidxVar)

	threads := ws[0] * ws[1] * ws[2]
	if threads == 0 {
		threads = 1
	}

	var singleIdxs []int
	for i, wt := range fe.b.p.Workgroups {
		if wt.Main == shaderir.Array && wt.Length > 0 && len(wt.Sub) > 0 {
			elemSpv, err := fe.b.logicalType(wt.Sub[0])
			if err != nil {
				return err
			}
			elemPtrT := fe.b.ptrType(storageClassWorkgroup, elemSpv)
			zeroVal := fe.b.constNull(elemSpv)

			loopIdxVar := fe.allocLocalVar(u32T)
			fe.emit(opStore, loopIdxVar, lidx)

			headerLabel := fe.b.allocID()
			condLabel := fe.b.allocID()
			exitLabel := fe.b.allocID()
			bodyLabel := fe.b.allocID()
			contLabel := fe.b.allocID()
			mergeLabel := fe.b.allocID()

			fe.emit(opBranch, headerLabel)
			fe.startBlock(headerLabel)
			fe.emit(opLoopMerge, mergeLabel, contLabel, loopControlNone)
			fe.emit(opBranch, condLabel)

			fe.startBlock(condLabel)
			cur := fe.b.allocID()
			fe.emit(opLoad, u32T, cur, loopIdxVar)
			cond := fe.b.allocID()
			fe.emit(opULessThan, boolT, cond, cur, fe.b.constU32(uint32(wt.Length)))
			fe.emit(opSelectionMerge, bodyLabel, selectionControlNone)
			fe.emit(opBranchConditional, cond, bodyLabel, exitLabel)

			fe.startBlock(exitLabel)
			fe.emit(opBranch, mergeLabel)

			fe.startBlock(bodyLabel)
			curBody := fe.b.allocID()
			fe.emit(opLoad, u32T, curBody, loopIdxVar)
			elemPtr := fe.b.allocID()
			fe.emit(opAccessChain, elemPtrT, elemPtr, fe.b.wgVars[i], curBody)
			fe.emit(opStore, elemPtr, zeroVal)
			fe.emit(opBranch, contLabel)

			fe.startBlock(contLabel)
			curCont := fe.b.allocID()
			fe.emit(opLoad, u32T, curCont, loopIdxVar)
			next := fe.b.allocID()
			fe.emit(opIAdd, u32T, next, curCont, fe.b.constU32(threads))
			fe.emit(opStore, loopIdxVar, next)
			fe.emit(opBranch, headerLabel)

			fe.startBlock(mergeLabel)
			continue
		}
		singleIdxs = append(singleIdxs, i)
	}

	if len(singleIdxs) > 0 {
		isZero := fe.b.allocID()
		fe.emit(opIEqual, boolT, isZero, lidx, fe.b.constU32(0))
		thenLabel := fe.b.allocID()
		mergeLabel := fe.b.allocID()
		fe.emit(opSelectionMerge, mergeLabel, selectionControlNone)
		fe.emit(opBranchConditional, isZero, thenLabel, mergeLabel)

		fe.startBlock(thenLabel)
		for _, idx := range singleIdxs {
			wtSpv, err := fe.b.logicalType(fe.b.p.Workgroups[idx])
			if err != nil {
				return err
			}
			fe.emit(opStore, fe.b.wgVars[idx], fe.b.constNull(wtSpv))
		}
		fe.emit(opBranch, mergeLabel)
		fe.startBlock(mergeLabel)
	}

	fe.emit(opControlBarrier,
		fe.b.constU32(scopeWorkgroup),
		fe.b.constU32(scopeWorkgroup),
		fe.b.constU32(memSemAcquireRelease|memSemWorkgroupMemory),
	)
	return nil
}

func (fe *funcEmitter) lookupLocal(idx int) (localSlot, bool) {
	for i := len(fe.scopes) - 1; i >= 0; i-- {
		sc := &fe.scopes[i]
		if sc.hasForVar && sc.forVarIdx == idx {
			return sc.forVarSlot, true
		}
		if slot, ok := sc.locals[idx]; ok {
			return slot, true
		}
	}
	return localSlot{}, false
}

// TypeEnv implementation for shaderir.TypeOf.
func (fe *funcEmitter) LocalType(idx int) shaderir.Type {
	if slot, ok := fe.lookupLocal(idx); ok {
		return slot.irType
	}
	return shaderir.Type{}
}

func (fe *funcEmitter) UniformType(idx int) shaderir.Type {
	if idx >= 0 && idx < len(fe.b.p.Uniforms) {
		return fe.b.p.Uniforms[idx]
	}
	return shaderir.Type{}
}

func (fe *funcEmitter) PrivateType(idx int) shaderir.Type {
	if idx >= 0 && idx < len(fe.b.p.Privates) {
		return fe.b.p.Privates[idx]
	}
	return shaderir.Type{}
}

func (fe *funcEmitter) FuncReturn(idx int) shaderir.Type {
	if f := fe.b.funcByIdx[idx]; f != nil {
		return f.Return
	}
	return shaderir.Type{}
}

func (fe *funcEmitter) BindingType(idx int) shaderir.Type {
	if idx >= 0 && idx < len(fe.b.p.Bindings) {
		return fe.b.p.Bindings[idx].Type
	}
	return shaderir.Type{}
}

func (fe *funcEmitter) WorkgroupType(idx int) shaderir.Type {
	if idx >= 0 && idx < len(fe.b.p.Workgroups) {
		return fe.b.p.Workgroups[idx]
	}
	return shaderir.Type{}
}

func (fe *funcEmitter) emitBlock(blk *shaderir.Block) error {
	if blk == nil {
		return nil
	}
	scope := lexicalScope{
		block:  blk,
		locals: make(map[int]localSlot, len(blk.LocalVars)),
	}
	for i, lt := range blk.LocalVars {
		if lt.Main == shaderir.None {
			continue
		}
		spvT, err := fe.b.logicalType(lt)
		if err != nil {
			return err
		}
		varID := fe.allocLocalVar(spvT)
		if lt.Main != shaderir.RayQuery {
			fe.emit(opStore, varID, fe.b.constNull(spvT))
		}
		scope.locals[blk.LocalVarIndexOffset+i] = localSlot{
			ptrID:   varID,
			irType:  lt,
			spvType: spvT,
		}
	}
	fe.scopes = append(fe.scopes, scope)
	defer func() { fe.scopes = fe.scopes[:len(fe.scopes)-1] }()

	for i := range blk.Stmts {
		if fe.terminated {
			break
		}
		if err := fe.emitStmt(&blk.Stmts[i]); err != nil {
			return err
		}
	}
	return nil
}

func (fe *funcEmitter) emitStmt(s *shaderir.Stmt) error {
	switch s.Type {
	case shaderir.ExprStmt:
		if len(s.Exprs) == 0 {
			return nil
		}
		_, _, err := fe.emitExpr(&s.Exprs[0], shaderir.Type{})
		return err

	case shaderir.BlockStmt:
		if len(s.Blocks) == 0 {
			return nil
		}
		return fe.emitBlock(s.Blocks[0])

	case shaderir.Init:
		slot, ok := fe.lookupLocal(s.InitIndex)
		if !ok || slot.irType.Main == shaderir.None || slot.irType.Main == shaderir.RayQuery {
			return nil
		}
		fe.emit(opStore, slot.ptrID, fe.b.constNull(slot.spvType))
		return nil

	case shaderir.Assign:
		return fe.emitAssign(&s.Exprs[0], &s.Exprs[1])

	case shaderir.If:
		return fe.emitIf(s)

	case shaderir.For:
		return fe.emitFor(s)

	case shaderir.Continue:
		if len(fe.loops) == 0 {
			return fmt.Errorf("continue outside loop")
		}
		fe.emit(opBranch, fe.loops[len(fe.loops)-1].continueLabel)
		fe.terminated = true
		return nil

	case shaderir.Break:
		if len(fe.loops) == 0 {
			return fmt.Errorf("break outside loop")
		}
		top := &fe.loops[len(fe.loops)-1]
		top.hasBreak = true
		fe.emit(opBranch, top.mergeLabel)
		fe.terminated = true
		return nil

	case shaderir.Return:
		if len(s.Exprs) == 0 || fe.retIRType.Main == shaderir.None {
			fe.emit(opReturn)
		} else {
			valID, valType, err := fe.emitExpr(&s.Exprs[0], fe.retIRType)
			if err != nil {
				return err
			}
			valID, err = fe.coerceLogical(valID, valType, fe.retIRType)
			if err != nil {
				return err
			}
			fe.emit(opReturnValue, valID)
		}
		fe.terminated = true
		return nil

	case shaderir.Discard:
		return fmt.Errorf("discard is not valid in compute shaders")

	default:
		return fmt.Errorf("unsupported statement type %d", s.Type)
	}
}

func (fe *funcEmitter) emitAssign(lhs, rhs *shaderir.Expr) error {
	if lhs.Type == shaderir.Blank {
		_, _, err := fe.emitExpr(rhs, shaderir.Type{})
		return err
	}

	// Swizzle write on a vector lvalue (e.g. v.x = a, v.xy = b).
	if lhs.Type == shaderir.FieldSelector && len(lhs.Exprs) >= 2 && lhs.Exprs[1].Type == shaderir.SwizzlingExpr {
		sw := lhs.Exprs[1].Swizzling
		basePtr, err := fe.emitPtr(&lhs.Exprs[0])
		if err != nil {
			return err
		}
		scalarT := shaderir.Type{Main: basePtr.irType.Scalar()}
		if len(sw) == 1 {
			compIdx := swizzleIndex(sw[0])
			if compIdx < 0 {
				return fmt.Errorf("invalid swizzle %q", sw)
			}
			rhsID, rhsT, err := fe.emitExpr(rhs, scalarT)
			if err != nil {
				return err
			}
			rhsID, err = fe.coerceLogical(rhsID, rhsT, scalarT)
			if err != nil {
				return err
			}
			scalarSpv, err := fe.b.logicalType(scalarT)
			if err != nil {
				return err
			}
			compPtrT := fe.b.ptrType(basePtr.storageClass, scalarSpv)
			compPtr := fe.b.allocID()
			fe.emit(opAccessChain, compPtrT, compPtr, basePtr.ptrID, fe.b.constI32(int32(compIdx)))
			fe.emit(opStore, compPtr, rhsID)
			return nil
		}
		// Multi-component swizzle write: load vector, insert each component, store back.
		wantRhsT := shaderir.Type{Main: shaderir.VectorOf(basePtr.irType.Scalar(), len(sw))}
		rhsID, rhsT, err := fe.emitExpr(rhs, wantRhsT)
		if err != nil {
			return err
		}
		rhsID, err = fe.coerceLogical(rhsID, rhsT, wantRhsT)
		if err != nil {
			return err
		}
		vecVal := fe.b.allocID()
		fe.emit(opLoad, basePtr.pointeeSpvType, vecVal, basePtr.ptrID)
		scalarSpv, err := fe.b.logicalType(scalarT)
		if err != nil {
			return err
		}
		cur := vecVal
		for i := 0; i < len(sw); i++ {
			dstIdx := swizzleIndex(sw[i])
			if dstIdx < 0 {
				return fmt.Errorf("invalid swizzle %q", sw)
			}
			comp := fe.b.allocID()
			fe.emit(opCompositeExtract, scalarSpv, comp, rhsID, uint32(i))
			next := fe.b.allocID()
			fe.emit(opCompositeInsert, basePtr.pointeeSpvType, next, comp, cur, uint32(dstIdx))
			cur = next
		}
		fe.emit(opStore, basePtr.ptrID, cur)
		return nil
	}

	ptr, err := fe.emitPtr(lhs)
	if err != nil {
		return err
	}
	rhsID, rhsT, err := fe.emitExpr(rhs, ptr.irType)
	if err != nil {
		return err
	}
	rhsID, err = fe.coerceLogical(rhsID, rhsT, ptr.irType)
	if err != nil {
		return err
	}
	rhsSpv, err := fe.b.logicalType(ptr.irType)
	if err != nil {
		return err
	}
	storeVal := fe.convertSpvType(rhsID, rhsSpv, ptr.pointeeSpvType)
	fe.emit(opStore, ptr.ptrID, storeVal)
	return nil
}

func (fe *funcEmitter) emitIf(s *shaderir.Stmt) error {
	condID, condT, err := fe.emitExpr(&s.Exprs[0], shaderir.Type{Main: shaderir.Bool})
	if err != nil {
		return err
	}
	if condT.Main != shaderir.Bool {
		return fmt.Errorf("if condition must be bool, got %s", condT)
	}
	hasElse := len(s.Blocks) > 1 && s.Blocks[1] != nil
	thenLabel := fe.b.allocID()
	mergeLabel := fe.b.allocID()
	elseLabel := mergeLabel
	if hasElse {
		elseLabel = fe.b.allocID()
	}

	fe.emit(opSelectionMerge, mergeLabel, selectionControlNone)
	fe.emit(opBranchConditional, condID, thenLabel, elseLabel)

	fe.startBlock(thenLabel)
	if err := fe.emitBlock(s.Blocks[0]); err != nil {
		return err
	}
	thenTerm := fe.terminated
	if !thenTerm {
		fe.emit(opBranch, mergeLabel)
	}

	elseTerm := false
	if hasElse {
		fe.startBlock(elseLabel)
		if err := fe.emitBlock(s.Blocks[1]); err != nil {
			return err
		}
		elseTerm = fe.terminated
		if !elseTerm {
			fe.emit(opBranch, mergeLabel)
		}
	}

	fe.startBlock(mergeLabel)
	if hasElse && thenTerm && elseTerm {
		fe.emit(opUnreachable)
		fe.terminated = true
	}
	return nil
}

func (fe *funcEmitter) emitFor(s *shaderir.Stmt) error {
	headerLabel := fe.b.allocID()
	bodyLabel := fe.b.allocID()
	contLabel := fe.b.allocID()
	mergeLabel := fe.b.allocID()

	if s.IsForeverLoop() {
		fe.emit(opBranch, headerLabel)

		fe.startBlock(headerLabel)
		fe.emit(opLoopMerge, mergeLabel, contLabel, loopControlNone)
		fe.emit(opBranch, bodyLabel)

		fe.startBlock(bodyLabel)
		fe.loops = append(fe.loops, loopTarget{mergeLabel: mergeLabel, continueLabel: contLabel})
		err := fe.emitBlock(s.Blocks[0])
		target := fe.loops[len(fe.loops)-1]
		fe.loops = fe.loops[:len(fe.loops)-1]
		if err != nil {
			return err
		}
		if !fe.terminated {
			fe.emit(opBranch, contLabel)
		}

		fe.startBlock(contLabel)
		fe.emit(opBranch, headerLabel)

		fe.startBlock(mergeLabel)
		if !target.hasBreak {
			fe.emit(opUnreachable)
			fe.terminated = true
		}
		return nil
	}

	// Counted for loop: var v = init; while (v <op> end) { body; v += delta; }
	varT := s.ForVarType
	varSpv, err := fe.b.logicalType(varT)
	if err != nil {
		return err
	}
	loopVarID := fe.allocLocalVar(varSpv)

	var initID uint32
	if len(s.Exprs) >= 2 {
		id, t, err := fe.emitExpr(&s.Exprs[0], varT)
		if err != nil {
			return err
		}
		initID, err = fe.coerceLogical(id, t, varT)
		if err != nil {
			return err
		}
	} else {
		id, _, err := fe.b.constFromValue(s.ForInit, varT.Main == shaderir.Uint)
		if err != nil {
			return err
		}
		initID = id
	}
	fe.emit(opStore, loopVarID, initID)

	deltaID, _, err := fe.b.constFromValue(s.ForDelta, varT.Main == shaderir.Uint)
	if err != nil {
		return err
	}

	fe.scopes = append(fe.scopes, lexicalScope{
		hasForVar: true,
		forVarIdx: s.ForVarIndex,
		forVarSlot: localSlot{
			ptrID:   loopVarID,
			irType:  varT,
			spvType: varSpv,
		},
	})
	defer func() { fe.scopes = fe.scopes[:len(fe.scopes)-1] }()

	condLabel := fe.b.allocID()
	exitLabel := fe.b.allocID()

	fe.emit(opBranch, headerLabel)

	fe.startBlock(headerLabel)
	fe.emit(opLoopMerge, mergeLabel, contLabel, loopControlNone)
	fe.emit(opBranch, condLabel)

	fe.startBlock(condLabel)
	curVal := fe.b.allocID()
	fe.emit(opLoad, varSpv, curVal, loopVarID)
	var endID uint32
	if len(s.Exprs) >= 2 {
		id, t, err := fe.emitExpr(&s.Exprs[1], varT)
		if err != nil {
			return err
		}
		endID, err = fe.coerceLogical(id, t, varT)
		if err != nil {
			return err
		}
	} else {
		id, _, err := fe.b.constFromValue(s.ForEnd, varT.Main == shaderir.Uint)
		if err != nil {
			return err
		}
		endID = id
	}
	condID, err := fe.emitCompareOp(s.ForOp, curVal, endID, varT)
	if err != nil {
		return err
	}
	fe.emit(opSelectionMerge, bodyLabel, selectionControlNone)
	fe.emit(opBranchConditional, condID, bodyLabel, exitLabel)

	fe.startBlock(exitLabel)
	fe.emit(opBranch, mergeLabel)

	fe.startBlock(bodyLabel)
	fe.loops = append(fe.loops, loopTarget{mergeLabel: mergeLabel, continueLabel: contLabel})
	err = fe.emitBlock(s.Blocks[0])
	fe.loops = fe.loops[:len(fe.loops)-1]
	if err != nil {
		return err
	}
	if !fe.terminated {
		fe.emit(opBranch, contLabel)
	}

	fe.startBlock(contLabel)
	curCont := fe.b.allocID()
	fe.emit(opLoad, varSpv, curCont, loopVarID)
	nextVal := fe.b.allocID()
	fe.emit(opIAdd, varSpv, nextVal, curCont, deltaID)
	fe.emit(opStore, loopVarID, nextVal)
	fe.emit(opBranch, headerLabel)

	fe.startBlock(mergeLabel)
	return nil
}

// isAddressable reports whether e has a backing memory pointer that can be
// addressed directly via OpAccessChain without spilling.
func (fe *funcEmitter) isAddressable(e *shaderir.Expr) bool {
	switch e.Type {
	case shaderir.LocalVariable, shaderir.PrivateVariable, shaderir.WorkgroupVariable, shaderir.BindingVariable:
		return true
	case shaderir.FieldSelector:
		if len(e.Exprs) >= 2 && e.Exprs[1].Type == shaderir.StructMember {
			return fe.isAddressable(&e.Exprs[0])
		}
		return false
	case shaderir.Index:
		return len(e.Exprs) >= 1 && fe.isAddressable(&e.Exprs[0])
	}
	return false
}

func (fe *funcEmitter) emitPtr(e *shaderir.Expr) (ptrInfo, error) {
	switch e.Type {
	case shaderir.LocalVariable:
		slot, ok := fe.lookupLocal(e.Index)
		if !ok {
			return ptrInfo{}, fmt.Errorf("unknown local variable %d", e.Index)
		}
		return ptrInfo{
			ptrID:          slot.ptrID,
			storageClass:   storageClassFunction,
			irType:         slot.irType,
			pointeeSpvType: slot.spvType,
			isMemObj:       true,
		}, nil

	case shaderir.PrivateVariable:
		if e.Index < 0 || e.Index >= len(fe.b.privateVars) {
			return ptrInfo{}, fmt.Errorf("invalid private variable %d", e.Index)
		}
		t := fe.b.p.Privates[e.Index]
		spvT, err := fe.b.logicalType(t)
		if err != nil {
			return ptrInfo{}, err
		}
		return ptrInfo{
			ptrID:          fe.b.privateVars[e.Index],
			storageClass:   storageClassPrivate,
			irType:         t,
			pointeeSpvType: spvT,
			isMemObj:       true,
		}, nil

	case shaderir.WorkgroupVariable:
		if e.Index < 0 || e.Index >= len(fe.b.wgVars) {
			return ptrInfo{}, fmt.Errorf("invalid workgroup variable %d", e.Index)
		}
		t := fe.b.p.Workgroups[e.Index]
		spvT, err := fe.b.logicalType(t)
		if err != nil {
			return ptrInfo{}, err
		}
		return ptrInfo{
			ptrID:          fe.b.wgVars[e.Index],
			storageClass:   storageClassWorkgroup,
			irType:         t,
			pointeeSpvType: spvT,
			isMemObj:       true,
		}, nil

	case shaderir.BindingVariable:
		if e.Index < 0 || e.Index >= len(fe.b.bindingVars) {
			return ptrInfo{}, fmt.Errorf("invalid binding variable %d", e.Index)
		}
		bv := fe.b.bindingVars[e.Index]
		if bv.storageClass == storageClassUniformConstant {
			return ptrInfo{
				ptrID:          bv.varID,
				storageClass:   storageClassUniformConstant,
				irType:         bv.irType,
				pointeeSpvType: bv.innerTypeID,
				isMemObj:       true,
			}, nil
		}
		if bv.directStruct {
			return ptrInfo{
				ptrID:          bv.varID,
				storageClass:   bv.storageClass,
				irType:         bv.irType,
				pointeeSpvType: bv.blockTypeID,
				isLayout:       true,
				isUniform:      bv.isUniform,
				isMemObj:       true,
			}, nil
		}
		// Non-struct buffer binding: step into member 0 of the Block wrapper struct.
		ptrT := fe.b.ptrType(bv.storageClass, bv.innerTypeID)
		innerPtr := fe.b.allocID()
		fe.emit(opAccessChain, ptrT, innerPtr, bv.varID, fe.b.constI32(0))
		return ptrInfo{
			ptrID:          innerPtr,
			storageClass:   bv.storageClass,
			irType:         bv.irType,
			pointeeSpvType: bv.innerTypeID,
			isLayout:       true,
			isUniform:      bv.isUniform,
		}, nil

	case shaderir.FieldSelector:
		if len(e.Exprs) < 2 || e.Exprs[1].Type != shaderir.StructMember {
			return ptrInfo{}, fmt.Errorf("cannot take pointer to non-struct field")
		}
		base, err := fe.emitPtr(&e.Exprs[0])
		if err != nil {
			return ptrInfo{}, err
		}
		mIdx := e.Exprs[1].Index
		if base.irType.Main != shaderir.Struct || mIdx < 0 || mIdx >= len(base.irType.Sub) {
			return ptrInfo{}, fmt.Errorf("invalid struct member %d on %s", mIdx, base.irType)
		}
		fieldIR := base.irType.Sub[mIdx]
		var fieldSpv uint32
		if base.isLayout {
			fieldSpv, err = fe.b.layoutType(fieldIR, base.isUniform)
		} else {
			fieldSpv, err = fe.b.logicalType(fieldIR)
		}
		if err != nil {
			return ptrInfo{}, err
		}
		ptrT := fe.b.ptrType(base.storageClass, fieldSpv)
		fieldPtr := fe.b.allocID()
		fe.emit(opAccessChain, ptrT, fieldPtr, base.ptrID, fe.b.constI32(int32(mIdx)))
		return ptrInfo{
			ptrID:          fieldPtr,
			storageClass:   base.storageClass,
			irType:         fieldIR,
			pointeeSpvType: fieldSpv,
			isLayout:       base.isLayout,
			isUniform:      base.isUniform,
		}, nil

	case shaderir.Index:
		base, err := fe.emitPtr(&e.Exprs[0])
		if err != nil {
			return ptrInfo{}, err
		}
		idxID, idxT, err := fe.emitExpr(&e.Exprs[1], shaderir.Type{})
		if err != nil {
			return ptrInfo{}, err
		}
		if idxT.Main != shaderir.Int && idxT.Main != shaderir.Uint {
			idxID, err = fe.coerceLogical(idxID, idxT, shaderir.Type{Main: shaderir.Int})
			if err != nil {
				return ptrInfo{}, err
			}
		}
		var elemIR shaderir.Type
		switch {
		case base.irType.Main == shaderir.Array && len(base.irType.Sub) > 0:
			elemIR = base.irType.Sub[0]
		case base.irType.IsMatrix():
			elemIR = shaderir.Type{Main: shaderir.VectorOf(shaderir.Float, base.irType.MatrixRows())}
		case base.irType.VectorElementCount() > 0:
			elemIR = shaderir.Type{Main: base.irType.Scalar()}
		default:
			return ptrInfo{}, fmt.Errorf("cannot index pointer of type %s", base.irType)
		}
		var elemSpv uint32
		if base.isLayout {
			elemSpv, err = fe.b.layoutType(elemIR, base.isUniform)
		} else {
			elemSpv, err = fe.b.logicalType(elemIR)
		}
		if err != nil {
			return ptrInfo{}, err
		}
		ptrT := fe.b.ptrType(base.storageClass, elemSpv)
		elemPtr := fe.b.allocID()
		fe.emit(opAccessChain, ptrT, elemPtr, base.ptrID, idxID)
		return ptrInfo{
			ptrID:          elemPtr,
			storageClass:   base.storageClass,
			irType:         elemIR,
			pointeeSpvType: elemSpv,
			isLayout:       base.isLayout,
			isUniform:      base.isUniform,
		}, nil
	}
	return ptrInfo{}, fmt.Errorf("expression type %d is not addressable", e.Type)
}

func (fe *funcEmitter) convertSpvType(valID, srcSpv, dstSpv uint32) uint32 {
	if srcSpv == dstSpv {
		return valID
	}
	res := fe.b.allocID()
	fe.emit(opCopyLogical, dstSpv, res, valID)
	return res
}

func (fe *funcEmitter) coerceLogical(valID uint32, from, to shaderir.Type) (uint32, error) {
	if to.Main == shaderir.None || from.Equal(&to) {
		return valID, nil
	}
	// Atomic scalar aliases.
	if (from.Main == shaderir.AtomicInt && to.Main == shaderir.Int) ||
		(from.Main == shaderir.Int && to.Main == shaderir.AtomicInt) ||
		(from.Main == shaderir.AtomicUint && to.Main == shaderir.Uint) ||
		(from.Main == shaderir.Uint && to.Main == shaderir.AtomicUint) {
		return valID, nil
	}
	// Signed <-> unsigned bitcast coercion for untyped constants or mixed shift/index contexts.
	if (from.Main == shaderir.Int && to.Main == shaderir.Uint) ||
		(from.Main == shaderir.Uint && to.Main == shaderir.Int) ||
		(from.IsIntVector() && to.IsUintVector() && from.VectorElementCount() == to.VectorElementCount()) ||
		(from.IsUintVector() && to.IsIntVector() && from.VectorElementCount() == to.VectorElementCount()) {
		dstSpv, err := fe.b.logicalType(to)
		if err != nil {
			return 0, err
		}
		res := fe.b.allocID()
		fe.emit(opBitcast, dstSpv, res, valID)
		return res, nil
	}
	// Scalar -> vector splat.
	if n := to.VectorElementCount(); n > 0 && from.VectorElementCount() < 0 {
		elemT := shaderir.Type{Main: to.Scalar()}
		sID, err := fe.coerceLogical(valID, from, elemT)
		if err != nil {
			return 0, err
		}
		vecSpv, err := fe.b.logicalType(to)
		if err != nil {
			return 0, err
		}
		args := make([]uint32, 0, 2+n)
		args = append(args, vecSpv, fe.b.allocID())
		for range n {
			args = append(args, sID)
		}
		fe.emit(opCompositeConstruct, args...)
		return args[1], nil
	}
	return valID, nil
}

func (fe *funcEmitter) emitExpr(e *shaderir.Expr, hint shaderir.Type) (uint32, shaderir.Type, error) {
	switch e.Type {
	case shaderir.NumberExpr:
		unsigned := e.Unsigned
		if e.Const != nil && e.Const.Kind() == constant.Int && (hint.Main == shaderir.Uint || hint.Main == shaderir.AtomicUint) {
			unsigned = true
		}
		if e.Const != nil && e.Const.Kind() == constant.Int && hint.Main == shaderir.Float {
			f, _ := constant.Float64Val(constant.ToFloat(e.Const))
			return fe.b.constF32(float32(f)), shaderir.Type{Main: shaderir.Float}, nil
		}
		return fe.b.constFromValue(e.Const, unsigned)

	case shaderir.LocalVariable, shaderir.PrivateVariable, shaderir.WorkgroupVariable, shaderir.BindingVariable:
		ptr, err := fe.emitPtr(e)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		loaded := fe.b.allocID()
		fe.emit(opLoad, ptr.pointeeSpvType, loaded, ptr.ptrID)
		if ptr.isLayout {
			logT, err := fe.b.logicalType(ptr.irType)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			loaded = fe.convertSpvType(loaded, ptr.pointeeSpvType, logT)
		}
		return loaded, ptr.irType, nil

	case shaderir.BuiltinInput:
		bi := shaderir.StageBuiltin(e.Index)
		varID, err := fe.b.builtinInputVar(bi)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		irT := shaderir.TypeOf(e, fe)
		spvT, err := fe.b.logicalType(irT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opLoad, spvT, res, varID)
		return res, irT, nil

	case shaderir.StructConstruct:
		if e.StructType == nil {
			return 0, shaderir.Type{}, fmt.Errorf("StructConstruct missing StructType")
		}
		st := *e.StructType
		spvT, err := fe.b.logicalType(st)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		if len(e.Exprs) == 0 {
			return fe.b.constNull(spvT), st, nil
		}
		args := make([]uint32, 0, 2+len(e.Exprs))
		res := fe.b.allocID()
		args = append(args, spvT, res)
		for i := range e.Exprs {
			var fieldHint shaderir.Type
			if i < len(st.Sub) {
				fieldHint = st.Sub[i]
			}
			vID, vT, err := fe.emitExpr(&e.Exprs[i], fieldHint)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			if i < len(st.Sub) {
				vID, err = fe.coerceLogical(vID, vT, st.Sub[i])
				if err != nil {
					return 0, shaderir.Type{}, err
				}
			}
			args = append(args, vID)
		}
		fe.emit(opCompositeConstruct, args...)
		return res, st, nil

	case shaderir.Unary:
		return fe.emitUnary(e, hint)

	case shaderir.Binary:
		return fe.emitBinary(e, hint)

	case shaderir.Selection:
		return fe.emitSelection(e, hint)

	case shaderir.FieldSelector:
		return fe.emitFieldSelector(e)

	case shaderir.Index:
		return fe.emitIndex(e)

	case shaderir.Call:
		return fe.emitCall(e, hint)
	}
	return 0, shaderir.Type{}, fmt.Errorf("unsupported expression type %d", e.Type)
}

func (fe *funcEmitter) emitUnary(e *shaderir.Expr, hint shaderir.Type) (uint32, shaderir.Type, error) {
	vID, vT, err := fe.emitExpr(&e.Exprs[0], hint)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	spvT, err := fe.b.logicalType(vT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	switch e.Op {
	case shaderir.Add:
		return vID, vT, nil
	case shaderir.Sub:
		res := fe.b.allocID()
		if vT.Scalar() == shaderir.Float {
			fe.emit(opFNegate, spvT, res, vID)
		} else {
			fe.emit(opSNegate, spvT, res, vID)
		}
		return res, vT, nil
	case shaderir.NotOp:
		res := fe.b.allocID()
		fe.emit(opLogicalNot, fe.b.boolType(), res, vID)
		return res, shaderir.Type{Main: shaderir.Bool}, nil
	case shaderir.ComplementOp:
		res := fe.b.allocID()
		fe.emit(opNot, spvT, res, vID)
		return res, vT, nil
	default:
		return 0, shaderir.Type{}, fmt.Errorf("unsupported unary op %d", e.Op)
	}
}

func (fe *funcEmitter) emitBinary(e *shaderir.Expr, hint shaderir.Type) (uint32, shaderir.Type, error) {
	// Short-circuit boolean && and ||.
	if e.Op == shaderir.AndAnd || e.Op == shaderir.OrOr {
		return fe.emitShortCircuit(e)
	}

	lhsID, lhsT, err := fe.emitExpr(&e.Exprs[0], shaderir.Type{})
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	rhsHint := shaderir.Type{}
	if e.Op != shaderir.LeftShift && e.Op != shaderir.RightShift {
		if lhsT.Scalar() == shaderir.Uint {
			rhsHint = shaderir.Type{Main: shaderir.Uint}
		} else if lhsT.Scalar() == shaderir.Float {
			rhsHint = shaderir.Type{Main: shaderir.Float}
		}
	}
	rhsID, rhsT, err := fe.emitExpr(&e.Exprs[1], rhsHint)
	if err != nil {
		return 0, shaderir.Type{}, err
	}

	// Matrix multiplication.
	if e.Op == shaderir.MatrixMul {
		return fe.emitMatrixMul(lhsID, lhsT, rhsID, rhsT)
	}

	// Comparisons.
	switch e.Op {
	case shaderir.EqualOp, shaderir.NotEqualOp,
		shaderir.LessThanOp, shaderir.LessThanEqualOp,
		shaderir.GreaterThanOp, shaderir.GreaterThanEqualOp:
		commonT := unifyBinaryTypes(lhsT, rhsT, e.Exprs[0].Type == shaderir.NumberExpr, e.Exprs[1].Type == shaderir.NumberExpr)
		lhsID, err = fe.coerceLogical(lhsID, lhsT, commonT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		rhsID, err = fe.coerceLogical(rhsID, rhsT, commonT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res, err := fe.emitCompareOp(e.Op, lhsID, rhsID, commonT)
		return res, shaderir.Type{Main: shaderir.Bool}, err

	case shaderir.VectorEqualOp, shaderir.VectorNotEqualOp:
		commonT := unifyBinaryTypes(lhsT, rhsT, e.Exprs[0].Type == shaderir.NumberExpr, e.Exprs[1].Type == shaderir.NumberExpr)
		lhsID, err = fe.coerceLogical(lhsID, lhsT, commonT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		rhsID, err = fe.coerceLogical(rhsID, rhsT, commonT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		n := commonT.VectorElementCount()
		if n < 2 {
			op := shaderir.EqualOp
			if e.Op == shaderir.VectorNotEqualOp {
				op = shaderir.NotEqualOp
			}
			res, err := fe.emitCompareOp(op, lhsID, rhsID, commonT)
			return res, shaderir.Type{Main: shaderir.Bool}, err
		}
		bvecT := fe.b.vecType(fe.b.boolType(), uint32(n))
		cmpVec := fe.b.allocID()
		var cmpOp uint16
		if e.Op == shaderir.VectorEqualOp {
			if commonT.Scalar() == shaderir.Float {
				cmpOp = opFOrdEqual
			} else {
				cmpOp = opIEqual
			}
		} else {
			if commonT.Scalar() == shaderir.Float {
				cmpOp = opFUnordNotEqual
			} else {
				cmpOp = opINotEqual
			}
		}
		fe.emit(cmpOp, bvecT, cmpVec, lhsID, rhsID)
		res := fe.b.allocID()
		if e.Op == shaderir.VectorEqualOp {
			fe.emit(opAll, fe.b.boolType(), res, cmpVec)
		} else {
			fe.emit(opAny, fe.b.boolType(), res, cmpVec)
		}
		return res, shaderir.Type{Main: shaderir.Bool}, nil
	}

	// Shifts: result type is LHS type; RHS matches vector width (can be uint/int).
	if e.Op == shaderir.LeftShift || e.Op == shaderir.RightShift {
		if n := lhsT.VectorElementCount(); n > 0 && rhsT.VectorElementCount() < 0 {
			rhsTarget := shaderir.Type{Main: shaderir.VectorOf(rhsT.Scalar(), n)}
			rhsID, err = fe.coerceLogical(rhsID, rhsT, rhsTarget)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
		}
		spvT, err := fe.b.logicalType(lhsT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		switch {
		case e.Op == shaderir.LeftShift:
			fe.emit(opShiftLeftLogical, spvT, res, lhsID, rhsID)
		case lhsT.Scalar() == shaderir.Uint:
			fe.emit(opShiftRightLogical, spvT, res, lhsID, rhsID)
		default:
			fe.emit(opShiftRightArithmetic, spvT, res, lhsID, rhsID)
		}
		return res, lhsT, nil
	}

	// Matrix + Matrix and Matrix - Matrix (column-wise in SPIR-V).
	if lhsT.IsMatrix() && rhsT.IsMatrix() && (e.Op == shaderir.Add || e.Op == shaderir.Sub) {
		cols := lhsT.MatrixCols()
		rows := lhsT.MatrixRows()
		colSpv := fe.b.vecType(fe.b.floatType(), uint32(rows))
		matSpv, err := fe.b.logicalType(lhsT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		op := opFAdd
		if e.Op == shaderir.Sub {
			op = opFSub
		}
		colResults := make([]uint32, cols)
		for c := range cols {
			lc := fe.b.allocID()
			rc := fe.b.allocID()
			fe.emit(opCompositeExtract, colSpv, lc, lhsID, uint32(c))
			fe.emit(opCompositeExtract, colSpv, rc, rhsID, uint32(c))
			sum := fe.b.allocID()
			fe.emit(op, colSpv, sum, lc, rc)
			colResults[c] = sum
		}
		res := fe.b.allocID()
		args := append([]uint32{matSpv, res}, colResults...)
		fe.emit(opCompositeConstruct, args...)
		return res, lhsT, nil
	}

	// Component-wise arithmetic & bitwise ops (with scalar-vector broadcast).
	resT := unifyBinaryTypes(lhsT, rhsT, e.Exprs[0].Type == shaderir.NumberExpr, e.Exprs[1].Type == shaderir.NumberExpr)
	lhsID, err = fe.coerceLogical(lhsID, lhsT, resT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	rhsID, err = fe.coerceLogical(rhsID, rhsT, resT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	spvT, err := fe.b.logicalType(resT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}

	scalar := resT.Scalar()
	res := fe.b.allocID()
	switch e.Op {
	case shaderir.Add:
		if scalar == shaderir.Float {
			fe.emit(opFAdd, spvT, res, lhsID, rhsID)
		} else {
			fe.emit(opIAdd, spvT, res, lhsID, rhsID)
		}
	case shaderir.Sub:
		if scalar == shaderir.Float {
			fe.emit(opFSub, spvT, res, lhsID, rhsID)
		} else {
			fe.emit(opISub, spvT, res, lhsID, rhsID)
		}
	case shaderir.ComponentWiseMul:
		if scalar == shaderir.Float {
			fe.emit(opFMul, spvT, res, lhsID, rhsID)
		} else {
			fe.emit(opIMul, spvT, res, lhsID, rhsID)
		}
	case shaderir.Div:
		switch scalar {
		case shaderir.Float:
			fe.emit(opFDiv, spvT, res, lhsID, rhsID)
		case shaderir.Uint:
			fe.emit(opUDiv, spvT, res, lhsID, rhsID)
		default:
			fe.emit(opSDiv, spvT, res, lhsID, rhsID)
		}
	case shaderir.ModOp:
		switch scalar {
		case shaderir.Float:
			fe.emit(opFRem, spvT, res, lhsID, rhsID)
		case shaderir.Uint:
			fe.emit(opUMod, spvT, res, lhsID, rhsID)
		default:
			fe.emit(opSRem, spvT, res, lhsID, rhsID)
		}
	case shaderir.And:
		fe.emit(opBitwiseAnd, spvT, res, lhsID, rhsID)
	case shaderir.Or:
		fe.emit(opBitwiseOr, spvT, res, lhsID, rhsID)
	case shaderir.Xor:
		fe.emit(opBitwiseXor, spvT, res, lhsID, rhsID)
	case shaderir.AndNot:
		inv := fe.b.allocID()
		fe.emit(opNot, spvT, inv, rhsID)
		fe.emit(opBitwiseAnd, spvT, res, lhsID, inv)
	default:
		return 0, shaderir.Type{}, fmt.Errorf("unsupported binary op %d", e.Op)
	}
	return res, resT, nil
}

func unifyBinaryTypes(l, r shaderir.Type, lConst, rConst bool) shaderir.Type {
	lScalar := l.VectorElementCount() < 0 && !l.IsMatrix()
	rScalar := r.VectorElementCount() < 0 && !r.IsMatrix()
	switch {
	case lScalar && !rScalar:
		return r
	case rScalar && !lScalar:
		return l
	case lConst && !rConst:
		return r
	default:
		return l
	}
}

func (fe *funcEmitter) emitShortCircuit(e *shaderir.Expr) (uint32, shaderir.Type, error) {
	boolT := fe.b.boolType()
	lhsID, _, err := fe.emitExpr(&e.Exprs[0], shaderir.Type{Main: shaderir.Bool})
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	lhsBlock := fe.curBlockID
	rhsLabel := fe.b.allocID()
	mergeLabel := fe.b.allocID()

	fe.emit(opSelectionMerge, mergeLabel, selectionControlNone)
	if e.Op == shaderir.AndAnd {
		fe.emit(opBranchConditional, lhsID, rhsLabel, mergeLabel)
	} else {
		fe.emit(opBranchConditional, lhsID, mergeLabel, rhsLabel)
	}

	fe.startBlock(rhsLabel)
	rhsID, _, err := fe.emitExpr(&e.Exprs[1], shaderir.Type{Main: shaderir.Bool})
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	rhsEndBlock := fe.curBlockID
	fe.emit(opBranch, mergeLabel)

	fe.startBlock(mergeLabel)
	shortVal := fe.b.constBool(e.Op == shaderir.OrOr)
	res := fe.b.allocID()
	fe.emit(opPhi, boolT, res, shortVal, lhsBlock, rhsID, rhsEndBlock)
	return res, shaderir.Type{Main: shaderir.Bool}, nil
}

func (fe *funcEmitter) emitCompareOp(op shaderir.Op, lhsID, rhsID uint32, t shaderir.Type) (uint32, error) {
	boolT := fe.b.boolType()
	res := fe.b.allocID()
	scalar := t.Scalar()
	var spvOp uint16
	switch op {
	case shaderir.EqualOp:
		switch scalar {
		case shaderir.Bool:
			spvOp = opLogicalEqual
		case shaderir.Float:
			spvOp = opFOrdEqual
		default:
			spvOp = opIEqual
		}
	case shaderir.NotEqualOp:
		switch scalar {
		case shaderir.Bool:
			spvOp = opLogicalNotEqual
		case shaderir.Float:
			spvOp = opFUnordNotEqual
		default:
			spvOp = opINotEqual
		}
	case shaderir.LessThanOp:
		switch scalar {
		case shaderir.Float:
			spvOp = opFOrdLessThan
		case shaderir.Uint:
			spvOp = opULessThan
		default:
			spvOp = opSLessThan
		}
	case shaderir.LessThanEqualOp:
		switch scalar {
		case shaderir.Float:
			spvOp = opFOrdLessThanEqual
		case shaderir.Uint:
			spvOp = opULessThanEqual
		default:
			spvOp = opSLessThanEqual
		}
	case shaderir.GreaterThanOp:
		switch scalar {
		case shaderir.Float:
			spvOp = opFOrdGreaterThan
		case shaderir.Uint:
			spvOp = opUGreaterThan
		default:
			spvOp = opSGreaterThan
		}
	case shaderir.GreaterThanEqualOp:
		switch scalar {
		case shaderir.Float:
			spvOp = opFOrdGreaterThanEqual
		case shaderir.Uint:
			spvOp = opUGreaterThanEqual
		default:
			spvOp = opSGreaterThanEqual
		}
	default:
		return 0, fmt.Errorf("unsupported comparison op %d", op)
	}
	fe.emit(spvOp, boolT, res, lhsID, rhsID)
	return res, nil
}

func (fe *funcEmitter) emitMatrixMul(lhsID uint32, lhsT shaderir.Type, rhsID uint32, rhsT shaderir.Type) (uint32, shaderir.Type, error) {
	switch {
	case lhsT.IsMatrix() && rhsT.IsMatrix():
		resT := shaderir.Type{Main: shaderir.MatrixOf(rhsT.MatrixCols(), lhsT.MatrixRows())}
		spvT, err := fe.b.logicalType(resT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opMatrixTimesMatrix, spvT, res, lhsID, rhsID)
		return res, resT, nil

	case lhsT.IsMatrix() && rhsT.IsFloatVector():
		resT := shaderir.Type{Main: shaderir.VectorOf(shaderir.Float, lhsT.MatrixRows())}
		spvT, err := fe.b.logicalType(resT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opMatrixTimesVector, spvT, res, lhsID, rhsID)
		return res, resT, nil

	case lhsT.IsFloatVector() && rhsT.IsMatrix():
		resT := shaderir.Type{Main: shaderir.VectorOf(shaderir.Float, rhsT.MatrixCols())}
		spvT, err := fe.b.logicalType(resT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opVectorTimesMatrix, spvT, res, lhsID, rhsID)
		return res, resT, nil

	case lhsT.IsMatrix():
		spvT, err := fe.b.logicalType(lhsT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opMatrixTimesScalar, spvT, res, lhsID, rhsID)
		return res, lhsT, nil

	case rhsT.IsMatrix():
		spvT, err := fe.b.logicalType(rhsT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opMatrixTimesScalar, spvT, res, rhsID, lhsID)
		return res, rhsT, nil
	}
	return 0, shaderir.Type{}, fmt.Errorf("invalid matrix multiply %s * %s", lhsT, rhsT)
}

func (fe *funcEmitter) emitSelection(e *shaderir.Expr, hint shaderir.Type) (uint32, shaderir.Type, error) {
	condID, _, err := fe.emitExpr(&e.Exprs[0], shaderir.Type{Main: shaderir.Bool})
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	trueID, trueT, err := fe.emitExpr(&e.Exprs[1], hint)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	falseID, falseT, err := fe.emitExpr(&e.Exprs[2], trueT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	resT := unifyBinaryTypes(trueT, falseT, e.Exprs[1].Type == shaderir.NumberExpr, e.Exprs[2].Type == shaderir.NumberExpr)
	trueID, err = fe.coerceLogical(trueID, trueT, resT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	falseID, err = fe.coerceLogical(falseID, falseT, resT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	spvT, err := fe.b.logicalType(resT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	res := fe.b.allocID()
	fe.emit(opSelect, spvT, res, condID, trueID, falseID)
	return res, resT, nil
}

func swizzleIndex(c byte) int {
	switch c {
	case 'x', 'r', 's':
		return 0
	case 'y', 'g', 't':
		return 1
	case 'z', 'b', 'p':
		return 2
	case 'w', 'a', 'q':
		return 3
	default:
		return -1
	}
}

func (fe *funcEmitter) emitFieldSelector(e *shaderir.Expr) (uint32, shaderir.Type, error) {
	member := e.Exprs[1]
	switch member.Type {
	case shaderir.StructMember:
		// Prefer pointer access chain when addressable (avoids loading entire storage buffer/struct).
		if fe.isAddressable(e) {
			ptr, err := fe.emitPtr(e)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			loaded := fe.b.allocID()
			fe.emit(opLoad, ptr.pointeeSpvType, loaded, ptr.ptrID)
			if ptr.isLayout {
				logT, err := fe.b.logicalType(ptr.irType)
				if err != nil {
					return 0, shaderir.Type{}, err
				}
				loaded = fe.convertSpvType(loaded, ptr.pointeeSpvType, logT)
			}
			return loaded, ptr.irType, nil
		}
		baseID, baseT, err := fe.emitExpr(&e.Exprs[0], shaderir.Type{})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		if baseT.Main != shaderir.Struct || member.Index < 0 || member.Index >= len(baseT.Sub) {
			return 0, shaderir.Type{}, fmt.Errorf("invalid struct member %d on %s", member.Index, baseT)
		}
		fieldT := baseT.Sub[member.Index]
		fieldSpv, err := fe.b.logicalType(fieldT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opCompositeExtract, fieldSpv, res, baseID, uint32(member.Index))
		return res, fieldT, nil

	case shaderir.SwizzlingExpr:
		baseID, baseT, err := fe.emitExpr(&e.Exprs[0], shaderir.Type{})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		sw := member.Swizzling
		if len(sw) == 0 || len(sw) > 4 {
			return 0, shaderir.Type{}, fmt.Errorf("invalid swizzle %q", sw)
		}
		resT := shaderir.Type{Main: shaderir.VectorOf(baseT.Scalar(), len(sw))}
		resSpv, err := fe.b.logicalType(resT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		if len(sw) == 1 {
			idx := swizzleIndex(sw[0])
			if idx < 0 {
				return 0, shaderir.Type{}, fmt.Errorf("invalid swizzle %q", sw)
			}
			res := fe.b.allocID()
			fe.emit(opCompositeExtract, resSpv, res, baseID, uint32(idx))
			return res, resT, nil
		}
		res := fe.b.allocID()
		args := make([]uint32, 0, 4+len(sw))
		args = append(args, resSpv, res, baseID, baseID)
		for i := 0; i < len(sw); i++ {
			idx := swizzleIndex(sw[i])
			if idx < 0 {
				return 0, shaderir.Type{}, fmt.Errorf("invalid swizzle %q", sw)
			}
			args = append(args, uint32(idx))
		}
		fe.emit(opVectorShuffle, args...)
		return res, resT, nil
	}
	return 0, shaderir.Type{}, fmt.Errorf("unsupported field selector member type %d", member.Type)
}

func (fe *funcEmitter) emitIndex(e *shaderir.Expr) (uint32, shaderir.Type, error) {
	// Prefer pointer access chain when addressable (required for runtime arrays and avoids copying large arrays).
	if fe.isAddressable(e) {
		ptr, err := fe.emitPtr(e)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		loaded := fe.b.allocID()
		fe.emit(opLoad, ptr.pointeeSpvType, loaded, ptr.ptrID)
		if ptr.isLayout {
			logT, err := fe.b.logicalType(ptr.irType)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			loaded = fe.convertSpvType(loaded, ptr.pointeeSpvType, logT)
		}
		return loaded, ptr.irType, nil
	}

	// Indexing an rvalue (e.g. pair(x)[i], make_mats(x)[1], (a + b)[i]).
	baseID, baseT, err := fe.emitExpr(&e.Exprs[0], shaderir.Type{})
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	var elemT shaderir.Type
	switch {
	case baseT.Main == shaderir.Array && len(baseT.Sub) > 0:
		elemT = baseT.Sub[0]
	case baseT.IsMatrix():
		elemT = shaderir.Type{Main: shaderir.VectorOf(shaderir.Float, baseT.MatrixRows())}
	case baseT.VectorElementCount() > 0:
		elemT = shaderir.Type{Main: baseT.Scalar()}
	default:
		return 0, shaderir.Type{}, fmt.Errorf("cannot index value of type %s", baseT)
	}
	elemSpv, err := fe.b.logicalType(elemT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}

	if e.Exprs[1].Type == shaderir.NumberExpr && e.Exprs[1].Const != nil && e.Exprs[1].Const.Kind() == constant.Int {
		k, _ := constant.Int64Val(e.Exprs[1].Const)
		res := fe.b.allocID()
		fe.emit(opCompositeExtract, elemSpv, res, baseID, uint32(k))
		return res, elemT, nil
	}

	idxID, _, err := fe.emitExpr(&e.Exprs[1], shaderir.Type{})
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	if baseT.VectorElementCount() > 0 {
		res := fe.b.allocID()
		fe.emit(opVectorExtractDynamic, elemSpv, res, baseID, idxID)
		return res, elemT, nil
	}

	// Dynamic index on an rvalue array or matrix: spill to a Function temporary.
	baseSpv, err := fe.b.logicalType(baseT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	tmpVar := fe.allocLocalVar(baseSpv)
	fe.emit(opStore, tmpVar, baseID)
	elemPtrT := fe.b.ptrType(storageClassFunction, elemSpv)
	elemPtr := fe.b.allocID()
	fe.emit(opAccessChain, elemPtrT, elemPtr, tmpVar, idxID)
	res := fe.b.allocID()
	fe.emit(opLoad, elemSpv, res, elemPtr)
	return res, elemT, nil
}

func (fe *funcEmitter) emitCall(e *shaderir.Expr, hint shaderir.Type) (uint32, shaderir.Type, error) {
	callee := e.Exprs[0]
	if callee.Type == shaderir.FunctionExpr {
		return fe.emitUserCall(callee.Index, e.Exprs[1:])
	}
	if callee.Type != shaderir.BuiltinFuncExpr {
		return 0, shaderir.Type{}, fmt.Errorf("unsupported call target type %d", callee.Type)
	}
	return fe.emitBuiltinCall(e, callee.BuiltinFunc, e.Exprs[1:], hint)
}

func (fe *funcEmitter) emitUserCall(fnIdx int, args []shaderir.Expr) (uint32, shaderir.Type, error) {
	fn := fe.b.funcByIdx[fnIdx]
	if fn == nil {
		return 0, shaderir.Type{}, fmt.Errorf("unknown helper function F%d", fnIdx)
	}
	fnID, ok := fe.b.funcIDs[fnIdx]
	if !ok {
		return 0, shaderir.Type{}, fmt.Errorf("helper function F%d was not declared", fnIdx)
	}

	type copyBack struct {
		dstPtr  ptrInfo
		tmpVar  uint32
		logSpvT uint32
	}
	var copyBacks []copyBack

	callArgs := make([]uint32, len(args))
	for i := range args {
		if i < len(fn.InParams) && fn.InParams[i].IsPtr() {
			ptr, err := fe.emitPtr(&args[i])
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			// Under Logical addressing, OpFunctionCall only accepts a memory
			// object declaration (OpVariable or OpFunctionParameter) of matching
			// storage class (Function). Pass directly when possible (essential
			// for non-copyable RayQuery); otherwise copy-in/copy-out via a temp.
			if ptr.isMemObj && ptr.storageClass == storageClassFunction {
				callArgs[i] = ptr.ptrID
			} else {
				logSpv, err := fe.b.logicalType(ptr.irType)
				if err != nil {
					return 0, shaderir.Type{}, err
				}
				val := fe.b.allocID()
				fe.emit(opLoad, ptr.pointeeSpvType, val, ptr.ptrID)
				if ptr.isLayout {
					val = fe.convertSpvType(val, ptr.pointeeSpvType, logSpv)
				}
				tmp := fe.allocLocalVar(logSpv)
				fe.emit(opStore, tmp, val)
				callArgs[i] = tmp
				copyBacks = append(copyBacks, copyBack{dstPtr: ptr, tmpVar: tmp, logSpvT: logSpv})
			}
			continue
		}
		var paramHint shaderir.Type
		if i < len(fn.InParams) {
			paramHint = fn.InParams[i]
		}
		vID, vT, err := fe.emitExpr(&args[i], paramHint)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		if i < len(fn.InParams) {
			vID, err = fe.coerceLogical(vID, vT, fn.InParams[i])
			if err != nil {
				return 0, shaderir.Type{}, err
			}
		}
		callArgs[i] = vID
	}

	retSpv, err := fe.b.logicalType(fn.Return)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	res := fe.b.allocID()
	ops := make([]uint32, 0, 3+len(callArgs))
	ops = append(ops, retSpv, res, fnID)
	ops = append(ops, callArgs...)
	fe.emit(opFunctionCall, ops...)

	for _, cb := range copyBacks {
		updated := fe.b.allocID()
		fe.emit(opLoad, cb.logSpvT, updated, cb.tmpVar)
		storeVal := fe.convertSpvType(updated, cb.logSpvT, cb.dstPtr.pointeeSpvType)
		fe.emit(opStore, cb.dstPtr.ptrID, storeVal)
	}

	return res, fn.Return, nil
}

func (fe *funcEmitter) emitBuiltinCall(callExpr *shaderir.Expr, bf shaderir.BuiltinFunc, args []shaderir.Expr, hint shaderir.Type) (uint32, shaderir.Type, error) {
	switch bf {
	// Barriers.
	case shaderir.WorkgroupBarrier:
		fe.emit(opControlBarrier,
			fe.b.constU32(scopeWorkgroup),
			fe.b.constU32(scopeWorkgroup),
			fe.b.constU32(memSemAcquireRelease|memSemWorkgroupMemory),
		)
		return 0, shaderir.Type{}, nil
	case shaderir.StorageBarrier:
		fe.emit(opControlBarrier,
			fe.b.constU32(scopeWorkgroup),
			fe.b.constU32(scopeWorkgroup),
			fe.b.constU32(memSemAcquireRelease|memSemUniformMemory),
		)
		return 0, shaderir.Type{}, nil

	// Array length.
	case shaderir.ArrayLength:
		return fe.emitArrayLength(&args[0])

	// Atomics.
	case shaderir.AtomicLoad, shaderir.AtomicStore,
		shaderir.AtomicAdd, shaderir.AtomicSub,
		shaderir.AtomicMax, shaderir.AtomicMin,
		shaderir.AtomicAnd, shaderir.AtomicOr, shaderir.AtomicXor,
		shaderir.AtomicExchange, shaderir.AtomicCompareExchangeWeak:
		return fe.emitAtomic(callExpr, bf, args)

	// Ray queries (SPV_KHR_ray_query).
	case shaderir.RayQueryInitialize:
		return 0, shaderir.Type{}, fe.emitRayQueryInitialize(&args[0], &args[1], &args[2])
	case shaderir.RayQueryProceed:
		id, err := fe.emitRayQueryProceed(&args[0])
		return id, shaderir.Type{Main: shaderir.Bool}, err
	case shaderir.RayQueryConfirmIntersection:
		return 0, shaderir.Type{}, fe.emitRayQueryConfirmIntersection(&args[0])
	case shaderir.RayQueryTerminate:
		return 0, shaderir.Type{}, fe.emitRayQueryTerminate(&args[0])
	case shaderir.RayQueryGetCommittedIntersection:
		id, err := fe.emitRayQueryGetIntersection(&args[0], true)
		return id, shaderir.RayIntersectionType(), err
	case shaderir.RayQueryGetCandidateIntersection:
		id, err := fe.emitRayQueryGetIntersection(&args[0], false)
		return id, shaderir.RayIntersectionType(), err

	// Textures in compute shaders.
	case shaderir.TextureStore, shaderir.TextureLoad, shaderir.TextureDimensions,
		shaderir.TextureSampleLevel, shaderir.TextureSampleCompareLevel:
		return fe.emitTextureBuiltin(bf, args)

	// Scalar conversions.
	case shaderir.BoolF:
		return fe.emitScalarConvert(args, shaderir.Type{Main: shaderir.Bool})
	case shaderir.IntF:
		return fe.emitScalarConvert(args, shaderir.Type{Main: shaderir.Int})
	case shaderir.UintF:
		return fe.emitScalarConvert(args, shaderir.Type{Main: shaderir.Uint})
	case shaderir.FloatF:
		return fe.emitScalarConvert(args, shaderir.Type{Main: shaderir.Float})

	// Vector constructors / conversions.
	case shaderir.Vec2F:
		return fe.emitVectorConstruct(args, shaderir.Type{Main: shaderir.Vec2})
	case shaderir.Vec3F:
		return fe.emitVectorConstruct(args, shaderir.Type{Main: shaderir.Vec3})
	case shaderir.Vec4F:
		return fe.emitVectorConstruct(args, shaderir.Type{Main: shaderir.Vec4})
	case shaderir.IVec2F:
		return fe.emitVectorConstruct(args, shaderir.Type{Main: shaderir.IVec2})
	case shaderir.IVec3F:
		return fe.emitVectorConstruct(args, shaderir.Type{Main: shaderir.IVec3})
	case shaderir.IVec4F:
		return fe.emitVectorConstruct(args, shaderir.Type{Main: shaderir.IVec4})
	case shaderir.UVec2F:
		return fe.emitVectorConstruct(args, shaderir.Type{Main: shaderir.UVec2})
	case shaderir.UVec3F:
		return fe.emitVectorConstruct(args, shaderir.Type{Main: shaderir.UVec3})
	case shaderir.UVec4F:
		return fe.emitVectorConstruct(args, shaderir.Type{Main: shaderir.UVec4})

	// Matrix constructors.
	case shaderir.Mat2F:
		return fe.emitMatrixConstruct(args, shaderir.Type{Main: shaderir.Mat2})
	case shaderir.Mat3F:
		return fe.emitMatrixConstruct(args, shaderir.Type{Main: shaderir.Mat3})
	case shaderir.Mat4F:
		return fe.emitMatrixConstruct(args, shaderir.Type{Main: shaderir.Mat4})
	case shaderir.Mat2x3F:
		return fe.emitMatrixConstruct(args, shaderir.Type{Main: shaderir.Mat2x3})
	case shaderir.Mat2x4F:
		return fe.emitMatrixConstruct(args, shaderir.Type{Main: shaderir.Mat2x4})
	case shaderir.Mat3x2F:
		return fe.emitMatrixConstruct(args, shaderir.Type{Main: shaderir.Mat3x2})
	case shaderir.Mat3x4F:
		return fe.emitMatrixConstruct(args, shaderir.Type{Main: shaderir.Mat3x4})
	case shaderir.Mat4x2F:
		return fe.emitMatrixConstruct(args, shaderir.Type{Main: shaderir.Mat4x2})
	case shaderir.Mat4x3F:
		return fe.emitMatrixConstruct(args, shaderir.Type{Main: shaderir.Mat4x3})

	// Bitcasts.
	case shaderir.FloatBitsToInt, shaderir.FloatBitsToUint, shaderir.IntBitsToFloat, shaderir.UintBitsToFloat:
		srcID, srcT, err := fe.emitExpr(&args[0], shaderir.Type{})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		var dstT shaderir.Type
		if callExpr.CastType != nil {
			dstT = *callExpr.CastType
		} else {
			s := shaderir.Float
			switch bf {
			case shaderir.FloatBitsToInt:
				s = shaderir.Int
			case shaderir.FloatBitsToUint:
				s = shaderir.Uint
			}
			if n := srcT.VectorElementCount(); n >= 2 {
				dstT = shaderir.Type{Main: shaderir.VectorOf(s, n)}
			} else {
				dstT = shaderir.Type{Main: s}
			}
		}
		dstSpv, err := fe.b.logicalType(dstT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opBitcast, dstSpv, res, srcID)
		return res, dstT, nil

	// Len / Cap on fixed arrays.
	case shaderir.Len, shaderir.Cap:
		t := shaderir.TypeOf(&args[0], fe)
		return fe.b.constI32(int32(t.Length)), shaderir.Type{Main: shaderir.Int}, nil

	// Core SPIR-V math built-ins.
	case shaderir.Dot:
		aID, aT, err := fe.emitExpr(&args[0], shaderir.Type{})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		bID, bT, err := fe.emitExpr(&args[1], aT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		bID, err = fe.coerceLogical(bID, bT, aT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		if aT.VectorElementCount() >= 2 {
			fe.emit(opDot, fe.b.floatType(), res, aID, bID)
		} else {
			fe.emit(opFMul, fe.b.floatType(), res, aID, bID)
		}
		return res, shaderir.Type{Main: shaderir.Float}, nil

	case shaderir.Transpose:
		mID, mT, err := fe.emitExpr(&args[0], shaderir.Type{})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		resT := shaderir.Type{Main: shaderir.MatrixOf(mT.MatrixRows(), mT.MatrixCols())}
		resSpv, err := fe.b.logicalType(resT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opTranspose, resSpv, res, mID)
		return res, resT, nil

	case shaderir.Mod:
		aID, aT, err := fe.emitExpr(&args[0], shaderir.Type{})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		bID, bT, err := fe.emitExpr(&args[1], aT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		bID, err = fe.coerceLogical(bID, bT, aT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		spvT, err := fe.b.logicalType(aT)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opFMod, spvT, res, aID, bID)
		return res, aT, nil
	}

	// GLSL.std.450 extended math built-ins.
	return fe.emitGLSLMath(bf, args)
}

func (fe *funcEmitter) emitGLSLMath(bf shaderir.BuiltinFunc, args []shaderir.Expr) (uint32, shaderir.Type, error) {
	vals := make([]uint32, len(args))
	types := make([]shaderir.Type, len(args))
	for i := range args {
		id, t, err := fe.emitExpr(&args[i], shaderir.Type{})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		vals[i] = id
		types[i] = t
	}
	if len(vals) == 0 {
		return 0, shaderir.Type{}, fmt.Errorf("builtin %s requires arguments", bf)
	}

	// Determine primary result type.
	resT := types[0]
	switch bf {
	case shaderir.Step:
		resT = types[1]
	case shaderir.Smoothstep:
		resT = types[2]
	case shaderir.Length, shaderir.Distance, shaderir.Determinant:
		resT = shaderir.Type{Main: shaderir.Float}
	case shaderir.Cross:
		resT = shaderir.Type{Main: shaderir.Vec3}
	}

	// Broadcast scalar arguments to match vector width where GLSL.std.450 expects matching operand types.
	switch bf {
	case shaderir.Min, shaderir.Max, shaderir.Clamp, shaderir.Mix, shaderir.Step, shaderir.Smoothstep, shaderir.Pow, shaderir.Atan2:
		for i := range vals {
			var err error
			vals[i], err = fe.coerceLogical(vals[i], types[i], resT)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
		}
	case shaderir.Distance, shaderir.Cross, shaderir.Reflect, shaderir.Faceforward:
		for i := range vals {
			var err error
			vals[i], err = fe.coerceLogical(vals[i], types[i], types[0])
			if err != nil {
				return 0, shaderir.Type{}, err
			}
		}
	case shaderir.Refract:
		var err error
		vals[1], err = fe.coerceLogical(vals[1], types[1], types[0])
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		vals[2], err = fe.coerceLogical(vals[2], types[2], shaderir.Type{Main: shaderir.Float})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
	}

	var extOp uint32
	scalar := resT.Scalar()
	switch bf {
	case shaderir.Radians:
		extOp = glslRadians
	case shaderir.Degrees:
		extOp = glslDegrees
	case shaderir.Sin:
		extOp = glslSin
	case shaderir.Cos:
		extOp = glslCos
	case shaderir.Tan:
		extOp = glslTan
	case shaderir.Asin:
		extOp = glslAsin
	case shaderir.Acos:
		extOp = glslAcos
	case shaderir.Atan:
		extOp = glslAtan
	case shaderir.Atan2:
		extOp = glslAtan2
	case shaderir.Sinh:
		extOp = glslSinh
	case shaderir.Cosh:
		extOp = glslCosh
	case shaderir.Tanh:
		extOp = glslTanh
	case shaderir.Pow:
		extOp = glslPow
	case shaderir.Exp:
		extOp = glslExp
	case shaderir.Log:
		extOp = glslLog
	case shaderir.Exp2:
		extOp = glslExp2
	case shaderir.Log2:
		extOp = glslLog2
	case shaderir.Sqrt:
		extOp = glslSqrt
	case shaderir.Inversesqrt:
		extOp = glslInverseSqrt
	case shaderir.Floor:
		extOp = glslFloor
	case shaderir.Ceil:
		extOp = glslCeil
	case shaderir.Fract:
		extOp = glslFract
	case shaderir.Trunc:
		extOp = glslTrunc
	case shaderir.RoundEven:
		extOp = glslRoundEven
	case shaderir.Determinant:
		extOp = glslDeterminant
	case shaderir.Abs:
		switch scalar {
		case shaderir.Float:
			extOp = glslFAbs
		case shaderir.Uint:
			return vals[0], resT, nil
		default:
			extOp = glslSAbs
		}
	case shaderir.Sign:
		if scalar == shaderir.Float {
			extOp = glslFSign
		} else {
			extOp = glslSSign
		}
	case shaderir.Min:
		switch scalar {
		case shaderir.Float:
			extOp = glslFMin
		case shaderir.Uint:
			extOp = glslUMin
		default:
			extOp = glslSMin
		}
	case shaderir.Max:
		switch scalar {
		case shaderir.Float:
			extOp = glslFMax
		case shaderir.Uint:
			extOp = glslUMax
		default:
			extOp = glslSMax
		}
	case shaderir.Clamp:
		switch scalar {
		case shaderir.Float:
			extOp = glslFClamp
		case shaderir.Uint:
			extOp = glslUClamp
		default:
			extOp = glslSClamp
		}
	case shaderir.Mix:
		extOp = glslFMix
	case shaderir.Step:
		extOp = glslStep
	case shaderir.Smoothstep:
		extOp = glslSmoothStep
	case shaderir.Length:
		extOp = glslLength
	case shaderir.Distance:
		extOp = glslDistance
	case shaderir.Cross:
		extOp = glslCross
	case shaderir.Normalize:
		extOp = glslNormalize
	case shaderir.Faceforward:
		extOp = glslFaceForward
	case shaderir.Reflect:
		extOp = glslReflect
	case shaderir.Refract:
		extOp = glslRefract
	default:
		return 0, shaderir.Type{}, fmt.Errorf("unsupported builtin function %q", bf)
	}

	resSpv, err := fe.b.logicalType(resT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	res := fe.b.allocID()
	ops := make([]uint32, 0, 4+len(vals))
	ops = append(ops, resSpv, res, fe.b.glslExtID, extOp)
	ops = append(ops, vals...)
	fe.emit(opExtInst, ops...)
	return res, resT, nil
}

func (fe *funcEmitter) emitScalarConvert(args []shaderir.Expr, dst shaderir.Type) (uint32, shaderir.Type, error) {
	dstSpv, err := fe.b.logicalType(dst)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	if len(args) == 0 {
		return fe.b.constNull(dstSpv), dst, nil
	}
	srcID, srcT, err := fe.emitExpr(&args[0], shaderir.Type{})
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	id, err := fe.convertScalarID(srcID, srcT.Main, dst.Main)
	return id, dst, err
}

func (fe *funcEmitter) convertScalarID(srcID uint32, from, to shaderir.BasicType) (uint32, error) {
	if from == shaderir.AtomicInt {
		from = shaderir.Int
	} else if from == shaderir.AtomicUint {
		from = shaderir.Uint
	}
	if from == to {
		return srcID, nil
	}
	dstSpv, err := fe.b.logicalType(shaderir.Type{Main: to})
	if err != nil {
		return 0, err
	}
	res := fe.b.allocID()
	switch to {
	case shaderir.Bool:
		switch from {
		case shaderir.Float:
			fe.emit(opFUnordNotEqual, dstSpv, res, srcID, fe.b.constF32(0))
		case shaderir.Uint:
			fe.emit(opINotEqual, dstSpv, res, srcID, fe.b.constU32(0))
		default:
			fe.emit(opINotEqual, dstSpv, res, srcID, fe.b.constI32(0))
		}
	case shaderir.Int:
		switch from {
		case shaderir.Uint:
			fe.emit(opBitcast, dstSpv, res, srcID)
		case shaderir.Float:
			fe.emit(opConvertFToS, dstSpv, res, srcID)
		case shaderir.Bool:
			fe.emit(opSelect, dstSpv, res, srcID, fe.b.constI32(1), fe.b.constI32(0))
		default:
			return 0, fmt.Errorf("cannot convert %v to int", from)
		}
	case shaderir.Uint:
		switch from {
		case shaderir.Int:
			fe.emit(opBitcast, dstSpv, res, srcID)
		case shaderir.Float:
			fe.emit(opConvertFToU, dstSpv, res, srcID)
		case shaderir.Bool:
			fe.emit(opSelect, dstSpv, res, srcID, fe.b.constU32(1), fe.b.constU32(0))
		default:
			return 0, fmt.Errorf("cannot convert %v to uint", from)
		}
	case shaderir.Float:
		switch from {
		case shaderir.Int:
			fe.emit(opConvertSToF, dstSpv, res, srcID)
		case shaderir.Uint:
			fe.emit(opConvertUToF, dstSpv, res, srcID)
		case shaderir.Bool:
			fe.emit(opSelect, dstSpv, res, srcID, fe.b.constF32(1), fe.b.constF32(0))
		default:
			return 0, fmt.Errorf("cannot convert %v to float", from)
		}
	default:
		return 0, fmt.Errorf("unsupported scalar conversion %v -> %v", from, to)
	}
	return res, nil
}

func (fe *funcEmitter) emitVectorConstruct(args []shaderir.Expr, dst shaderir.Type) (uint32, shaderir.Type, error) {
	dstSpv, err := fe.b.logicalType(dst)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	n := dst.VectorElementCount()
	dstScalar := dst.Scalar()
	if len(args) == 0 {
		return fe.b.constNull(dstSpv), dst, nil
	}

	// Single argument: splat or element-wise vector conversion.
	if len(args) == 1 {
		srcID, srcT, err := fe.emitExpr(&args[0], shaderir.Type{Main: dstScalar})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		if srcT.VectorElementCount() == n {
			if srcT.Main == dst.Main {
				return srcID, dst, nil
			}
			res := fe.b.allocID()
			switch {
			case srcT.Scalar() == shaderir.Float && dstScalar == shaderir.Int:
				fe.emit(opConvertFToS, dstSpv, res, srcID)
			case srcT.Scalar() == shaderir.Float && dstScalar == shaderir.Uint:
				fe.emit(opConvertFToU, dstSpv, res, srcID)
			case srcT.Scalar() == shaderir.Int && dstScalar == shaderir.Float:
				fe.emit(opConvertSToF, dstSpv, res, srcID)
			case srcT.Scalar() == shaderir.Uint && dstScalar == shaderir.Float:
				fe.emit(opConvertUToF, dstSpv, res, srcID)
			default:
				fe.emit(opBitcast, dstSpv, res, srcID)
			}
			return res, dst, nil
		}
		// Splat scalar.
		elemID, err := fe.convertScalarID(srcID, srcT.Main, dstScalar)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		ops := make([]uint32, 0, 2+n)
		ops = append(ops, dstSpv, res)
		for range n {
			ops = append(ops, elemID)
		}
		fe.emit(opCompositeConstruct, ops...)
		return res, dst, nil
	}

	// Multiple arguments (mix of scalars and sub-vectors).
	comps := make([]uint32, 0, n)
	for i := range args {
		aID, aT, err := fe.emitExpr(&args[i], shaderir.Type{Main: dstScalar})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		if k := aT.VectorElementCount(); k >= 2 {
			if aT.Scalar() != dstScalar {
				subDst := shaderir.Type{Main: shaderir.VectorOf(dstScalar, k)}
				subSpv, err := fe.b.logicalType(subDst)
				if err != nil {
					return 0, shaderir.Type{}, err
				}
				conv := fe.b.allocID()
				switch {
				case aT.Scalar() == shaderir.Float && dstScalar == shaderir.Int:
					fe.emit(opConvertFToS, subSpv, conv, aID)
				case aT.Scalar() == shaderir.Float && dstScalar == shaderir.Uint:
					fe.emit(opConvertFToU, subSpv, conv, aID)
				case aT.Scalar() == shaderir.Int && dstScalar == shaderir.Float:
					fe.emit(opConvertSToF, subSpv, conv, aID)
				case aT.Scalar() == shaderir.Uint && dstScalar == shaderir.Float:
					fe.emit(opConvertUToF, subSpv, conv, aID)
				default:
					fe.emit(opBitcast, subSpv, conv, aID)
				}
				aID = conv
			}
			comps = append(comps, aID)
		} else {
			cID, err := fe.convertScalarID(aID, aT.Main, dstScalar)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			comps = append(comps, cID)
		}
	}
	res := fe.b.allocID()
	ops := make([]uint32, 0, 2+len(comps))
	ops = append(ops, dstSpv, res)
	ops = append(ops, comps...)
	fe.emit(opCompositeConstruct, ops...)
	return res, dst, nil
}

func (fe *funcEmitter) emitMatrixConstruct(args []shaderir.Expr, dst shaderir.Type) (uint32, shaderir.Type, error) {
	dstSpv, err := fe.b.logicalType(dst)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	cols := dst.MatrixCols()
	rows := dst.MatrixRows()
	colT := shaderir.Type{Main: shaderir.VectorOf(shaderir.Float, rows)}
	colSpv, err := fe.b.logicalType(colT)
	if err != nil {
		return 0, shaderir.Type{}, err
	}

	if len(args) == 0 {
		return fe.b.constNull(dstSpv), dst, nil
	}

	if len(args) == 1 {
		aID, aT, err := fe.emitExpr(&args[0], shaderir.Type{Main: shaderir.Float})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		if aT.Main == dst.Main {
			return aID, dst, nil
		}
		if aT.IsMatrix() {
			// Reshape matrix (pad with identity diagonal).
			srcCols, srcRows := aT.MatrixCols(), aT.MatrixRows()
			srcColSpv := fe.b.vecType(fe.b.floatType(), uint32(srcRows))
			colIDs := make([]uint32, cols)
			for c := range cols {
				var srcCol uint32
				if c < srcCols {
					srcCol = fe.b.allocID()
					fe.emit(opCompositeExtract, srcColSpv, srcCol, aID, uint32(c))
				}
				elems := make([]uint32, rows)
				for r := range rows {
					if c < srcCols && r < srcRows {
						el := fe.b.allocID()
						fe.emit(opCompositeExtract, fe.b.floatType(), el, srcCol, uint32(r))
						elems[r] = el
					} else if c == r {
						elems[r] = fe.b.constF32(1)
					} else {
						elems[r] = fe.b.constF32(0)
					}
				}
				cid := fe.b.allocID()
				fe.emit(opCompositeConstruct, append([]uint32{colSpv, cid}, elems...)...)
				colIDs[c] = cid
			}
			res := fe.b.allocID()
			fe.emit(opCompositeConstruct, append([]uint32{dstSpv, res}, colIDs...)...)
			return res, dst, nil
		}
		// Diagonal matrix from scalar.
		diag, err := fe.convertScalarID(aID, aT.Main, shaderir.Float)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		zero := fe.b.constF32(0)
		colIDs := make([]uint32, cols)
		for c := range cols {
			elems := make([]uint32, rows)
			for r := range rows {
				if c == r {
					elems[r] = diag
				} else {
					elems[r] = zero
				}
			}
			cid := fe.b.allocID()
			fe.emit(opCompositeConstruct, append([]uint32{colSpv, cid}, elems...)...)
			colIDs[c] = cid
		}
		res := fe.b.allocID()
		fe.emit(opCompositeConstruct, append([]uint32{dstSpv, res}, colIDs...)...)
		return res, dst, nil
	}

	// Column vectors.
	if len(args) == cols {
		colIDs := make([]uint32, cols)
		for c := range cols {
			cid, ct, err := fe.emitExpr(&args[c], colT)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			cid, err = fe.coerceLogical(cid, ct, colT)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			colIDs[c] = cid
		}
		res := fe.b.allocID()
		fe.emit(opCompositeConstruct, append([]uint32{dstSpv, res}, colIDs...)...)
		return res, dst, nil
	}

	// Flat column-major scalar arguments (cols * rows).
	if len(args) == cols*rows {
		colIDs := make([]uint32, cols)
		for c := range cols {
			elems := make([]uint32, rows)
			for r := range rows {
				sID, sT, err := fe.emitExpr(&args[c*rows+r], shaderir.Type{Main: shaderir.Float})
				if err != nil {
					return 0, shaderir.Type{}, err
				}
				elems[r], err = fe.convertScalarID(sID, sT.Main, shaderir.Float)
				if err != nil {
					return 0, shaderir.Type{}, err
				}
			}
			cid := fe.b.allocID()
			fe.emit(opCompositeConstruct, append([]uint32{colSpv, cid}, elems...)...)
			colIDs[c] = cid
		}
		res := fe.b.allocID()
		fe.emit(opCompositeConstruct, append([]uint32{dstSpv, res}, colIDs...)...)
		return res, dst, nil
	}

	return 0, shaderir.Type{}, fmt.Errorf("invalid argument count %d for %s constructor", len(args), dst)
}

func (fe *funcEmitter) emitArrayLength(arg *shaderir.Expr) (uint32, shaderir.Type, error) {
	u32T := fe.b.uintType()
	switch arg.Type {
	case shaderir.BindingVariable:
		if arg.Index < 0 || arg.Index >= len(fe.b.bindingVars) {
			return 0, shaderir.Type{}, fmt.Errorf("arrayLength: invalid binding %d", arg.Index)
		}
		bv := fe.b.bindingVars[arg.Index]
		if bv.irType.Main == shaderir.Array && bv.irType.Length > 0 {
			return fe.b.constU32(uint32(bv.irType.Length)), shaderir.Type{Main: shaderir.Uint}, nil
		}
		res := fe.b.allocID()
		fe.emit(opArrayLength, u32T, res, bv.varID, 0)
		return res, shaderir.Type{Main: shaderir.Uint}, nil

	case shaderir.FieldSelector:
		if len(arg.Exprs) >= 2 && arg.Exprs[1].Type == shaderir.StructMember && arg.Exprs[0].Type == shaderir.BindingVariable {
			bIdx := arg.Exprs[0].Index
			mIdx := arg.Exprs[1].Index
			if bIdx < 0 || bIdx >= len(fe.b.bindingVars) {
				return 0, shaderir.Type{}, fmt.Errorf("arrayLength: invalid binding %d", bIdx)
			}
			bv := fe.b.bindingVars[bIdx]
			if bv.directStruct {
				res := fe.b.allocID()
				fe.emit(opArrayLength, u32T, res, bv.varID, uint32(mIdx))
				return res, shaderir.Type{Main: shaderir.Uint}, nil
			}
		}
	}
	return 0, shaderir.Type{}, fmt.Errorf("arrayLength requires a top-level or Block-struct-member runtime storage array")
}

func (fe *funcEmitter) emitAtomic(callExpr *shaderir.Expr, bf shaderir.BuiltinFunc, args []shaderir.Expr) (uint32, shaderir.Type, error) {
	ptr, err := fe.emitPtr(&args[0])
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	isUint := callExpr.Unsigned || ptr.irType.Main == shaderir.AtomicUint || ptr.irType.Main == shaderir.Uint
	scalarBasic := shaderir.Int
	scalarSpv := fe.b.intType()
	if isUint {
		scalarBasic = shaderir.Uint
		scalarSpv = fe.b.uintType()
	}
	scalarIR := shaderir.Type{Main: scalarBasic}

	scope := scopeDevice
	if ptr.storageClass == storageClassWorkgroup {
		scope = scopeWorkgroup
	}
	scopeID := fe.b.constU32(scope)
	semID := fe.b.constU32(memSemNone)

	if bf == shaderir.AtomicLoad {
		res := fe.b.allocID()
		fe.emit(opAtomicLoad, scalarSpv, res, ptr.ptrID, scopeID, semID)
		return res, scalarIR, nil
	}

	if bf == shaderir.AtomicStore {
		valID, valT, err := fe.emitExpr(&args[1], scalarIR)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		valID, err = fe.coerceLogical(valID, valT, scalarIR)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		fe.emit(opAtomicStore, ptr.ptrID, scopeID, semID, valID)
		return 0, shaderir.Type{}, nil
	}

	if bf == shaderir.AtomicCompareExchangeWeak {
		cmpID, cmpT, err := fe.emitExpr(&args[1], scalarIR)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		cmpID, err = fe.coerceLogical(cmpID, cmpT, scalarIR)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		valID, valT, err := fe.emitExpr(&args[2], scalarIR)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		valID, err = fe.coerceLogical(valID, valT, scalarIR)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		// SPIR-V OpAtomicCompareExchange operand order: Pointer, Memory, Equal, Unequal, Value, Comparator.
		oldVal := fe.b.allocID()
		fe.emit(opAtomicCompareExchange, scalarSpv, oldVal, ptr.ptrID, scopeID, semID, semID, valID, cmpID)
		exchanged := fe.b.allocID()
		fe.emit(opIEqual, fe.b.boolType(), exchanged, oldVal, cmpID)
		resIR := shaderir.AtomicCompareExchangeResultType(scalarBasic)
		resSpv, err := fe.b.logicalType(resIR)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		res := fe.b.allocID()
		fe.emit(opCompositeConstruct, resSpv, res, oldVal, exchanged)
		return res, resIR, nil
	}

	valID, valT, err := fe.emitExpr(&args[1], scalarIR)
	if err != nil {
		return 0, shaderir.Type{}, err
	}
	valID, err = fe.coerceLogical(valID, valT, scalarIR)
	if err != nil {
		return 0, shaderir.Type{}, err
	}

	var spvOp uint16
	switch bf {
	case shaderir.AtomicAdd:
		spvOp = opAtomicIAdd
	case shaderir.AtomicSub:
		spvOp = opAtomicISub
	case shaderir.AtomicMax:
		if isUint {
			spvOp = opAtomicUMax
		} else {
			spvOp = opAtomicSMax
		}
	case shaderir.AtomicMin:
		if isUint {
			spvOp = opAtomicUMin
		} else {
			spvOp = opAtomicSMin
		}
	case shaderir.AtomicAnd:
		spvOp = opAtomicAnd
	case shaderir.AtomicOr:
		spvOp = opAtomicOr
	case shaderir.AtomicXor:
		spvOp = opAtomicXor
	case shaderir.AtomicExchange:
		spvOp = opAtomicExchange
	default:
		return 0, shaderir.Type{}, fmt.Errorf("unsupported atomic builtin %q", bf)
	}
	res := fe.b.allocID()
	fe.emit(spvOp, scalarSpv, res, ptr.ptrID, scopeID, semID, valID)
	return res, scalarIR, nil
}

func (fe *funcEmitter) emitTextureBuiltin(bf shaderir.BuiltinFunc, args []shaderir.Expr) (uint32, shaderir.Type, error) {
	if len(args) == 0 || args[0].Type != shaderir.BindingVariable {
		return 0, shaderir.Type{}, fmt.Errorf("%s requires a texture binding", bf)
	}
	bIdx := args[0].Index
	if bIdx < 0 || bIdx >= len(fe.b.bindingVars) {
		return 0, shaderir.Type{}, fmt.Errorf("%s: invalid binding %d", bf, bIdx)
	}
	bv := fe.b.bindingVars[bIdx]
	bind := fe.b.p.Bindings[bIdx]

	imgID := fe.b.allocID()
	fe.emit(opLoad, bv.innerTypeID, imgID, bv.varID)

	switch bf {
	case shaderir.TextureStore:
		coordID, coordT, err := fe.emitExpr(&args[1], shaderir.Type{Main: shaderir.IVec2})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		coordID, err = fe.coerceLogical(coordID, coordT, shaderir.Type{Main: shaderir.IVec2})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		valHint := shaderir.Type{Main: shaderir.Vec4}
		switch bind.StorageFormat {
		case shaderir.StorageFormatR32Uint:
			valHint = shaderir.Type{Main: shaderir.UVec4}
		case shaderir.StorageFormatR32Sint:
			valHint = shaderir.Type{Main: shaderir.IVec4}
		}
		valID, valT, err := fe.emitExpr(&args[2], valHint)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		valID, err = fe.coerceLogical(valID, valT, valHint)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		fe.emit(opImageWrite, imgID, coordID, valID)
		return 0, shaderir.Type{}, nil

	case shaderir.TextureLoad:
		if bind.Kind == shaderir.BindingStorageTexture {
			coordID, coordT, err := fe.emitExpr(&args[1], shaderir.Type{Main: shaderir.IVec2})
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			coordID, err = fe.coerceLogical(coordID, coordT, shaderir.Type{Main: shaderir.IVec2})
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			resIR := shaderir.Type{Main: shaderir.Vec4}
			switch bind.StorageFormat {
			case shaderir.StorageFormatR32Uint:
				resIR = shaderir.Type{Main: shaderir.UVec4}
			case shaderir.StorageFormatR32Sint:
				resIR = shaderir.Type{Main: shaderir.IVec4}
			}
			resSpv, err := fe.b.logicalType(resIR)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			res := fe.b.allocID()
			fe.emit(opImageRead, resSpv, res, imgID, coordID)
			return res, resIR, nil
		}
		// Sampled texture texel fetch.
		coordWant := shaderir.Type{Main: shaderir.IVec2}
		if bind.Type.Main == shaderir.Texture3D {
			coordWant = shaderir.Type{Main: shaderir.IVec3}
		}
		coordID, coordT, err := fe.emitExpr(&args[1], coordWant)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		coordID, err = fe.coerceLogical(coordID, coordT, coordWant)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		lodArgIdx := 2
		if bind.Type.Main == shaderir.Texture2DArray && len(args) >= 4 {
			layerID, layerT, err := fe.emitExpr(&args[2], shaderir.Type{Main: shaderir.Int})
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			layerID, err = fe.convertScalarID(layerID, layerT.Main, shaderir.Int)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			comb := fe.b.allocID()
			fe.emit(opCompositeConstruct, fe.b.vecType(fe.b.intType(), 3), comb, coordID, layerID)
			coordID = comb
			lodArgIdx = 3
		}
		vec4Spv := fe.b.vecType(fe.b.floatType(), 4)
		res := fe.b.allocID()
		if bind.Type.Main == shaderir.TextureMultisampled2D {
			fe.emit(opImageFetch, vec4Spv, res, imgID, coordID)
		} else {
			lodID, lodT, err := fe.emitExpr(&args[lodArgIdx], shaderir.Type{Main: shaderir.Int})
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			lodID, err = fe.convertScalarID(lodID, lodT.Main, shaderir.Int)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			fe.emit(opImageFetch, vec4Spv, res, imgID, coordID, imageOperandLodMask, lodID)
		}
		if bind.Type.Main == shaderir.TextureDepth2D {
			x := fe.b.allocID()
			fe.emit(opCompositeExtract, fe.b.floatType(), x, res, 0)
			return x, shaderir.Type{Main: shaderir.Float}, nil
		}
		return res, shaderir.Type{Main: shaderir.Vec4}, nil

	case shaderir.TextureDimensions:
		fe.b.addCapability(capImageQuery)
		if bind.Kind == shaderir.BindingStorageTexture || bind.Type.Main == shaderir.TextureMultisampled2D {
			resT := shaderir.Type{Main: shaderir.UVec2}
			resSpv := fe.b.vecType(fe.b.uintType(), 2)
			res := fe.b.allocID()
			fe.emit(opImageQuerySize, resSpv, res, imgID)
			return res, resT, nil
		}
		lodID := fe.b.constI32(0)
		if len(args) >= 2 {
			var lodT shaderir.Type
			var err error
			lodID, lodT, err = fe.emitExpr(&args[1], shaderir.Type{Main: shaderir.Int})
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			lodID, err = fe.convertScalarID(lodID, lodT.Main, shaderir.Int)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
		}
		if bind.Type.Main == shaderir.Texture3D {
			resSpv := fe.b.vecType(fe.b.uintType(), 3)
			res := fe.b.allocID()
			fe.emit(opImageQuerySizeLod, resSpv, res, imgID, lodID)
			return res, shaderir.Type{Main: shaderir.UVec3}, nil
		}
		if bind.Type.Main == shaderir.Texture2DArray {
			res3 := fe.b.allocID()
			fe.emit(opImageQuerySizeLod, fe.b.vecType(fe.b.uintType(), 3), res3, imgID, lodID)
			res2 := fe.b.allocID()
			fe.emit(opVectorShuffle, fe.b.vecType(fe.b.uintType(), 2), res2, res3, res3, 0, 1)
			return res2, shaderir.Type{Main: shaderir.UVec2}, nil
		}
		resSpv := fe.b.vecType(fe.b.uintType(), 2)
		res := fe.b.allocID()
		fe.emit(opImageQuerySizeLod, resSpv, res, imgID, lodID)
		return res, shaderir.Type{Main: shaderir.UVec2}, nil

	case shaderir.TextureSampleLevel, shaderir.TextureSampleCompareLevel:
		if len(args) < 4 || args[1].Type != shaderir.BindingVariable {
			return 0, shaderir.Type{}, fmt.Errorf("%s requires a sampler binding", bf)
		}
		sIdx := args[1].Index
		if sIdx < 0 || sIdx >= len(fe.b.bindingVars) {
			return 0, shaderir.Type{}, fmt.Errorf("%s: invalid sampler binding %d", bf, sIdx)
		}
		sbv := fe.b.bindingVars[sIdx]
		sampID := fe.b.allocID()
		fe.emit(opLoad, sbv.innerTypeID, sampID, sbv.varID)
		siType := fe.b.sampledImageType(bv.innerTypeID)
		siID := fe.b.allocID()
		fe.emit(opSampledImage, siType, siID, imgID, sampID)

		coordID, _, err := fe.emitExpr(&args[2], shaderir.Type{})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		if bf == shaderir.TextureSampleCompareLevel {
			drefID, drefT, err := fe.emitExpr(&args[3], shaderir.Type{Main: shaderir.Float})
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			drefID, err = fe.convertScalarID(drefID, drefT.Main, shaderir.Float)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			res := fe.b.allocID()
			fe.emit(opImageSampleDrefExplicitLod, fe.b.floatType(), res, siID, coordID, drefID, imageOperandLodMask, fe.b.constF32(0))
			return res, shaderir.Type{Main: shaderir.Float}, nil
		}
		lodArgIdx := 3
		if bind.Type.Main == shaderir.Texture2DArray && len(args) >= 5 {
			layerID, layerT, err := fe.emitExpr(&args[3], shaderir.Type{Main: shaderir.Float})
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			layerID, err = fe.convertScalarID(layerID, layerT.Main, shaderir.Float)
			if err != nil {
				return 0, shaderir.Type{}, err
			}
			comb := fe.b.allocID()
			fe.emit(opCompositeConstruct, fe.b.vecType(fe.b.floatType(), 3), comb, coordID, layerID)
			coordID = comb
			lodArgIdx = 4
		}
		lodID, lodT, err := fe.emitExpr(&args[lodArgIdx], shaderir.Type{Main: shaderir.Float})
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		lodID, err = fe.convertScalarID(lodID, lodT.Main, shaderir.Float)
		if err != nil {
			return 0, shaderir.Type{}, err
		}
		vec4Spv := fe.b.vecType(fe.b.floatType(), 4)
		res := fe.b.allocID()
		fe.emit(opImageSampleExplicitLod, vec4Spv, res, siID, coordID, imageOperandLodMask, lodID)
		if bind.Type.Main == shaderir.TextureDepth2D {
			x := fe.b.allocID()
			fe.emit(opCompositeExtract, fe.b.floatType(), x, res, 0)
			return x, shaderir.Type{Main: shaderir.Float}, nil
		}
		return res, shaderir.Type{Main: shaderir.Vec4}, nil
	}

	return 0, shaderir.Type{}, fmt.Errorf("unsupported compute texture builtin %q", strings.TrimSpace(string(bf)))
}
