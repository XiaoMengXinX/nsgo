// Package spirv compiles shaderir compute programs into SPIR-V 1.4 binary modules,
// including SPV_KHR_ray_query hardware ray-query instructions.
package spirv

import (
	"encoding/binary"
	"fmt"

	"github.com/nsgo-dev/nsgo/internal/shaderir"
)

// BindingSlot describes a Vulkan descriptor binding declared in a SPIR-V module.
type BindingSlot struct {
	Group         uint32
	Binding       uint32
	Kind          shaderir.BindingKind
	Name          string
	StorageFormat shaderir.StorageTextureFormat
	StorageAccess shaderir.StorageAccess
}

// ComputeModule holds a compiled SPIR-V 1.4 compute shader module and its metadata.
type ComputeModule struct {
	Words         []uint32
	EntryPoint    string
	WorkgroupSize [3]uint32
	Bindings      []BindingSlot
	UsesRayQuery  bool
}

// Bytes returns the SPIR-V module encoded as little-endian bytes suitable for
// VkShaderModuleCreateInfo.pCode.
func (m ComputeModule) Bytes() []byte {
	out := make([]byte, len(m.Words)*4)
	for i, w := range m.Words {
		binary.LittleEndian.PutUint32(out[i*4:], w)
	}
	return out
}

// CompileOptions configures SPIR-V compute code generation.
type CompileOptions struct {
	// PreciseMath annotates floating-point arithmetic instructions with
	// NoContraction so drivers do not fuse separate multiply/add/sub operations
	// into contracted FMA instructions.
	PreciseMath bool
}

// CompileCompute emits a SPIR-V 1.4 compute shader module from p.
func CompileCompute(p *shaderir.Program) (ComputeModule, error) {
	return CompileComputeWithOptions(p, CompileOptions{})
}

// CompileComputeWithOptions emits a SPIR-V 1.4 compute shader module from p
// with the given options.
func CompileComputeWithOptions(p *shaderir.Program, opts CompileOptions) (ComputeModule, error) {
	if p == nil {
		return ComputeModule{}, fmt.Errorf("spirv: nil program")
	}
	if p.ComputeFunc.Block == nil {
		return ComputeModule{}, fmt.Errorf("spirv: program has no compute entry point")
	}

	entry := p.ComputeEntry
	if entry == "" {
		entry = "main"
	}
	ws := p.ComputeFunc.WorkgroupSize
	if ws[0] == 0 {
		ws[0] = 1
	}
	if ws[1] == 0 {
		ws[1] = 1
	}
	if ws[2] == 0 {
		ws[2] = 1
	}

	b := newBuilder(p)
	b.preciseMath = opts.PreciseMath
	if err := b.compileCompute(entry, ws); err != nil {
		return ComputeModule{}, err
	}

	return ComputeModule{
		Words:         b.assemble(),
		EntryPoint:    entry,
		WorkgroupSize: ws,
		Bindings:      b.bindingSlots,
		UsesRayQuery:  b.usesRayQuery,
	}, nil
}

type bindingVar struct {
	varID        uint32
	storageClass uint32
	blockTypeID  uint32 // outer Block struct for Uniform/StorageBuffer
	innerTypeID  uint32 // layoutType(b.Type) for Uniform/StorageBuffer, or handle type for AS/Image/Sampler
	directStruct bool   // true when blockTypeID IS b.Type's struct directly (no extra wrapper member 0)
	isUniform    bool
	isReadOnly   bool
	irType       shaderir.Type
}

