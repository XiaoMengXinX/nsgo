package spirv

import (
	"fmt"
	"strings"
	"testing"
)

type spvInst struct {
	op       uint16
	operands []uint32
	offset   int
}

type parsedSPIRV struct {
	version uint32
	bound   uint32
	insts   []spvInst

	caps       map[uint32]bool
	exts       map[string]bool
	decorates  map[uint32][]spvInst
	memberDecs map[uint32][]spvInst
	opCounts   map[uint16]int
}

func decodeString(words []uint32) (string, int) {
	var bs []byte
	for i, w := range words {
		for shift := uint(0); shift < 32; shift += 8 {
			c := byte(w >> shift)
			if c == 0 {
				return string(bs), i + 1
			}
			bs = append(bs, c)
		}
	}
	return string(bs), len(words)
}

func sectionOf(op uint16, inFunc bool) int {
	if inFunc {
		return 10
	}
	switch op {
	case opCapability:
		return 1
	case opExtension:
		return 2
	case opExtInstImport:
		return 3
	case opMemoryModel:
		return 4
	case opEntryPoint:
		return 5
	case opExecutionMode:
		return 6
	case opName, opMemberName:
		return 7
	case opDecorate, opMemberDecorate:
		return 8
	case opTypeVoid, opTypeBool, opTypeInt, opTypeFloat, opTypeVector, opTypeMatrix,
		opTypeImage, opTypeSampler, opTypeSampledImage, opTypeArray, opTypeRuntimeArray,
		opTypeStruct, opTypePointer, opTypeFunction, opTypeRayQueryKHR, opTypeAccelerationStructureKHR,
		opConstantTrue, opConstantFalse, opConstant, opConstantComposite, opConstantNull,
		opUndef, opVariable:
		return 9
	case opFunction:
		return 10
	default:
		return 10
	}
}

func isTerminator(op uint16) bool {
	switch op {
	case opBranch, opBranchConditional, opSwitch, opReturn, opReturnValue, opUnreachable:
		return true
	}
	return false
}

// resultIDOf returns (resultID, hasResult) for an instruction.
func resultIDOf(in spvInst) (uint32, bool) {
	switch in.op {
	case opExtInstImport, opLabel,
		opTypeVoid, opTypeBool, opTypeInt, opTypeFloat, opTypeVector, opTypeMatrix,
		opTypeImage, opTypeSampler, opTypeSampledImage, opTypeArray, opTypeRuntimeArray,
		opTypeStruct, opTypePointer, opTypeFunction, opTypeRayQueryKHR, opTypeAccelerationStructureKHR:
		if len(in.operands) >= 1 {
			return in.operands[0], true
		}
	case opUndef, opConstantTrue, opConstantFalse, opConstant, opConstantComposite, opConstantNull,
		opFunction, opFunctionParameter, opFunctionCall,
		opVariable, opLoad, opAccessChain, opArrayLength,
		opVectorExtractDynamic, opVectorInsertDynamic, opVectorShuffle,
		opCompositeConstruct, opCompositeExtract, opCompositeInsert, opCopyObject, opTranspose, opCopyLogical,
		opSampledImage, opImageSampleExplicitLod, opImageSampleDrefExplicitLod,
		opImageFetch, opImageRead, opImageQuerySizeLod, opImageQuerySize,
		opConvertFToU, opConvertFToS, opConvertSToF, opConvertUToF, opBitcast,
		opSNegate, opFNegate, opIAdd, opFAdd, opISub, opFSub, opIMul, opFMul,
		opUDiv, opSDiv, opFDiv, opUMod, opSRem, opSMod, opFRem, opFMod,
		opVectorTimesScalar, opMatrixTimesScalar, opVectorTimesMatrix, opMatrixTimesVector, opMatrixTimesMatrix, opDot,
		opAny, opAll, opLogicalEqual, opLogicalNotEqual, opLogicalOr, opLogicalAnd, opLogicalNot, opSelect,
		opIEqual, opINotEqual, opUGreaterThan, opSGreaterThan, opUGreaterThanEqual, opSGreaterThanEqual,
		opULessThan, opSLessThan, opULessThanEqual, opSLessThanEqual,
		opFOrdEqual, opFUnordEqual, opFOrdNotEqual, opFUnordNotEqual,
		opFOrdLessThan, opFOrdGreaterThan, opFOrdLessThanEqual, opFOrdGreaterThanEqual,
		opShiftRightLogical, opShiftRightArithmetic, opShiftLeftLogical,
		opBitwiseOr, opBitwiseXor, opBitwiseAnd, opNot,
		opAtomicLoad, opAtomicExchange, opAtomicCompareExchange,
		opAtomicIAdd, opAtomicISub, opAtomicSMin, opAtomicUMin, opAtomicSMax, opAtomicUMax,
		opAtomicAnd, opAtomicOr, opAtomicXor,
		opPhi, opExtInst,
		opRayQueryProceedKHR, opRayQueryGetIntersectionTypeKHR,
		opRayQueryGetIntersectionTKHR, opRayQueryGetIntersectionInstanceCustomIndexKHR,
		opRayQueryGetIntersectionInstanceIdKHR, opRayQueryGetIntersectionInstanceSBTRecordOffsetKHR,
		opRayQueryGetIntersectionGeometryIndexKHR, opRayQueryGetIntersectionPrimitiveIndexKHR,
		opRayQueryGetIntersectionBarycentricsKHR, opRayQueryGetIntersectionFrontFaceKHR,
		opRayQueryGetIntersectionObjectToWorldKHR, opRayQueryGetIntersectionWorldToObjectKHR:
		if len(in.operands) >= 2 {
			return in.operands[1], true
		}
	}
	return 0, false
}

