package spirv

import (
	"fmt"
	"go/constant"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo/internal/shaderir"
)

type vecTypeKey struct {
	elem uint32
	n    uint32
}

type matTypeKey struct {
	col  uint32
	cols uint32
}

type ptrTypeKey struct {
	sc      uint32
	pointee uint32
}

type imageTypeKey struct {
	sampledType uint32
	dim         uint32
	depth       uint32
	arrayed     uint32
	ms          uint32
	sampled     uint32
	format      uint32
}

func (b *builder) voidType() uint32 {
	if b.voidID == 0 {
		b.voidID = b.allocID()
		emitOp(&b.typesGlobals, opTypeVoid, b.voidID)
	}
	return b.voidID
}

func (b *builder) boolType() uint32 {
	if b.boolID == 0 {
		b.boolID = b.allocID()
		emitOp(&b.typesGlobals, opTypeBool, b.boolID)
	}
	return b.boolID
}

func (b *builder) intType() uint32 {
	if b.intID == 0 {
		b.intID = b.allocID()
		emitOp(&b.typesGlobals, opTypeInt, b.intID, 32, 1)
	}
	return b.intID
}

func (b *builder) uintType() uint32 {
	if b.uintID == 0 {
		b.uintID = b.allocID()
		emitOp(&b.typesGlobals, opTypeInt, b.uintID, 32, 0)
	}
	return b.uintID
}

func (b *builder) floatType() uint32 {
	if b.floatID == 0 {
		b.floatID = b.allocID()
		emitOp(&b.typesGlobals, opTypeFloat, b.floatID, 32)
	}
	return b.floatID
}

func (b *builder) accelStructType() uint32 {
	if b.accelTypeID == 0 {
		b.accelTypeID = b.allocID()
		emitOp(&b.typesGlobals, opTypeAccelerationStructureKHR, b.accelTypeID)
	}
	return b.accelTypeID
}

func (b *builder) rayQueryType() uint32 {
	if b.rayQueryID == 0 {
		b.rayQueryID = b.allocID()
		emitOp(&b.typesGlobals, opTypeRayQueryKHR, b.rayQueryID)
	}
	return b.rayQueryID
}

func (b *builder) samplerType() uint32 {
	if b.samplerID == 0 {
		b.samplerID = b.allocID()
		emitOp(&b.typesGlobals, opTypeSampler, b.samplerID)
	}
	return b.samplerID
}

func (b *builder) vecType(elemID uint32, n uint32) uint32 {
	k := vecTypeKey{elem: elemID, n: n}
	if id, ok := b.vecTypes[k]; ok {
		return id
	}
	id := b.allocID()
	emitOp(&b.typesGlobals, opTypeVector, id, elemID, n)
	b.vecTypes[k] = id
	return id
}

func (b *builder) matType(cols, rows uint32) uint32 {
	colID := b.vecType(b.floatType(), rows)
	k := matTypeKey{col: colID, cols: cols}
	if id, ok := b.matTypes[k]; ok {
		return id
	}
	id := b.allocID()
	emitOp(&b.typesGlobals, opTypeMatrix, id, colID, cols)
	b.matTypes[k] = id
	return id
}

func (b *builder) ptrType(sc, pointee uint32) uint32 {
	k := ptrTypeKey{sc: sc, pointee: pointee}
	if id, ok := b.ptrTypes[k]; ok {
		return id
	}
	id := b.allocID()
	emitOp(&b.typesGlobals, opTypePointer, id, sc, pointee)
	b.ptrTypes[k] = id
	return id
}

func (b *builder) funcType(retID uint32, paramIDs ...uint32) uint32 {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d:", retID)
	for _, p := range paramIDs {
		fmt.Fprintf(&sb, "%d,", p)
	}
	key := sb.String()
	if id, ok := b.funcTypes[key]; ok {
		return id
	}
	id := b.allocID()
	args := make([]uint32, 0, 2+len(paramIDs))
	args = append(args, id, retID)
	args = append(args, paramIDs...)
	emitOp(&b.typesGlobals, opTypeFunction, args...)
	b.funcTypes[key] = id
	return id
}

