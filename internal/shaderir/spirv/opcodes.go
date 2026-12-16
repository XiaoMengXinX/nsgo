package spirv

// SPIR-V 1.4 binary format constants and instruction opcodes, following the
// Khronos SPIR-V 1.4 specification, GLSL.std.450, and SPV_KHR_ray_query.
const (
	magicNumber   uint32 = 0x07230203
	version14     uint32 = 0x00010400 // SPIR-V 1.4
	generatorID   uint32 = 0
	schemaVersion uint32 = 0
)

// Core SPIR-V opcodes.
const (
	opNop           uint16 = 0
	opUndef         uint16 = 1
	opName          uint16 = 5
	opMemberName    uint16 = 6
	opExtension     uint16 = 10
	opExtInstImport uint16 = 11
	opExtInst       uint16 = 12
	opMemoryModel   uint16 = 14
	opEntryPoint    uint16 = 15
	opExecutionMode uint16 = 16
	opCapability    uint16 = 17

	// Types.
	opTypeVoid         uint16 = 19
	opTypeBool         uint16 = 20
	opTypeInt          uint16 = 21
	opTypeFloat        uint16 = 22
	opTypeVector       uint16 = 23
	opTypeMatrix       uint16 = 24
	opTypeImage        uint16 = 25
	opTypeSampler      uint16 = 26
	opTypeSampledImage uint16 = 27
	opTypeArray        uint16 = 28
	opTypeRuntimeArray uint16 = 29
	opTypeStruct       uint16 = 30
	opTypePointer      uint16 = 32
	opTypeFunction     uint16 = 33

	// Constants.
	opConstantTrue      uint16 = 41
	opConstantFalse     uint16 = 42
	opConstant          uint16 = 43
	opConstantComposite uint16 = 44
	opConstantNull      uint16 = 46

	// Functions.
	opFunction          uint16 = 54
	opFunctionParameter uint16 = 55
	opFunctionEnd       uint16 = 56
	opFunctionCall      uint16 = 57

	// Memory.
	opVariable    uint16 = 59
	opLoad        uint16 = 61
	opStore       uint16 = 62
	opAccessChain uint16 = 65
	opArrayLength uint16 = 68

	// Annotations.
	opDecorate       uint16 = 71
	opMemberDecorate uint16 = 72

	// Composite and matrix.
	opVectorExtractDynamic uint16 = 77
	opVectorInsertDynamic  uint16 = 78
	opVectorShuffle        uint16 = 79
	opCompositeConstruct   uint16 = 80
	opCompositeExtract     uint16 = 81
	opCompositeInsert      uint16 = 82
	opCopyObject           uint16 = 83
	opTranspose            uint16 = 84
	opCopyLogical          uint16 = 400

	// Images.
	opSampledImage               uint16 = 86
	opImageSampleExplicitLod     uint16 = 88
	opImageSampleDrefExplicitLod uint16 = 90
	opImageFetch                 uint16 = 95
	opImageRead                  uint16 = 98
	opImageWrite                 uint16 = 99
	opImageQuerySizeLod          uint16 = 103
	opImageQuerySize             uint16 = 104

	// Conversions.
	opConvertFToU uint16 = 109
	opConvertFToS uint16 = 110
	opConvertSToF uint16 = 111
	opConvertUToF uint16 = 112
	opBitcast     uint16 = 124

	// Arithmetic.
	opSNegate           uint16 = 126
	opFNegate           uint16 = 127
	opIAdd              uint16 = 128
	opFAdd              uint16 = 129
	opISub              uint16 = 130
	opFSub              uint16 = 131
	opIMul              uint16 = 132
	opFMul              uint16 = 133
	opUDiv              uint16 = 134
	opSDiv              uint16 = 135
	opFDiv              uint16 = 136
	opUMod              uint16 = 137
	opSRem              uint16 = 138
	opSMod              uint16 = 139
	opFRem              uint16 = 140
	opFMod              uint16 = 141
	opVectorTimesScalar uint16 = 142
	opMatrixTimesScalar uint16 = 143
	opVectorTimesMatrix uint16 = 144
	opMatrixTimesVector uint16 = 145
	opMatrixTimesMatrix uint16 = 146
	opDot               uint16 = 148

	// Relational and logical.
	opAny                  uint16 = 154
	opAll                  uint16 = 155
	opLogicalEqual         uint16 = 164
	opLogicalNotEqual      uint16 = 165
	opLogicalOr            uint16 = 166
	opLogicalAnd           uint16 = 167
	opLogicalNot           uint16 = 168
	opSelect               uint16 = 169
	opIEqual               uint16 = 170
	opINotEqual            uint16 = 171
	opUGreaterThan         uint16 = 172
	opSGreaterThan         uint16 = 173
	opUGreaterThanEqual    uint16 = 174
	opSGreaterThanEqual    uint16 = 175
	opULessThan            uint16 = 176
	opSLessThan            uint16 = 177
	opULessThanEqual       uint16 = 178
	opSLessThanEqual       uint16 = 179
	opFOrdEqual            uint16 = 180
	opFUnordEqual          uint16 = 181
	opFOrdNotEqual         uint16 = 182
	opFUnordNotEqual       uint16 = 183
	opFOrdLessThan         uint16 = 184
	opFOrdGreaterThan      uint16 = 186
	opFOrdLessThanEqual    uint16 = 188
	opFOrdGreaterThanEqual uint16 = 190

	// Bitwise.
	opShiftRightLogical    uint16 = 194
	opShiftRightArithmetic uint16 = 195
	opShiftLeftLogical     uint16 = 196
	opBitwiseOr            uint16 = 197
	opBitwiseXor           uint16 = 198
	opBitwiseAnd           uint16 = 199
	opNot                  uint16 = 200

	// Barriers and atomics.
	opControlBarrier        uint16 = 224
	opMemoryBarrier         uint16 = 225
	opAtomicLoad            uint16 = 227
	opAtomicStore           uint16 = 228
	opAtomicExchange        uint16 = 229
	opAtomicCompareExchange uint16 = 230
	opAtomicIAdd            uint16 = 234
	opAtomicISub            uint16 = 235
	opAtomicSMin            uint16 = 236
	opAtomicUMin            uint16 = 237
	opAtomicSMax            uint16 = 238
	opAtomicUMax            uint16 = 239
	opAtomicAnd             uint16 = 240
	opAtomicOr              uint16 = 241
	opAtomicXor             uint16 = 242

	// Control flow.
	opPhi               uint16 = 245
	opLoopMerge         uint16 = 246
	opSelectionMerge    uint16 = 247
	opLabel             uint16 = 248
	opBranch            uint16 = 249
	opBranchConditional uint16 = 250
	opSwitch            uint16 = 251
	opReturn            uint16 = 253
	opReturnValue       uint16 = 254
	opUnreachable       uint16 = 255

	// SPV_KHR_ray_query opcodes.
	opTypeRayQueryKHR                                   uint16 = 4472
	opRayQueryInitializeKHR                             uint16 = 4473
	opRayQueryTerminateKHR                              uint16 = 4474
	opRayQueryGenerateIntersectionKHR                   uint16 = 4475
	opRayQueryConfirmIntersectionKHR                    uint16 = 4476
	opRayQueryProceedKHR                                uint16 = 4477
	opRayQueryGetIntersectionTypeKHR                    uint16 = 4479
	opTypeAccelerationStructureKHR                      uint16 = 5341
	opRayQueryGetIntersectionTKHR                       uint16 = 6018
	opRayQueryGetIntersectionInstanceCustomIndexKHR     uint16 = 6019
	opRayQueryGetIntersectionInstanceIdKHR              uint16 = 6020
	opRayQueryGetIntersectionInstanceSBTRecordOffsetKHR uint16 = 6021
	opRayQueryGetIntersectionGeometryIndexKHR           uint16 = 6022
	opRayQueryGetIntersectionPrimitiveIndexKHR          uint16 = 6023
	opRayQueryGetIntersectionBarycentricsKHR            uint16 = 6024
	opRayQueryGetIntersectionFrontFaceKHR               uint16 = 6025
	opRayQueryGetIntersectionCandidateAABBOpaqueKHR     uint16 = 6026
	opRayQueryGetIntersectionObjectRayDirectionKHR      uint16 = 6027
	opRayQueryGetIntersectionObjectRayOriginKHR         uint16 = 6028
	opRayQueryGetWorldRayDirectionKHR                   uint16 = 6029
	opRayQueryGetWorldRayOriginKHR                      uint16 = 6030
	opRayQueryGetIntersectionObjectToWorldKHR           uint16 = 6031
	opRayQueryGetIntersectionWorldToObjectKHR           uint16 = 6032
)

