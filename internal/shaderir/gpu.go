package shaderir

import (
	"slices"
	"strings"
)

// StageBuiltin identifies a shader stage built-in input or output.
type StageBuiltin uint8

const (
	BuiltinNone StageBuiltin = iota
	BuiltinPosition
	BuiltinVertexIndex
	BuiltinInstanceIndex
	BuiltinFrontFacing
	BuiltinFragDepth
	BuiltinGlobalInvocationID
	BuiltinLocalInvocationID
	BuiltinWorkgroupID
	BuiltinNumWorkgroups
	BuiltinLocalInvocationIndex
)

func (b StageBuiltin) String() string {
	switch b {
	case BuiltinPosition:
		return "position"
	case BuiltinVertexIndex:
		return "vertex_index"
	case BuiltinInstanceIndex:
		return "instance_index"
	case BuiltinFrontFacing:
		return "front_facing"
	case BuiltinFragDepth:
		return "frag_depth"
	case BuiltinGlobalInvocationID:
		return "global_invocation_id"
	case BuiltinLocalInvocationID:
		return "local_invocation_id"
	case BuiltinWorkgroupID:
		return "workgroup_id"
	case BuiltinNumWorkgroups:
		return "num_workgroups"
	case BuiltinLocalInvocationIndex:
		return "local_invocation_index"
	default:
		return ""
	}
}

// Interpolation specifies how a varying is interpolated across a primitive.
type Interpolation uint8

const (
	InterpPerspective Interpolation = iota
	InterpFlat
	InterpLinear
)

func (i Interpolation) String() string {
	switch i {
	case InterpFlat:
		return "flat"
	case InterpLinear:
		return "linear"
	default:
		return "perspective"
	}
}

// StageIO carries optional location, built-in, name, and interpolation metadata
// for a vertex attribute or inter-stage varying.
type StageIO struct {
	Name          string
	Location      uint32
	Builtin       StageBuiltin
	Interpolation Interpolation
}

// BindingKind classifies an explicit @group(G) @binding(B) resource binding.
type BindingKind uint8

const (
	BindingUniformBuffer BindingKind = iota
	BindingStorageBufferRead
	BindingTexture
	BindingSampler
	BindingStorageBufferReadWrite
	BindingStorageTexture
	BindingAccelerationStructure
)

// StorageTextureFormat identifies the texel format of a storage texture binding.
type StorageTextureFormat uint8

const (
	StorageFormatUndefined StorageTextureFormat = iota
	StorageFormatRGBA8Unorm
	StorageFormatRGBA16Float
	StorageFormatRGBA32Float
	StorageFormatR32Float
	StorageFormatR32Uint
	StorageFormatR32Sint
)

func (f StorageTextureFormat) WGSLName() string {
	switch f {
	case StorageFormatRGBA8Unorm:
		return "rgba8unorm"
	case StorageFormatRGBA16Float:
		return "rgba16float"
	case StorageFormatRGBA32Float:
		return "rgba32float"
	case StorageFormatR32Float:
		return "r32float"
	case StorageFormatR32Uint:
		return "r32uint"
	case StorageFormatR32Sint:
		return "r32sint"
	default:
		return "rgba8unorm"
	}
}

func (f StorageTextureFormat) GLSLName() string {
	switch f {
	case StorageFormatRGBA8Unorm:
		return "rgba8"
	case StorageFormatRGBA16Float:
		return "rgba16f"
	case StorageFormatRGBA32Float:
		return "rgba32f"
	case StorageFormatR32Float:
		return "r32f"
	case StorageFormatR32Uint:
		return "r32ui"
	case StorageFormatR32Sint:
		return "r32i"
	default:
		return "rgba8"
	}
}

// StorageAccess identifies the access mode of a storage buffer or storage texture.
type StorageAccess uint8

const (
	StorageAccessRead StorageAccess = iota
	StorageAccessWrite
	StorageAccessReadWrite
)