type builder struct {
	p            *shaderir.Program
	usesRayQuery bool
	preciseMath  bool
	nextID       uint32
	glslExtID    uint32

	// SPIR-V module sections in logical layout order.
	capsAdded     map[uint32]bool
	extsAdded     map[string]bool
	capabilities  []uint32
	extensions    []uint32
	extInstImport []uint32
	entryPoints   []uint32
	execModes     []uint32
	debugNames    []uint32
	annotations   []uint32
	typesGlobals  []uint32
	functions     []uint32

	// Type and constant deduplication caches.
	voidID       uint32
	boolID       uint32
	intID        uint32
	uintID       uint32
	floatID      uint32
	accelTypeID  uint32
	rayQueryID   uint32
	samplerID    uint32
	vecTypes     map[vecTypeKey]uint32
	matTypes     map[matTypeKey]uint32
	ptrTypes     map[ptrTypeKey]uint32
	funcTypes    map[string]uint32
	imageTypes   map[imageTypeKey]uint32
	sampledImgs  map[uint32]uint32
	logicalTypes map[string]uint32
	layoutTypes  map[string]uint32

	boolConsts  map[bool]uint32
	intConsts   map[int32]uint32
	uintConsts  map[uint32]uint32
	floatConsts map[uint32]uint32
	nullConsts  map[uint32]uint32

	// Module-level variables and functions.
	interfaceIDs []uint32
	ifaceSeen    map[uint32]bool
	builtinVars  map[shaderir.StageBuiltin]uint32
	bindingVars  []bindingVar
	bindingSlots []BindingSlot
	privateVars  []uint32
	wgVars       []uint32
	funcIDs      map[int]uint32
	funcByIdx    map[int]*shaderir.Func

	// Lazily emitted ray query helper functions.
	rqCommittedFnID uint32
	rqCandidateFnID uint32
}

func newBuilder(p *shaderir.Program) *builder {
	b := &builder{
		p:            p,
		usesRayQuery: p.UsesRayQuery(),
		nextID:       1,
		capsAdded:    map[uint32]bool{},
		extsAdded:    map[string]bool{},
		vecTypes:     map[vecTypeKey]uint32{},
		matTypes:     map[matTypeKey]uint32{},
		ptrTypes:     map[ptrTypeKey]uint32{},
		funcTypes:    map[string]uint32{},
		imageTypes:   map[imageTypeKey]uint32{},
		sampledImgs:  map[uint32]uint32{},
		logicalTypes: map[string]uint32{},
		layoutTypes:  map[string]uint32{},
		boolConsts:   map[bool]uint32{},
		intConsts:    map[int32]uint32{},
		uintConsts:   map[uint32]uint32{},
		floatConsts:  map[uint32]uint32{},
		nullConsts:   map[uint32]uint32{},
		ifaceSeen:    map[uint32]bool{},
		builtinVars:  map[shaderir.StageBuiltin]uint32{},
		funcIDs:      map[int]uint32{},
		funcByIdx:    map[int]*shaderir.Func{},
	}
	for i := range p.Funcs {
		b.funcByIdx[p.Funcs[i].Index] = &p.Funcs[i]
	}
	return b
}

func (b *builder) allocID() uint32 {
	id := b.nextID
	b.nextID++
	return id
}

func emitOp(buf *[]uint32, op uint16, operands ...uint32) {
	*buf = append(*buf, encodeWord(op, 1+len(operands)))
	*buf = append(*buf, operands...)
}

func (b *builder) addCapability(c uint32) {
	if b.capsAdded[c] {
		return
	}
	b.capsAdded[c] = true
	emitOp(&b.capabilities, opCapability, c)
}

func (b *builder) addExtension(name string) {
	if b.extsAdded[name] {
		return
	}
	b.extsAdded[name] = true
	emitOp(&b.extensions, opExtension, encodeString(name)...)
}

func (b *builder) addName(id uint32, name string) {
	if name == "" {
		return
	}
	words := append([]uint32{id}, encodeString(name)...)
	emitOp(&b.debugNames, opName, words...)
}

func (b *builder) addDecorate(target uint32, dec uint32, lits ...uint32) {
	args := make([]uint32, 0, 2+len(lits))
	args = append(args, target, dec)
	args = append(args, lits...)
	emitOp(&b.annotations, opDecorate, args...)
}

func (b *builder) addMemberDecorate(structID uint32, member uint32, dec uint32, lits ...uint32) {
	args := make([]uint32, 0, 3+len(lits))
	args = append(args, structID, member, dec)
	args = append(args, lits...)
	emitOp(&b.annotations, opMemberDecorate, args...)
}

func (b *builder) addInterface(varID uint32) {
	if b.ifaceSeen[varID] {
		return
	}
	b.ifaceSeen[varID] = true
	b.interfaceIDs = append(b.interfaceIDs, varID)
}