func (b *builder) imageType(k imageTypeKey) uint32 {
	if id, ok := b.imageTypes[k]; ok {
		return id
	}
	id := b.allocID()
	emitOp(&b.typesGlobals, opTypeImage, id, k.sampledType, k.dim, k.depth, k.arrayed, k.ms, k.sampled, k.format)
	b.imageTypes[k] = id
	return id
}

func (b *builder) sampledImageType(imgTypeID uint32) uint32 {
	if id, ok := b.sampledImgs[imgTypeID]; ok {
		return id
	}
	id := b.allocID()
	emitOp(&b.typesGlobals, opTypeSampledImage, id, imgTypeID)
	b.sampledImgs[imgTypeID] = id
	return id
}

func (b *builder) storageImageType(format shaderir.StorageTextureFormat) uint32 {
	var st, spvFmt uint32
	switch format {
	case shaderir.StorageFormatRGBA8Unorm:
		st, spvFmt = b.floatType(), imgFmtRgba8
	case shaderir.StorageFormatRGBA16Float:
		st, spvFmt = b.floatType(), imgFmtRgba16f
	case shaderir.StorageFormatRGBA32Float:
		st, spvFmt = b.floatType(), imgFmtRgba32f
	case shaderir.StorageFormatR32Float:
		st, spvFmt = b.floatType(), imgFmtR32f
	case shaderir.StorageFormatR32Uint:
		st, spvFmt = b.uintType(), imgFmtR32ui
	case shaderir.StorageFormatR32Sint:
		st, spvFmt = b.intType(), imgFmtR32i
	default:
		st, spvFmt = b.floatType(), imgFmtRgba8
	}
	return b.imageType(imageTypeKey{
		sampledType: st,
		dim:         dim2D,
		depth:       0,
		arrayed:     0,
		ms:          0,
		sampled:     2,
		format:      spvFmt,
	})
}

func (b *builder) sampledTextureImageType(bt shaderir.BasicType) uint32 {
	k := imageTypeKey{
		sampledType: b.floatType(),
		dim:         dim2D,
		sampled:     1,
		format:      imgFmtUnknown,
	}
	switch bt {
	case shaderir.Texture3D:
		k.dim = dim3D
	case shaderir.TextureCube:
		k.dim = dimCube
	case shaderir.Texture2DArray:
		k.arrayed = 1
	case shaderir.TextureDepth2D:
		k.depth = 1
	case shaderir.TextureMultisampled2D:
		k.ms = 1
	}
	return b.imageType(k)
}

// normalizedTypeKey returns a canonical cache key for t where atomic<i32>/atomic<u32>
// map to i32/u32 because SPIR-V has no separate atomic type.
func normalizedTypeKey(t shaderir.Type) string {
	switch t.Main {
	case shaderir.AtomicInt:
		return "int"
	case shaderir.AtomicUint:
		return "uint"
	case shaderir.Array:
		if len(t.Sub) == 0 {
			return "[]"
		}
		if t.Length == 0 {
			return "[]" + normalizedTypeKey(t.Sub[0])
		}
		return fmt.Sprintf("[%d]%s", t.Length, normalizedTypeKey(t.Sub[0]))
	case shaderir.Struct:
		var sb strings.Builder
		sb.WriteString("struct{")
		for i, f := range t.Sub {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(normalizedTypeKey(f))
		}
		sb.WriteByte('}')
		return sb.String()
	case shaderir.PtrFunction:
		if len(t.Sub) > 0 {
			return "ptr<function," + normalizedTypeKey(t.Sub[0]) + ">"
		}
		return "ptr<function>"
	case shaderir.PtrPrivate:
		if len(t.Sub) > 0 {
			return "ptr<private," + normalizedTypeKey(t.Sub[0]) + ">"
		}
		return "ptr<private>"
	default:
		return t.String()
	}
}