func (a StorageAccess) WGSLName() string {
	switch a {
	case StorageAccessRead:
		return "read"
	case StorageAccessReadWrite:
		return "read_write"
	default:
		return "write"
	}
}

// Binding describes a resource declared with @group(G) @binding(B).
type Binding struct {
	Group         uint32
	Binding       uint32
	Name          string
	Kind          BindingKind
	Type          Type
	StorageFormat StorageTextureFormat
	StorageAccess StorageAccess
}

// IsPipeline reports whether p uses explicit GPU pipeline stages or bindings
// rather than the legacy fragment-only UI shader convention.
func (p *Program) IsPipeline() bool {
	return len(p.Bindings) > 0 || len(p.Workgroups) > 0 || len(p.AttributeMeta) > 0 || len(p.VaryingMeta) > 0 || len(p.FragmentOutputs) > 0 || p.FragmentVoid || p.VertexEntry != "" || p.FragmentEntry != "" || p.ComputeEntry != "" || p.ComputeFunc.Block != nil
}

// UsesRayQuery reports whether p binds an acceleration structure, holds a ray_query/acceleration_structure value, or calls a ray query built-in.
func (p *Program) UsesRayQuery() bool {
	for _, b := range p.Bindings {
		if b.Kind == BindingAccelerationStructure {
			return true
		}
	}
	return p.callsRayQuery(p.ComputeFunc.Block, p.VertexFunc.Block, p.FragmentFunc.Block) || p.callsRayQuery(nil)
}

func typeUsesRayQuery(t Type) bool {
	switch t.Main {
	case RayQuery, AccelerationStructure:
		return true
	}
	return slices.ContainsFunc(t.Sub, typeUsesRayQuery)
}

func blockUsesRayQueryType(b *Block) bool {
	if b == nil {
		return false
	}
	if slices.ContainsFunc(b.LocalVars, typeUsesRayQuery) {
		return true
	}
	for i := range b.Stmts {
		if slices.ContainsFunc(b.Stmts[i].Blocks, blockUsesRayQueryType) {
			return true
		}
	}
	return false
}

func funcUsesRayQueryType(f *Func) bool {
	if typeUsesRayQuery(f.Return) {
		return true
	}
	if slices.ContainsFunc(f.InParams, typeUsesRayQuery) {
		return true
	}
	return blockUsesRayQueryType(f.Block)
}

// callsRayQuery reports whether roots, or the functions they reach, use a ray query built-in, ray_query/acceleration_structure type, or acceleration_structure binding; with a nil root, whether any function of p does.
func (p *Program) callsRayQuery(roots ...*Block) bool {
	funcs := make(map[int]*Func, len(p.Funcs))
	for i := range p.Funcs {
		funcs[p.Funcs[i].Index] = &p.Funcs[i]
	}
	all := len(roots) == 1 && roots[0] == nil
	if all {
		roots = roots[:0]
		for i := range p.Funcs {
			if funcUsesRayQueryType(&p.Funcs[i]) {
				return true
			}
			roots = append(roots, p.Funcs[i].Block)
		}
	}
	seen := map[int]bool{}
	found := false
	var visit func(e *Expr)
	visit = func(e *Expr) {
		switch {
		case e.Type == BuiltinFuncExpr && strings.HasPrefix(string(e.BuiltinFunc), "rayQuery"):
			found = true
		case e.Type == BindingVariable && e.Index >= 0 && e.Index < len(p.Bindings) && p.Bindings[e.Index].Kind == BindingAccelerationStructure:
			found = true
		case e.Type == FunctionExpr && !all && !seen[e.Index]:
			seen[e.Index] = true
			if fn := funcs[e.Index]; fn != nil {
				if funcUsesRayQueryType(fn) {
					found = true
					return
				}
				walkExprs(visit, fn.Block)
			}
		}
	}
	for _, b := range roots {
		if blockUsesRayQueryType(b) {
			return true
		}
		walkExprs(visit, b)
	}
	return found
}