func (b *builder) compileCompute(entry string, ws [3]uint32) error {
	b.addCapability(capShader)
	if b.usesRayQuery {
		b.addCapability(capRayQueryKHR)
		b.addExtension("SPV_KHR_ray_query")
	}

	b.glslExtID = b.allocID()
	emitOp(&b.extInstImport, opExtInstImport, append([]uint32{b.glslExtID}, encodeString("GLSL.std.450")...)...)

	// Declare bindings, privates, and workgroup variables.
	if err := b.declareBindings(); err != nil {
		return err
	}
	if err := b.declarePrivates(); err != nil {
		return err
	}
	if err := b.declareWorkgroups(); err != nil {
		return err
	}

	// Pre-allocate function IDs for helper functions reachable from @compute.
	reachable := map[int]bool{}
	for _, f := range b.p.ReachableFuncsFromBlock(b.p.ComputeFunc.Block) {
		reachable[f.Index] = true
	}
	var ordered []shaderir.Func
	for _, f := range b.p.FuncsInCallOrder() {
		if !reachable[f.Index] {
			continue
		}
		ordered = append(ordered, f)
		id := b.allocID()
		b.funcIDs[f.Index] = id
		b.addName(id, fmt.Sprintf("F%d", f.Index))
	}

	// Emit helper functions in dependency order.
	for _, f := range ordered {
		fn := f
		if err := b.emitHelperFunc(&fn); err != nil {
			return err
		}
	}

	// Emit compute entry point function.
	entryID := b.allocID()
	b.addName(entryID, entry)
	if err := b.emitComputeEntry(entryID, ws); err != nil {
		return err
	}

	// Emit OpEntryPoint and OpExecutionMode after all globals/builtins are registered.
	epWords := []uint32{execModelGLCompute, entryID}
	epWords = append(epWords, encodeString(entry)...)
	epWords = append(epWords, b.interfaceIDs...)
	emitOp(&b.entryPoints, opEntryPoint, epWords...)
	emitOp(&b.execModes, opExecutionMode, entryID, execModeLocalSize, ws[0], ws[1], ws[2])

	return nil
}