func (b *builder) basicScalarOrCompositeType(bt shaderir.BasicType) (uint32, bool) {
	switch bt {
	case shaderir.None:
		return b.voidType(), true
	case shaderir.Bool:
		return b.boolType(), true
	case shaderir.Int, shaderir.AtomicInt:
		return b.intType(), true
	case shaderir.Uint, shaderir.AtomicUint:
		return b.uintType(), true
	case shaderir.Float:
		return b.floatType(), true
	case shaderir.Vec2:
		return b.vecType(b.floatType(), 2), true
	case shaderir.Vec3:
		return b.vecType(b.floatType(), 3), true
	case shaderir.Vec4:
		return b.vecType(b.floatType(), 4), true
	case shaderir.IVec2:
		return b.vecType(b.intType(), 2), true
	case shaderir.IVec3:
		return b.vecType(b.intType(), 3), true
	case shaderir.IVec4:
		return b.vecType(b.intType(), 4), true
	case shaderir.UVec2:
		return b.vecType(b.uintType(), 2), true
	case shaderir.UVec3:
		return b.vecType(b.uintType(), 3), true
	case shaderir.UVec4:
		return b.vecType(b.uintType(), 4), true
	case shaderir.Mat2:
		return b.matType(2, 2), true
	case shaderir.Mat3:
		return b.matType(3, 3), true
	case shaderir.Mat4:
		return b.matType(4, 4), true
	case shaderir.Mat2x3:
		return b.matType(2, 3), true
	case shaderir.Mat2x4:
		return b.matType(2, 4), true
	case shaderir.Mat3x2:
		return b.matType(3, 2), true
	case shaderir.Mat3x4:
		return b.matType(3, 4), true
	case shaderir.Mat4x2:
		return b.matType(4, 2), true
	case shaderir.Mat4x3:
		return b.matType(4, 3), true
	case shaderir.AccelerationStructure:
		return b.accelStructType(), true
	case shaderir.RayQuery:
		return b.rayQueryType(), true
	case shaderir.Sampler, shaderir.SamplerComparison:
		return b.samplerType(), true
	default:
		return 0, false
	}
}

// logicalType returns an undecorated SPIR-V type ID for Function, Private, and
// Workgroup variables, function parameters, return types, and intermediate values.
func (b *builder) logicalType(t shaderir.Type) (uint32, error) {
	if id, ok := b.basicScalarOrCompositeType(t.Main); ok {
		return id, nil
	}
	switch t.Main {
	case shaderir.PtrFunction, shaderir.PtrPrivate:
		if len(t.Sub) == 0 {
			return 0, fmt.Errorf("pointer type missing pointee")
		}
		pointee, err := b.logicalType(t.Sub[0])
		if err != nil {
			return 0, err
		}
		// Both ptr<function, T> and ptr<private, T> parameters use Function
		// pointers in SPIR-V so sub-element arguments and private variables
		// can be passed via copy-in/copy-out Function temporaries without
		// violating Logical addressing's memory-object-declaration rule.
		return b.ptrType(storageClassFunction, pointee), nil

	case shaderir.Array:
		if len(t.Sub) == 0 || t.Length <= 0 {
			return 0, fmt.Errorf("logical array type requires positive length, got %s", t)
		}
		key := normalizedTypeKey(t)
		if id, ok := b.logicalTypes[key]; ok {
			return id, nil
		}
		elemID, err := b.logicalType(t.Sub[0])
		if err != nil {
			return 0, err
		}
		lenID := b.constU32(uint32(t.Length))
		id := b.allocID()
		emitOp(&b.typesGlobals, opTypeArray, id, elemID, lenID)
		b.logicalTypes[key] = id
		return id, nil

	case shaderir.Struct:
		key := normalizedTypeKey(t)
		if id, ok := b.logicalTypes[key]; ok {
			return id, nil
		}
		memberIDs := make([]uint32, len(t.Sub))
		for i, f := range t.Sub {
			mid, err := b.logicalType(f)
			if err != nil {
				return 0, err
			}
			memberIDs[i] = mid
		}
		id := b.allocID()
		args := make([]uint32, 0, 1+len(memberIDs))
		args = append(args, id)
		args = append(args, memberIDs...)
		emitOp(&b.typesGlobals, opTypeStruct, args...)
		b.logicalTypes[key] = id
		return id, nil
	}
	return 0, fmt.Errorf("unsupported SPIR-V logical type %s", t)
}