// validateSPIRV parses and structurally validates a SPIR-V 1.4 binary module.
func validateSPIRV(t *testing.T, words []uint32) *parsedSPIRV {
	t.Helper()
	if len(words) < 5 {
		t.Fatalf("SPIR-V too short: %d words", len(words))
	}
	if words[0] != magicNumber {
		t.Fatalf("bad SPIR-V magic: 0x%08x", words[0])
	}
	if words[1] < version14 {
		t.Fatalf("SPIR-V version 0x%08x < 1.4 (0x%08x)", words[1], version14)
	}
	bound := words[3]
	if bound == 0 {
		t.Fatalf("SPIR-V bound is 0")
	}
	if words[4] != 0 {
		t.Fatalf("SPIR-V schema = %d, want 0", words[4])
	}

	p := &parsedSPIRV{
		version:    words[1],
		bound:      bound,
		caps:       map[uint32]bool{},
		exts:       map[string]bool{},
		decorates:  map[uint32][]spvInst{},
		memberDecs: map[uint32][]spvInst{},
		opCounts:   map[uint16]int{},
	}

	pos := 5
	for pos < len(words) {
		hdr := words[pos]
		wc := int(hdr >> 16)
		op := uint16(hdr & 0xFFFF)
		if wc < 1 || pos+wc > len(words) {
			t.Fatalf("invalid instruction framing at word %d: op=%d wordCount=%d total=%d", pos, op, wc, len(words))
		}
		in := spvInst{op: op, operands: words[pos+1 : pos+wc], offset: pos}
		p.insts = append(p.insts, in)
		p.opCounts[op]++
		pos += wc
	}

	// Validate section ordering, ID uniqueness, OpEntryPoint interface, and functions.
	lastSec := 0
	inFunc := false
	definedIDs := map[uint32]uint16{}
	globalVars := map[uint32]bool{}
	entryPointIfaces := map[uint32]bool{}
	memObjDecls := map[uint32]bool{}
	ptrTypeIDs := map[uint32]bool{}
	funcParamTypes := map[uint32][]uint32{} // funcTypeID -> param type IDs
	funcTypes := map[uint32]uint32{}        // funcID -> funcTypeID

	for _, in := range p.insts {
		sec := sectionOf(in.op, inFunc)
		if sec < lastSec {
			t.Errorf("SPIR-V section order violation at word %d: op %d (section %d) after section %d", in.offset, in.op, sec, lastSec)
		}
		lastSec = sec
		if in.op == opFunction {
			inFunc = true
		} else if in.op == opFunctionEnd {
			inFunc = false
		}

		if id, ok := resultIDOf(in); ok {
			if id == 0 || id >= bound {
				t.Errorf("result ID %d out of range [1, %d) at word %d (op %d)", id, bound, in.offset, in.op)
			}
			if prevOp, dup := definedIDs[id]; dup {
				t.Errorf("duplicate result ID %d (prev op %d, new op %d at word %d)", id, prevOp, in.op, in.offset)
			}
			definedIDs[id] = in.op
		}

		switch in.op {
		case opCapability:
			p.caps[in.operands[0]] = true
		case opExtension:
			name, _ := decodeString(in.operands)
			p.exts[name] = true
		case opDecorate:
			p.decorates[in.operands[0]] = append(p.decorates[in.operands[0]], in)
		case opMemberDecorate:
			p.memberDecs[in.operands[0]] = append(p.memberDecs[in.operands[0]], in)
		case opTypePointer:
			ptrTypeIDs[in.operands[0]] = true
		case opTypeFunction:
			funcParamTypes[in.operands[0]] = in.operands[2:]
		case opFunction:
			funcTypes[in.operands[1]] = in.operands[3]
		case opVariable:
			memObjDecls[in.operands[1]] = true
			if !inFunc {
				globalVars[in.operands[1]] = true
			}
		case opFunctionParameter:
			if ptrTypeIDs[in.operands[0]] {
				memObjDecls[in.operands[1]] = true
			}
		case opEntryPoint:
			_, strWords := decodeString(in.operands[2:])
			for _, id := range in.operands[2+strWords:] {
				if entryPointIfaces[id] {
					t.Errorf("duplicate OpEntryPoint interface ID %d", id)
				}
				entryPointIfaces[id] = true
			}
		}
	}

	if inFunc {
		t.Errorf("unterminated OpFunction (missing OpFunctionEnd)")
	}
	if p.opCounts[opMemoryModel] != 1 {
		t.Errorf("OpMemoryModel count = %d, want 1", p.opCounts[opMemoryModel])
	}
	if p.opCounts[opEntryPoint] != 1 {
		t.Errorf("OpEntryPoint count = %d, want 1", p.opCounts[opEntryPoint])
	}
	if p.opCounts[opExecutionMode] < 1 {
		t.Errorf("missing OpExecutionMode")
	}

	// SPIR-V 1.4: every global OpVariable must be listed in OpEntryPoint interface.
	for gv := range globalVars {
		if !entryPointIfaces[gv] {
			t.Errorf("global OpVariable %%%d missing from SPIR-V 1.4 OpEntryPoint interface", gv)
		}
	}

	// Validate each function's blocks, OpVariable placement, OpPhi placement,
	// structured merge targets, and Logical addressing pointer call arguments.
	for i := 0; i < len(p.insts); i++ {
		if p.insts[i].op != opFunction {
			continue
		}
		fnID := p.insts[i].operands[1]
		end := i + 1
		for end < len(p.insts) && p.insts[end].op != opFunctionEnd {
			end++
		}
		body := p.insts[i+1 : end]
		validateFunction(t, fnID, body, funcTypes, funcParamTypes, ptrTypeIDs, memObjDecls)
		i = end
	}

	return p
}