// SPIR-V capabilities.
const (
	capMatrix                         uint32 = 0
	capShader                         uint32 = 1
	capImageQuery                     uint32 = 50
	capStorageImageReadWithoutFormat  uint32 = 55
	capStorageImageWriteWithoutFormat uint32 = 56
	capRayQueryKHR                    uint32 = 4472
)

// SPIR-V addressing and memory models.
const (
	addressingModelLogical uint32 = 0
	memoryModelGLSL450     uint32 = 1
)

// SPIR-V execution models and modes.
const (
	execModelGLCompute uint32 = 5
	execModeLocalSize  uint32 = 17
)

// SPIR-V storage classes.
const (
	storageClassUniformConstant uint32 = 0
	storageClassInput           uint32 = 1
	storageClassUniform         uint32 = 2
	storageClassWorkgroup       uint32 = 4
	storageClassPrivate         uint32 = 6
	storageClassFunction        uint32 = 7
	storageClassStorageBuffer   uint32 = 12
)

// SPIR-V decorations.
const (
	decorBlock         uint32 = 2
	decorRowMajor      uint32 = 4
	decorColMajor      uint32 = 5
	decorArrayStride   uint32 = 6
	decorMatrixStride  uint32 = 7
	decorBuiltIn       uint32 = 11
	decorNonWritable   uint32 = 24
	decorNonReadable   uint32 = 25
	decorBinding       uint32 = 33
	decorDescriptorSet uint32 = 34
	decorOffset        uint32 = 35
	decorNoContraction uint32 = 42
)