func matrixMemberStride(t shaderir.Type, isUniform bool) (uint32, bool) {
	for t.Main == shaderir.Array && len(t.Sub) > 0 {
		t = t.Sub[0]
	}
	if !t.IsMatrix() {
		return 0, false
	}
	if t.MatrixRows() == 2 && !isUniform {
		return 8, true
	}
	return 16, true
}

// layoutType returns a SPIR-V type ID with explicit ArrayStride, Offset, ColMajor,
// and MatrixStride decorations matching WGSL / Vulkan std140/std430 buffer layout.
func (b *builder) layoutType(t shaderir.Type, isUniform bool) (uint32, error) {
	if id, ok := b.basicScalarOrCompositeType(t.Main); ok {
		return id, nil
	}
	prefix := "s:"
	if isUniform {
		prefix = "u:"
	}
	switch t.Main {
	case shaderir.Array:
		if len(t.Sub) == 0 {
			return 0, fmt.Errorf("array type missing element type")
		}
		key := prefix + normalizedTypeKey(t)
		if id, ok := b.layoutTypes[key]; ok {
			return id, nil
		}
		elemID, err := b.layoutType(t.Sub[0], isUniform)
		if err != nil {
			return 0, err
		}
		stride := uint32(t.Sub[0].StorageStride())
		if isUniform && stride%16 != 0 {
			stride = (stride + 15) &^ 15
		}
		id := b.allocID()
		if t.Length == 0 {
			if isUniform {
				return 0, fmt.Errorf("uniform buffer cannot contain runtime-sized array %s", t)
			}
			emitOp(&b.typesGlobals, opTypeRuntimeArray, id, elemID)
		} else {
			lenID := b.constU32(uint32(t.Length))
			emitOp(&b.typesGlobals, opTypeArray, id, elemID, lenID)
		}
		b.addDecorate(id, decorArrayStride, stride)
		b.layoutTypes[key] = id
		return id, nil

	case shaderir.Struct:
		key := prefix + normalizedTypeKey(t)
		if id, ok := b.layoutTypes[key]; ok {
			return id, nil
		}
		memberIDs := make([]uint32, len(t.Sub))
		for i, f := range t.Sub {
			mid, err := b.layoutType(f, isUniform)
			if err != nil {
				return 0, err
			}
			memberIDs[i] = mid
		}
		id := b.allocID()
		args := make([]uint32, 0, 1+len(memberIDs))
		args = append(args, id)
		args = append(args, memberIDs...)
		emitOp(&b.typesGlobals, opTypeStruct, args...)
		for i, f := range t.Sub {
			off := uint32(t.StorageStructFieldOffset(i))
			b.addMemberDecorate(id, uint32(i), decorOffset, off)
			if stride, ok := matrixMemberStride(f, isUniform); ok {
				b.addMemberDecorate(id, uint32(i), decorColMajor)
				b.addMemberDecorate(id, uint32(i), decorMatrixStride, stride)
			}
		}
		b.layoutTypes[key] = id
		return id, nil
	}
	return 0, fmt.Errorf("unsupported SPIR-V buffer layout type %s", t)
}