// FuncsInCallOrder returns p.Funcs with every function after the functions it calls, otherwise in source order. WGSL lets a function call one declared later, but MSL, HLSL and GLSL need a function declared before its first call, so their pipeline backends emit functions in this order. WGSL forbids recursion; a cycle, which the front end rejects, keeps the order in which it is first reached.
func (p *Program) FuncsInCallOrder() []Func {
	pos := make(map[int]int, len(p.Funcs))
	for i, f := range p.Funcs {
		pos[f.Index] = i
	}
	out := make([]Func, 0, len(p.Funcs))
	visited := make([]bool, len(p.Funcs))
	var visit func(i int)
	visit = func(i int) {
		if visited[i] {
			return
		}
		visited[i] = true
		walkExprs(func(e *Expr) {
			if e.Type != FunctionExpr {
				return
			}
			if j, ok := pos[e.Index]; ok {
				visit(j)
			}
		}, p.Funcs[i].Block)
		out = append(out, p.Funcs[i])
	}
	for i := range p.Funcs {
		visit(i)
	}
	return out
}

// StorageAlignBytes returns the natural WGSL type alignment in bytes for
// both uniform and storage buffers. Uniform declarations have extra layout
// constraints, but those do not change the type's layout.
func (t Type) StorageAlignBytes() int {
	switch t.Main {
	case Vec2, IVec2, UVec2, Mat2, Mat3x2, Mat4x2:
		return 8
	case Vec3, Vec4, IVec3, IVec4, UVec3, UVec4, Mat2x3, Mat2x4, Mat3, Mat3x4, Mat4x3, Mat4:
		return 16
	case Array:
		if len(t.Sub) == 0 {
			return 4
		}
		return t.Sub[0].StorageAlignBytes()
	case Struct:
		maxAlign := 4
		for _, f := range t.Sub {
			if a := f.StorageAlignBytes(); a > maxAlign {
				maxAlign = a
			}
		}
		return maxAlign
	default:
		return 4
	}
}

// StorageStride returns the natural WGSL array element stride in bytes for t.
func (t Type) StorageStride() int {
	return roundUp(t.StorageSizeBytes(), t.StorageAlignBytes())
}

// StorageSizeBytes returns the natural WGSL byte size of t, or 0 for a
// runtime-sized array (Length == 0).
func (t Type) StorageSizeBytes() int {
	switch t.Main {
	case Bool, Int, Uint, Float, AtomicInt, AtomicUint:
		return 4
	case Vec2, IVec2, UVec2:
		return 8
	case Vec3, IVec3, UVec3:
		return 12
	case Vec4, IVec4, UVec4, Mat2:
		return 16
	case Mat3x2:
		return 24
	case Mat2x3, Mat2x4, Mat4x2:
		return 32
	case Mat3, Mat3x4:
		return 48
	case Mat4x3, Mat4:
		return 64
	case Array:
		if len(t.Sub) == 0 || t.Length == 0 {
			return 0
		}
		return t.Sub[0].StorageStride() * t.Length
	case Struct:
		offset := 0
		maxAlign := 4
		for _, f := range t.Sub {
			a := f.StorageAlignBytes()
			maxAlign = max(maxAlign, a)
			offset = roundUp(offset, a) + f.StorageSizeBytes()
		}
		return roundUp(offset, maxAlign)
	default:
		return 0
	}
}

// StorageStructFieldOffset returns the natural WGSL byte offset of field idx
// in a Struct type.
func (t Type) StorageStructFieldOffset(idx int) int {
	if t.Main != Struct || idx < 0 || idx >= len(t.Sub) {
		return 0
	}
	offset := 0
	for i := 0; i <= idx; i++ {
		f := t.Sub[i]
		offset = roundUp(offset, f.StorageAlignBytes())
		if i == idx {
			return offset
		}
		offset += f.StorageSizeBytes()
	}
	return offset
}

func roundUp(n, align int) int {
	if align <= 1 {
		return n
	}
	return (n + align - 1) / align * align
}