func (b *builder) declareBindings() error {
	b.bindingVars = make([]bindingVar, len(b.p.Bindings))
	b.bindingSlots = make([]BindingSlot, 0, len(b.p.Bindings))

	for i, bind := range b.p.Bindings {
		b.bindingSlots = append(b.bindingSlots, BindingSlot{
			Group:         bind.Group,
			Binding:       bind.Binding,
			Kind:          bind.Kind,
			Name:          bind.Name,
			StorageFormat: bind.StorageFormat,
			StorageAccess: bind.StorageAccess,
		})

		switch bind.Kind {
		case shaderir.BindingUniformBuffer:
			blockID, innerID, direct, err := b.blockType(bind.Type, true)
			if err != nil {
				return fmt.Errorf("spirv: binding %d (%s): %w", i, bind.Name, err)
			}
			ptrID := b.ptrType(storageClassUniform, blockID)
			varID := b.allocID()
			emitOp(&b.typesGlobals, opVariable, ptrID, varID, storageClassUniform)
			b.addDecorate(varID, decorDescriptorSet, bind.Group)
			b.addDecorate(varID, decorBinding, bind.Binding)
			b.addName(varID, fmt.Sprintf("B%d", i))
			b.addInterface(varID)
			b.bindingVars[i] = bindingVar{
				varID:        varID,
				storageClass: storageClassUniform,
				blockTypeID:  blockID,
				innerTypeID:  innerID,
				directStruct: direct,
				isUniform:    true,
				isReadOnly:   true,
				irType:       bind.Type,
			}

		case shaderir.BindingStorageBufferRead, shaderir.BindingStorageBufferReadWrite:
			readOnly := bind.Kind == shaderir.BindingStorageBufferRead
			blockID, innerID, direct, err := b.blockType(bind.Type, false)
			if err != nil {
				return fmt.Errorf("spirv: binding %d (%s): %w", i, bind.Name, err)
			}
			ptrID := b.ptrType(storageClassStorageBuffer, blockID)
			varID := b.allocID()
			emitOp(&b.typesGlobals, opVariable, ptrID, varID, storageClassStorageBuffer)
			b.addDecorate(varID, decorDescriptorSet, bind.Group)
			b.addDecorate(varID, decorBinding, bind.Binding)
			if readOnly {
				b.addDecorate(varID, decorNonWritable)
			}
			b.addName(varID, fmt.Sprintf("B%d", i))
			b.addInterface(varID)
			b.bindingVars[i] = bindingVar{
				varID:        varID,
				storageClass: storageClassStorageBuffer,
				blockTypeID:  blockID,
				innerTypeID:  innerID,
				directStruct: direct,
				isUniform:    false,
				isReadOnly:   readOnly,
				irType:       bind.Type,
			}

		case shaderir.BindingAccelerationStructure:
			b.usesRayQuery = true
			b.addCapability(capRayQueryKHR)
			b.addExtension("SPV_KHR_ray_query")
			asType := b.accelStructType()
			ptrID := b.ptrType(storageClassUniformConstant, asType)
			varID := b.allocID()
			emitOp(&b.typesGlobals, opVariable, ptrID, varID, storageClassUniformConstant)
			b.addDecorate(varID, decorDescriptorSet, bind.Group)
			b.addDecorate(varID, decorBinding, bind.Binding)
			b.addName(varID, fmt.Sprintf("B%d", i))
			b.addInterface(varID)
			b.bindingVars[i] = bindingVar{
				varID:        varID,
				storageClass: storageClassUniformConstant,
				innerTypeID:  asType,
				irType:       bind.Type,
			}

		case shaderir.BindingStorageTexture:
			imgType := b.storageImageType(bind.StorageFormat)
			ptrID := b.ptrType(storageClassUniformConstant, imgType)
			varID := b.allocID()
			emitOp(&b.typesGlobals, opVariable, ptrID, varID, storageClassUniformConstant)
			b.addDecorate(varID, decorDescriptorSet, bind.Group)
			b.addDecorate(varID, decorBinding, bind.Binding)
			if bind.StorageAccess == shaderir.StorageAccessWrite {
				b.addDecorate(varID, decorNonReadable)
			} else if bind.StorageAccess == shaderir.StorageAccessRead {
				b.addDecorate(varID, decorNonWritable)
			}
			b.addName(varID, fmt.Sprintf("B%d", i))
			b.addInterface(varID)
			b.bindingVars[i] = bindingVar{
				varID:        varID,
				storageClass: storageClassUniformConstant,
				innerTypeID:  imgType,
				irType:       bind.Type,
			}

		case shaderir.BindingTexture:
			imgType := b.sampledTextureImageType(bind.Type.Main)
			ptrID := b.ptrType(storageClassUniformConstant, imgType)
			varID := b.allocID()
			emitOp(&b.typesGlobals, opVariable, ptrID, varID, storageClassUniformConstant)
			b.addDecorate(varID, decorDescriptorSet, bind.Group)
			b.addDecorate(varID, decorBinding, bind.Binding)
			b.addName(varID, fmt.Sprintf("B%d", i))
			b.addInterface(varID)
			b.bindingVars[i] = bindingVar{
				varID:        varID,
				storageClass: storageClassUniformConstant,
				innerTypeID:  imgType,
				irType:       bind.Type,
			}

		case shaderir.BindingSampler:
			sampType := b.samplerType()
			ptrID := b.ptrType(storageClassUniformConstant, sampType)
			varID := b.allocID()
			emitOp(&b.typesGlobals, opVariable, ptrID, varID, storageClassUniformConstant)
			b.addDecorate(varID, decorDescriptorSet, bind.Group)
			b.addDecorate(varID, decorBinding, bind.Binding)
			b.addName(varID, fmt.Sprintf("B%d", i))
			b.addInterface(varID)
			b.bindingVars[i] = bindingVar{
				varID:        varID,
				storageClass: storageClassUniformConstant,
				innerTypeID:  sampType,
				irType:       bind.Type,
			}

		default:
			return fmt.Errorf("spirv: unsupported binding kind %d for binding %d", bind.Kind, i)
		}
	}
	return nil
}