// blockType emits a fresh Block-decorated OpTypeStruct for a Uniform or
// StorageBuffer variable. Struct bindings become Block structs directly (so a
// trailing OpTypeRuntimeArray is a direct last member of the Block struct as
// SPIR-V requires); non-struct bindings are wrapped as member 0 at Offset 0.
func (b *builder) blockType(t shaderir.Type, isUniform bool) (blockID, innerID uint32, directStruct bool, err error) {
	if t.Main == shaderir.Struct {
		memberIDs := make([]uint32, len(t.Sub))
		for i, f := range t.Sub {
			mid, ferr := b.layoutType(f, isUniform)
			if ferr != nil {
				return 0, 0, false, ferr
			}
			memberIDs[i] = mid
		}
		blockID = b.allocID()
		args := make([]uint32, 0, 1+len(memberIDs))
		args = append(args, blockID)
		args = append(args, memberIDs...)
		emitOp(&b.typesGlobals, opTypeStruct, args...)
		b.addDecorate(blockID, decorBlock)
		for i, f := range t.Sub {
			off := uint32(t.StorageStructFieldOffset(i))
			b.addMemberDecorate(blockID, uint32(i), decorOffset, off)
			if stride, ok := matrixMemberStride(f, isUniform); ok {
				b.addMemberDecorate(blockID, uint32(i), decorColMajor)
				b.addMemberDecorate(blockID, uint32(i), decorMatrixStride, stride)
			}
		}
		return blockID, blockID, true, nil
	}

	innerID, err = b.layoutType(t, isUniform)
	if err != nil {
		return 0, 0, false, err
	}
	blockID = b.allocID()
	emitOp(&b.typesGlobals, opTypeStruct, blockID, innerID)
	b.addDecorate(blockID, decorBlock)
	b.addMemberDecorate(blockID, 0, decorOffset, 0)
	if stride, ok := matrixMemberStride(t, isUniform); ok {
		b.addMemberDecorate(blockID, 0, decorColMajor)
		b.addMemberDecorate(blockID, 0, decorMatrixStride, stride)
	}
	return blockID, innerID, false, nil
}

func (b *builder) constBool(v bool) uint32 {
	if id, ok := b.boolConsts[v]; ok {
		return id
	}
	tID := b.boolType()
	id := b.allocID()
	if v {
		emitOp(&b.typesGlobals, opConstantTrue, tID, id)
	} else {
		emitOp(&b.typesGlobals, opConstantFalse, tID, id)
	}
	b.boolConsts[v] = id
	return id
}

func (b *builder) constI32(v int32) uint32 {
	if id, ok := b.intConsts[v]; ok {
		return id
	}
	tID := b.intType()
	id := b.allocID()
	emitOp(&b.typesGlobals, opConstant, tID, id, uint32(v))
	b.intConsts[v] = id
	return id
}

func (b *builder) constU32(v uint32) uint32 {
	if id, ok := b.uintConsts[v]; ok {
		return id
	}
	tID := b.uintType()
	id := b.allocID()
	emitOp(&b.typesGlobals, opConstant, tID, id, v)
	b.uintConsts[v] = id
	return id
}

func (b *builder) constF32(v float32) uint32 {
	bits := math.Float32bits(v)
	if id, ok := b.floatConsts[bits]; ok {
		return id
	}
	tID := b.floatType()
	id := b.allocID()
	emitOp(&b.typesGlobals, opConstant, tID, id, bits)
	b.floatConsts[bits] = id
	return id
}

func (b *builder) constNull(typeID uint32) uint32 {
	if id, ok := b.nullConsts[typeID]; ok {
		return id
	}
	id := b.allocID()
	emitOp(&b.typesGlobals, opConstantNull, typeID, id)
	b.nullConsts[typeID] = id
	return id
}

func (b *builder) constFromValue(c constant.Value, unsigned bool) (uint32, shaderir.Type, error) {
	if c == nil {
		return b.constI32(0), shaderir.Type{Main: shaderir.Int}, nil
	}
	switch c.Kind() {
	case constant.Bool:
		return b.constBool(constant.BoolVal(c)), shaderir.Type{Main: shaderir.Bool}, nil
	case constant.Int:
		if unsigned {
			v, ok := constant.Uint64Val(c)
			if !ok {
				iv, _ := constant.Int64Val(c)
				v = uint64(uint32(iv))
			}
			return b.constU32(uint32(v)), shaderir.Type{Main: shaderir.Uint}, nil
		}
		v, ok := constant.Int64Val(c)
		if !ok {
			uv, _ := constant.Uint64Val(c)
			v = int64(int32(uv))
		}
		return b.constI32(int32(v)), shaderir.Type{Main: shaderir.Int}, nil
	case constant.Float:
		f, _ := constant.Float64Val(c)
		return b.constF32(float32(f)), shaderir.Type{Main: shaderir.Float}, nil
	default:
		return 0, shaderir.Type{}, fmt.Errorf("spirv: unsupported constant kind %v", c.Kind())
	}
}