// SPIR-V compute BuiltIn values.
const (
	builtInNumWorkgroups        uint32 = 24
	builtInWorkgroupId          uint32 = 26
	builtInLocalInvocationId    uint32 = 27
	builtInGlobalInvocationId   uint32 = 28
	builtInLocalInvocationIndex uint32 = 29
)

// SPIR-V execution/memory scopes and semantics.
const (
	scopeDevice    uint32 = 1
	scopeWorkgroup uint32 = 2

	memSemNone            uint32 = 0x0000
	memSemAcquireRelease  uint32 = 0x0008
	memSemUniformMemory   uint32 = 0x0040
	memSemWorkgroupMemory uint32 = 0x0100
)

// SPIR-V control flow / function masks.
const (
	selectionControlNone uint32 = 0
	loopControlNone      uint32 = 0
	functionControlNone  uint32 = 0
)

// SPIR-V image dimensions, formats, and operands.
const (
	dim2D   uint32 = 1
	dim3D   uint32 = 2
	dimCube uint32 = 3

	imgFmtUnknown uint32 = 0
	imgFmtRgba32f uint32 = 1
	imgFmtRgba16f uint32 = 2
	imgFmtR32f    uint32 = 3
	imgFmtRgba8   uint32 = 4
	imgFmtR32i    uint32 = 24
	imgFmtR32ui   uint32 = 33

	imageOperandLodMask         uint32 = 0x02
	imageOperandGradMask        uint32 = 0x04
	imageOperandConstOffsetMask uint32 = 0x08
)

// GLSL.std.450 extended instruction opcodes.
const (
	glslRound       uint32 = 1
	glslRoundEven   uint32 = 2
	glslTrunc       uint32 = 3
	glslFAbs        uint32 = 4
	glslSAbs        uint32 = 5
	glslFSign       uint32 = 6
	glslSSign       uint32 = 7
	glslFloor       uint32 = 8
	glslCeil        uint32 = 9
	glslFract       uint32 = 10
	glslRadians     uint32 = 11
	glslDegrees     uint32 = 12
	glslSin         uint32 = 13
	glslCos         uint32 = 14
	glslTan         uint32 = 15
	glslAsin        uint32 = 16
	glslAcos        uint32 = 17
	glslAtan        uint32 = 18
	glslSinh        uint32 = 19
	glslCosh        uint32 = 20
	glslTanh        uint32 = 21
	glslAtan2       uint32 = 25
	glslPow         uint32 = 26
	glslExp         uint32 = 27
	glslLog         uint32 = 28
	glslExp2        uint32 = 29
	glslLog2        uint32 = 30
	glslSqrt        uint32 = 31
	glslInverseSqrt uint32 = 32
	glslDeterminant uint32 = 33
	glslFMin        uint32 = 37
	glslUMin        uint32 = 38
	glslSMin        uint32 = 39
	glslFMax        uint32 = 40
	glslUMax        uint32 = 41
	glslSMax        uint32 = 42
	glslFClamp      uint32 = 43
	glslUClamp      uint32 = 44
	glslSClamp      uint32 = 45
	glslFMix        uint32 = 46
	glslStep        uint32 = 48
	glslSmoothStep  uint32 = 49
	glslLength      uint32 = 66
	glslDistance    uint32 = 67
	glslCross       uint32 = 68
	glslNormalize   uint32 = 69
	glslFaceForward uint32 = 70
	glslReflect     uint32 = 71
	glslRefract     uint32 = 72
)

// SPV_KHR_ray_query intersection enums.
const (
	rayQueryIntersectionCandidate uint32 = 0
	rayQueryIntersectionCommitted uint32 = 1

	rayQueryCandidateTriangle uint32 = 0
	rayQueryCandidateAABB     uint32 = 1

	rayQueryCommittedNone      uint32 = 0
	rayQueryCommittedTriangle  uint32 = 1
	rayQueryCommittedGenerated uint32 = 2
)

// WGSL RAY_QUERY_INTERSECTION_* constants (matching internal/shader/wgsl/rayquery.go).
const (
	wgslRayIntersectionNone      uint32 = 0
	wgslRayIntersectionTriangle  uint32 = 1
	wgslRayIntersectionGenerated uint32 = 2
	wgslRayIntersectionAABB      uint32 = 3
)

func encodeWord(op uint16, wordCount int) uint32 {
	return uint32(wordCount)<<16 | uint32(op)
}

func encodeString(s string) []uint32 {
	n := len(s) + 1 // null-terminated
	words := make([]uint32, (n+3)/4)
	for i := 0; i < len(s); i++ {
		words[i/4] |= uint32(s[i]) << (8 * uint(i%4))
	}
	return words
}