func validateFunction(
	t *testing.T,
	fnID uint32,
	body []spvInst,
	funcTypes map[uint32]uint32,
	funcParamTypes map[uint32][]uint32,
	ptrTypeIDs map[uint32]bool,
	memObjDecls map[uint32]bool,
) {
	t.Helper()
	// Collect all block labels in this function.
	labels := map[uint32]bool{}
	for _, in := range body {
		if in.op == opLabel {
			labels[in.operands[0]] = true
		}
	}
	if len(labels) == 0 {
		t.Errorf("function %%%d has no blocks", fnID)
		return
	}

	idx := 0
	for idx < len(body) && body[idx].op == opFunctionParameter {
		idx++
	}
	blockIdx := 0
	mergeTargets := map[uint32]bool{}

	for idx < len(body) {
		if body[idx].op != opLabel {
			t.Errorf("function %%%d: expected OpLabel at word %d, got op %d", fnID, body[idx].offset, body[idx].op)
			return
		}
		blkLabel := body[idx].operands[0]
		idx++
		seenNonVar := false
		seenNonPhi := false
		terminated := false
		pendingMerge := uint16(0)

		for idx < len(body) && body[idx].op != opLabel {
			in := body[idx]
			idx++
			if terminated {
				t.Errorf("function %%%d block %%%d: instruction op %d after terminator", fnID, blkLabel, in.op)
			}
			if pendingMerge != 0 {
				validFollow := (pendingMerge == opSelectionMerge && (in.op == opBranchConditional || in.op == opSwitch)) ||
					(pendingMerge == opLoopMerge && (in.op == opBranch || in.op == opBranchConditional))
				if !validFollow {
					t.Errorf("function %%%d block %%%d: merge op %d not immediately followed by valid branch (got op %d)", fnID, blkLabel, pendingMerge, in.op)
				}
				pendingMerge = 0
			}

			switch in.op {
			case opVariable:
				if blockIdx != 0 {
					t.Errorf("function %%%d block %%%d: OpVariable outside entry block", fnID, blkLabel)
				}
				if seenNonVar {
					t.Errorf("function %%%d entry block: OpVariable after non-OpVariable instruction", fnID)
				}
				if in.operands[2] != storageClassFunction {
					t.Errorf("function %%%d: OpVariable inside function has storage class %d, want Function(7)", fnID, in.operands[2])
				}
			case opPhi:
				seenNonVar = true
				if seenNonPhi {
					t.Errorf("function %%%d block %%%d: OpPhi after non-OpPhi instruction", fnID, blkLabel)
				}
			default:
				seenNonVar = true
				seenNonPhi = true
			}

			switch in.op {
			case opSelectionMerge:
				mt := in.operands[0]
				if !labels[mt] {
					t.Errorf("function %%%d block %%%d: OpSelectionMerge target %%%d not found", fnID, blkLabel, mt)
				}
				if mergeTargets[mt] {
					t.Errorf("function %%%d: duplicate merge target %%%d", fnID, mt)
				}
				mergeTargets[mt] = true
				pendingMerge = opSelectionMerge
			case opLoopMerge:
				mt, ct := in.operands[0], in.operands[1]
				if !labels[mt] || !labels[ct] {
					t.Errorf("function %%%d block %%%d: OpLoopMerge targets %%%d / %%%d not found", fnID, blkLabel, mt, ct)
				}
				if mt == ct {
					t.Errorf("function %%%d block %%%d: OpLoopMerge merge and continue target are identical (%%%d)", fnID, blkLabel, mt)
				}
				if mergeTargets[mt] {
					t.Errorf("function %%%d: duplicate merge target %%%d", fnID, mt)
				}
				mergeTargets[mt] = true
				pendingMerge = opLoopMerge
			case opBranch:
				if !labels[in.operands[0]] {
					t.Errorf("function %%%d block %%%d: OpBranch target %%%d not found", fnID, blkLabel, in.operands[0])
				}
			case opBranchConditional:
				if !labels[in.operands[1]] || !labels[in.operands[2]] {
					t.Errorf("function %%%d block %%%d: OpBranchConditional targets %%%d / %%%d not found", fnID, blkLabel, in.operands[1], in.operands[2])
				}
			case opFunctionCall:
				calleeID := in.operands[2]
				ftID := funcTypes[calleeID]
				paramTs := funcParamTypes[ftID]
				callArgs := in.operands[3:]
				if len(callArgs) != len(paramTs) {
					t.Errorf("function %%%d: OpFunctionCall to %%%d has %d args, want %d", fnID, calleeID, len(callArgs), len(paramTs))
				}
				for k, pt := range paramTs {
					if k < len(callArgs) && ptrTypeIDs[pt] && !memObjDecls[callArgs[k]] {
						t.Errorf("function %%%d: OpFunctionCall pointer arg %d (%%%d) is not a memory object declaration", fnID, k, callArgs[k])
					}
				}
			}

			if isTerminator(in.op) {
				terminated = true
			}
		}

		if pendingMerge != 0 {
			t.Errorf("function %%%d block %%%d: dangling merge instruction op %d", fnID, blkLabel, pendingMerge)
		}
		if !terminated {
			t.Errorf("function %%%d block %%%d: block missing terminator instruction", fnID, blkLabel)
		}
		blockIdx++
	}
}

func (p *parsedSPIRV) hasDecoration(target, dec uint32, wantLits ...uint32) bool {
	for _, in := range p.decorates[target] {
		if in.operands[1] != dec {
			continue
		}
		if len(wantLits) == 0 {
			return true
		}
		if len(in.operands)-2 == len(wantLits) {
			ok := true
			for i, w := range wantLits {
				if in.operands[2+i] != w {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
	}
	return false
}

func (p *parsedSPIRV) memberOffsets(structID uint32) map[uint32]uint32 {
	out := map[uint32]uint32{}
	for _, in := range p.memberDecs[structID] {
		if in.operands[2] == decorOffset && len(in.operands) >= 4 {
			out[in.operands[1]] = in.operands[3]
		}
	}
	return out
}

func (p *parsedSPIRV) summary() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "SPIR-V v%d.%d bound=%d insts=%d", (p.version>>16)&0xFF, (p.version>>8)&0xFF, p.bound, len(p.insts))
	return sb.String()
}