func (b *builder) declarePrivates() error {
	b.privateVars = make([]uint32, len(b.p.Privates))
	for i, pt := range b.p.Privates {
		tID, err := b.logicalType(pt)
		if err != nil {
			return fmt.Errorf("spirv: private %d: %w", i, err)
		}
		ptrID := b.ptrType(storageClassPrivate, tID)
		initID := b.constNull(tID)
		varID := b.allocID()
		emitOp(&b.typesGlobals, opVariable, ptrID, varID, storageClassPrivate, initID)
		b.addName(varID, fmt.Sprintf("P%d", i))
		b.addInterface(varID)
		b.privateVars[i] = varID
	}
	return nil
}

func (b *builder) declareWorkgroups() error {
	b.wgVars = make([]uint32, len(b.p.Workgroups))
	for i, wt := range b.p.Workgroups {
		tID, err := b.logicalType(wt)
		if err != nil {
			return fmt.Errorf("spirv: workgroup %d: %w", i, err)
		}
		ptrID := b.ptrType(storageClassWorkgroup, tID)
		varID := b.allocID()
		emitOp(&b.typesGlobals, opVariable, ptrID, varID, storageClassWorkgroup)
		b.addName(varID, fmt.Sprintf("W%d", i))
		b.addInterface(varID)
		b.wgVars[i] = varID
	}
	return nil
}

func (b *builder) builtinInputVar(bi shaderir.StageBuiltin) (uint32, error) {
	if id, ok := b.builtinVars[bi]; ok {
		return id, nil
	}
	var spvBuiltIn uint32
	var tID uint32
	var name string
	switch bi {
	case shaderir.BuiltinGlobalInvocationID:
		spvBuiltIn = builtInGlobalInvocationId
		tID = b.vecType(b.uintType(), 3)
		name = "gl_GlobalInvocationID"
	case shaderir.BuiltinLocalInvocationID:
		spvBuiltIn = builtInLocalInvocationId
		tID = b.vecType(b.uintType(), 3)
		name = "gl_LocalInvocationID"
	case shaderir.BuiltinWorkgroupID:
		spvBuiltIn = builtInWorkgroupId
		tID = b.vecType(b.uintType(), 3)
		name = "gl_WorkGroupID"
	case shaderir.BuiltinNumWorkgroups:
		spvBuiltIn = builtInNumWorkgroups
		tID = b.vecType(b.uintType(), 3)
		name = "gl_NumWorkGroups"
	case shaderir.BuiltinLocalInvocationIndex:
		spvBuiltIn = builtInLocalInvocationIndex
		tID = b.uintType()
		name = "gl_LocalInvocationIndex"
	default:
		return 0, fmt.Errorf("spirv: unsupported compute builtin %v", bi)
	}
	ptrID := b.ptrType(storageClassInput, tID)
	varID := b.allocID()
	emitOp(&b.typesGlobals, opVariable, ptrID, varID, storageClassInput)
	b.addDecorate(varID, decorBuiltIn, spvBuiltIn)
	b.addName(varID, name)
	b.addInterface(varID)
	b.builtinVars[bi] = varID
	return varID, nil
}

func (b *builder) assemble() []uint32 {
	total := 5 +
		len(b.capabilities) +
		len(b.extensions) +
		len(b.extInstImport) +
		3 + // OpMemoryModel Logical GLSL450
		len(b.entryPoints) +
		len(b.execModes) +
		len(b.debugNames) +
		len(b.annotations) +
		len(b.typesGlobals) +
		len(b.functions)

	words := make([]uint32, 0, total)
	words = append(words, magicNumber, version14, generatorID, b.nextID, schemaVersion)
	words = append(words, b.capabilities...)
	words = append(words, b.extensions...)
	words = append(words, b.extInstImport...)
	emitOp(&words, opMemoryModel, addressingModelLogical, memoryModelGLSL450)
	words = append(words, b.entryPoints...)
	words = append(words, b.execModes...)
	words = append(words, b.debugNames...)
	words = append(words, b.annotations...)
	words = append(words, b.typesGlobals...)
	words = append(words, b.functions...)
	return words
}
