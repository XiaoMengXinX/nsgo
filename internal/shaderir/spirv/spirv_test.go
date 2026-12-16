package spirv

import (
	"encoding/binary"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/shader/wgsl"
	"github.com/nsgo-dev/nsgo/internal/shaderir"
)

func compileWGSLCompute(t *testing.T, src string) (ComputeModule, *parsedSPIRV) {
	t.Helper()
	pp, err := wgsl.CompilePipeline(src)
	if err != nil {
		t.Fatalf("wgsl.CompilePipeline: %v", err)
	}
	mod, err := CompileCompute(pp.IR)
	if err != nil {
		t.Fatalf("CompileCompute: %v", err)
	}
	parsed := validateSPIRV(t, mod.Words)
	return mod, parsed
}

func TestCompileComputeErrors(t *testing.T) {
	if _, err := CompileCompute(nil); err == nil {
		t.Fatal("CompileCompute(nil) succeeded, want error")
	}
	if _, err := CompileCompute(&shaderir.Program{}); err == nil {
		t.Fatal("CompileCompute(empty) succeeded, want error")
	}
}

func TestComputeBytesLittleEndian(t *testing.T) {
	const src = `
@group(0) @binding(0) var<storage, read_write> out: array<u32>;
@compute @workgroup_size(4, 2, 1)
fn cs_main(@builtin(global_invocation_id) gid: vec3<u32>) {
	out[gid.x] = gid.x + gid.y;
}
`
	mod, _ := compileWGSLCompute(t, src)
	if mod.EntryPoint != "cs_main" {
		t.Fatalf("EntryPoint = %q, want cs_main", mod.EntryPoint)
	}
	if mod.WorkgroupSize != [3]uint32{4, 2, 1} {
		t.Fatalf("WorkgroupSize = %v, want [4 2 1]", mod.WorkgroupSize)
	}
	bs := mod.Bytes()
	if len(bs) != len(mod.Words)*4 {
		t.Fatalf("Bytes len = %d, want %d", len(bs), len(mod.Words)*4)
	}
	if got := binary.LittleEndian.Uint32(bs[0:4]); got != magicNumber {
		t.Fatalf("Bytes magic = 0x%08x, want 0x%08x", got, magicNumber)
	}
}

func TestComputeAllBuiltinsAndStructInput(t *testing.T) {
	const src = `
struct ComputeIn {
	@builtin(global_invocation_id) gid: vec3<u32>,
	@builtin(local_invocation_id) lid: vec3<u32>,
	@builtin(local_invocation_index) lidx: u32,
	@builtin(workgroup_id) wid: vec3<u32>,
	@builtin(num_workgroups) nwg: vec3<u32>,
}

@group(0) @binding(0) var<storage, read_write> out: array<u32>;

@compute @workgroup_size(8, 4, 2)
fn main(in: ComputeIn) {
	let idx = in.gid.x;
	out[idx] = in.gid.x + in.lid.y + in.lidx + in.wid.z + in.nwg.x;
}
`
	mod, parsed := compileWGSLCompute(t, src)
	if mod.WorkgroupSize != [3]uint32{8, 4, 2} {
		t.Fatalf("WorkgroupSize = %v, want [8 4 2]", mod.WorkgroupSize)
	}
	wantBuiltins := map[uint32]bool{
		builtInGlobalInvocationId:   false,
		builtInLocalInvocationId:    false,
		builtInLocalInvocationIndex: false,
		builtInWorkgroupId:          false,
		builtInNumWorkgroups:        false,
	}
	for _, decs := range parsed.decorates {
		for _, in := range decs {
			if in.operands[1] == decorBuiltIn {
				if _, ok := wantBuiltins[in.operands[2]]; ok {
					wantBuiltins[in.operands[2]] = true
				}
			}
		}
	}
	for bi, found := range wantBuiltins {
		if !found {
			t.Errorf("missing BuiltIn decoration %d", bi)
		}
	}
}

func TestComputeUniformAndStorageLayoutsStd140Std430(t *testing.T) {
	const src = `
struct Packet {
	d: vec3<f32>,
	s: f32,
	lead: f32,
	tail: vec3<f32>,
}

struct Mats {
	m33: mat3x3<f32>,
	s0: f32,
	m43: mat4x3<f32>,
	s1: f32,
}

struct OutBuf {
	count: u32,
	items: array<Packet>,
}

@group(0) @binding(0) var<uniform> u: Packet;
@group(0) @binding(1) var<uniform> mats: Mats;
@group(1) @binding(0) var<storage, read> src: array<Packet>;
@group(1) @binding(1) var<storage, read_write> dst: OutBuf;

@compute @workgroup_size(16)
fn run(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= arrayLength(&src) || i >= arrayLength(&dst.items)) {
		return;
	}
	let p = src[i];
	let v = mats.m33 * (u.d + p.d);
	let w = mats.m43 * vec4<f32>(v, u.s + p.s + mats.s0 + mats.s1);
	var o: Packet;
	o.d = w;
	o.s = p.lead;
	o.lead = u.lead;
	o.tail = p.tail;
	dst.items[i] = o;
	if (i == 0u) {
		dst.count = arrayLength(&dst.items);
	}
}
`
	mod, parsed := compileWGSLCompute(t, src)
	if len(mod.Bindings) != 4 {
		t.Fatalf("len(Bindings) = %d, want 4", len(mod.Bindings))
	}
	if mod.Bindings[2].Group != 1 || mod.Bindings[2].Binding != 0 || mod.Bindings[3].Group != 1 || mod.Bindings[3].Binding != 1 {
		t.Fatalf("unexpected multi-group bindings: %+v", mod.Bindings)
	}
	if parsed.opCounts[opArrayLength] < 3 {
		t.Errorf("OpArrayLength count = %d, want >= 3", parsed.opCounts[opArrayLength])
	}

	// Verify Block, NonWritable, DescriptorSet 1, ColMajor, MatrixStride, ArrayStride, and Packet offsets [0, 12, 16, 32].
	foundNonWritable := false
	foundSet1 := false
	foundColMajor := false
	foundMatrixStride16 := false
	foundPacketOffsets := false
	foundArrayStride48 := false

	for id, decs := range parsed.decorates {
		for _, in := range decs {
			switch in.operands[1] {
			case decorNonWritable:
				foundNonWritable = true
			case decorDescriptorSet:
				if in.operands[2] == 1 {
					foundSet1 = true
				}
			case decorArrayStride:
				if in.operands[2] == 48 {
					foundArrayStride48 = true
				}
			}
		}
		offs := parsed.memberOffsets(id)
		if len(offs) == 4 && offs[0] == 0 && offs[1] == 12 && offs[2] == 16 && offs[3] == 32 {
			foundPacketOffsets = true
		}
		for _, md := range parsed.memberDecs[id] {
			if md.operands[2] == decorColMajor {
				foundColMajor = true
			}
			if md.operands[2] == decorMatrixStride && md.operands[3] == 16 {
				foundMatrixStride16 = true
			}
		}
	}

	if !foundNonWritable {
		t.Error("missing NonWritable decoration for var<storage, read>")
	}
	if !foundSet1 {
		t.Error("missing DescriptorSet 1 decoration")
	}
	if !foundColMajor {
		t.Error("missing ColMajor decoration for matrix buffer member")
	}
	if !foundMatrixStride16 {
		t.Error("missing MatrixStride 16 decoration for mat3x3/mat4x3 buffer member")
	}
	if !foundPacketOffsets {
		t.Error("missing Packet struct offsets [0, 12, 16, 32]")
	}
	if !foundArrayStride48 {
		t.Error("missing ArrayStride 48 for array<Packet>")
	}
}

func TestComputeAtomicsAndWorkgroupBarriers(t *testing.T) {
	const src = `
struct Indirect {
	vertexCount: u32,
	instanceCount: atomic<u32>,
}

@group(0) @binding(0) var<storage, read_write> ua: array<atomic<u32>>;
@group(0) @binding(1) var<storage, read_write> ia: array<atomic<i32>>;
@group(0) @binding(2) var<storage, read_write> ind: Indirect;
@group(0) @binding(3) var<storage, read_write> ulog: array<u32>;
@group(0) @binding(4) var<storage, read_write> ilog: array<i32>;

var<workgroup> shared_arr: array<u32, 64>;
var<workgroup> shared_counter: atomic<u32>;

@compute @workgroup_size(64)
fn run(@builtin(local_invocation_index) lidx: u32) {
	shared_arr[lidx] = lidx;
	atomicAdd(&shared_counter, 1u);
	workgroupBarrier();
	storageBarrier();

	if (lidx == 0u) {
		atomicStore(&ua[0], 10u);
		ulog[0] = atomicLoad(&ua[0]);
		ulog[1] = atomicAdd(&ua[0], 5u);
		ulog[2] = atomicSub(&ua[0], 2u);
		ulog[3] = atomicMax(&ua[0], 100u);
		ulog[4] = atomicMin(&ua[0], 50u);
		ulog[5] = atomicAnd(&ua[0], 0x3Fu);
		ulog[6] = atomicOr(&ua[0], 0x80u);
		ulog[7] = atomicXor(&ua[0], 0x0Fu);
		ulog[8] = atomicExchange(&ua[0], 77u);
		let ucas = atomicCompareExchangeWeak(&ua[0], 77u, 99u);
		ulog[9] = ucas.old_value;
		ulog[10] = select(0u, 1u, ucas.exchanged);
		atomicCompareExchangeWeak(&ua[0], 1u, 2u);
		ulog[11] = atomicAdd(&ind.instanceCount, atomicLoad(&shared_counter) + shared_arr[63]);

		atomicStore(&ia[0], -10);
		ilog[0] = atomicLoad(&ia[0]);
		ilog[1] = atomicAdd(&ia[0], 5);
		ilog[2] = atomicSub(&ia[0], 3);
		ilog[3] = atomicMax(&ia[0], -2);
		ilog[4] = atomicMin(&ia[0], -20);
		ilog[5] = atomicAnd(&ia[0], 0x7FFF);
		ilog[6] = atomicOr(&ia[0], 4);
		ilog[7] = atomicXor(&ia[0], 1);
		ilog[8] = atomicExchange(&ia[0], -42);
		let icas = atomicCompareExchangeWeak(&ia[0], -42, 123);
		ilog[9] = icas.old_value;
		ilog[10] = select(0, 1, icas.exchanged);
	}
}
`
	_, parsed := compileWGSLCompute(t, src)
	wantOps := []uint16{
		opControlBarrier,
		opAtomicLoad,
		opAtomicStore,
		opAtomicIAdd,
		opAtomicISub,
		opAtomicUMax,
		opAtomicUMin,
		opAtomicSMax,
		opAtomicSMin,
		opAtomicAnd,
		opAtomicOr,
		opAtomicXor,
		opAtomicExchange,
		opAtomicCompareExchange,
	}
	for _, op := range wantOps {
		if parsed.opCounts[op] == 0 {
			t.Errorf("expected opcode %d to be emitted", op)
		}
	}
}

func TestComputeControlFlowSwitchLoopContinuingAndForeverReturn(t *testing.T) {
	const src = `
@group(0) @binding(0) var<storage, read> input: array<u32>;
@group(0) @binding(1) var<storage, read_write> output: array<u32>;

fn classify(x: u32) -> u32 {
	var res = 0u;
	switch (x % 4u) {
		case 0u: { res = 10u; }
		case 1u, 2u: {
			res = 20u;
			if (x > 5u) {
				break;
			}
			res = 25u;
		}
		default: { res = 30u; }
	}
	return res;
}

fn loop_with_continuing(n: u32) -> u32 {
	var acc = 0u;
	var i = 0u;
	loop {
		if (i >= n) {
			break;
		}
		if ((i & 1u) == 0u) {
			acc += i;
			continue;
		}
		acc += i * 2u;
		continuing {
			i += 1u;
			break if i > 100u;
		}
	}
	return acc;
}

fn find_first_above(x: u32) -> u32 {
	for (var i = x; ; i++) {
		if (i > 10u && (i % 2u) == 0u) {
			return i;
		}
	}
}

@compute @workgroup_size(16)
fn run(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= arrayLength(&input)) {
		return;
	}
	let v = input[i];
	var w = 0u;
	var k = 0u;
	while (k < 4u) {
		w += k;
		k += 1u;
	}
	output[i] = classify(v) + loop_with_continuing(v % 8u) + find_first_above(v) + w;
}
`
	_, parsed := compileWGSLCompute(t, src)
	if parsed.opCounts[opLoopMerge] == 0 {
		t.Error("expected OpLoopMerge")
	}
	if parsed.opCounts[opSelectionMerge] == 0 {
		t.Error("expected OpSelectionMerge")
	}
	if parsed.opCounts[opUnreachable] == 0 {
		t.Error("expected OpUnreachable after forever loop exiting only by return")
	}
}

func TestComputePointersPrivatesArrayReturnsAndMath(t *testing.T) {
	const src = `
struct Ray {
	origin: vec3<f32>,
	tmin: f32,
	dir: vec3<f32>,
	tmax: f32,
}

struct PathState {
	ray: Ray,
	weights: array<f32, 4>,
	bounces: u32,
}

@group(0) @binding(0) var<storage, read_write> out_rays: array<Ray>;
@group(0) @binding(1) var<storage, read_write> out_vals: array<f32>;

var<private> g_acc: f32 = 10.0;
var<private> g_other: f32 = 3.0;
var<private> g_arr: array<f32, 4> = array<f32, 4>(1.0, 2.0, 3.0, 4.0);

fn pair(x: f32) -> array<f32, 2> {
	return array<f32, 2>(x, x * 2.0);
}

fn nudge_vec3(v: ptr<function, vec3<f32>>, d: vec3<f32>) {
	*v = *v + d;
}

fn scale_array(a: ptr<function, array<f32, 4>>, k: f32) {
	for (var i = 0u; i < 4u; i = i + 1u) {
		a[i] = (*a)[i] * k + f32(i);
	}
}

fn step_ray(r: ptr<function, Ray>, dist: f32) {
	nudge_vec3(&r.origin, r.dir * dist);
	r.tmin += dist;
	r.tmax -= dist;
}

fn step_state(st: ptr<function, PathState>, dist: f32) -> f32 {
	step_ray(&st.ray, dist);
	scale_array(&(*st).weights, 2.0);
	st.bounces++;
	return st.weights[0] + st.weights[1] + st.weights[2] + st.weights[3];
}

fn bump_priv(p: ptr<private, f32>, scale: f32) -> f32 {
	*p = *p * scale + g_other;
	return *p;
}

fn add_mat_col(col: ptr<function, vec3<f32>>) {
	*col = *col + vec3<f32>(1.0, 2.0, 3.0);
}

@compute @workgroup_size(4)
fn main(@builtin(global_invocation_id) gid: vec3<u32>) {
	let id = gid.x;
	let fid = f32(id);
	var st = PathState(
		Ray(vec3<f32>(fid, 1.0, 2.0), 0.5, vec3<f32>(1.0, 2.0, -1.0), 10.0),
		array<f32, 4>(1.0, 2.0, 3.0, 4.0),
		0u,
	);
	let wsum = step_state(&st, 2.0);
	out_rays[id] = st.ray;

	var m = mat3x3<f32>(
		vec3<f32>(1.0, 0.0, 0.0),
		vec3<f32>(0.0, 1.0, 0.0),
		vec3<f32>(0.0, 0.0, 1.0),
	);
	add_mat_col(&m[1]);
	let det = determinant(m);
	let mt = transpose(m);
	let dynArr = pair(fid)[id % 2u];
	let bits = bitcast<f32>(bitcast<u32>(fid) ^ reverseBits(countOneBits(id)));
	let trig = sin(fid) + cos(fid) + sqrt(abs(fid) + 1.0) + clamp(fid, 0.0, 3.0) + smoothstep(0.0, 4.0, fid) + mix(0.0, 1.0, 0.5);
	let mf = modf(fid + 0.75);
	let fr = frexp(fid + 1.5);
	let packed = unpack4x8unorm(pack4x8unorm(vec4<f32>(0.25, 0.5, 0.75, 1.0)));
	let privRes = bump_priv(&g_acc, 2.0) + g_arr[id % 4u];
	out_vals[id] = wsum + det + mt[1].x + dynArr + bits + trig + mf.fract + fr.fract + packed.y + privRes;
}
`
	_, parsed := compileWGSLCompute(t, src)
	if parsed.opCounts[opExtInst] == 0 {
		t.Error("expected GLSL.std.450 OpExtInst calls")
	}
	if parsed.opCounts[opBitcast] == 0 {
		t.Error("expected OpBitcast")
	}
	if parsed.opCounts[opTranspose] == 0 {
		t.Error("expected OpTranspose")
	}
}

func TestComputeRayQueryFullPipeline(t *testing.T) {
	// Matches gpu/rayquery_test.go's rayQueryWGSL plus rayQueryTerminate.
	const src = `
enable wgpu_ray_query;

struct Ray {
	origin: vec4<f32>,
	dir: vec4<f32>,
	mask: u32,
	flags: u32,
	pad0: u32,
	pad1: u32,
}

struct Hit {
	kind: u32,
	t: f32,
	custom: u32,
	instance: u32,
	geometry: u32,
	primitive: u32,
	u: f32,
	v: f32,
	front: u32,
	pad: u32,
	wx: f32,
	wy: f32,
	wz: f32,
	ox: f32,
	oy: f32,
	oz: f32,
}

@group(0) @binding(0) var scene: acceleration_structure;
@group(0) @binding(1) var<storage, read> rays: array<Ray>;
@group(0) @binding(2) var<storage, read_write> hits: array<Hit>;

fn cast(q: ptr<function, ray_query>, r: Ray) -> RayIntersection {
	rayQueryInitialize(q, scene, RayDesc(r.flags, r.mask, 0.001, r.origin.w, r.origin.xyz, r.dir.xyz));
	while (rayQueryProceed(q)) {
		let c = rayQueryGetCandidateIntersection(q);
		if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE && (c.primitive_index & 1u) == 0u) {
			rayQueryConfirmIntersection(q);
			if (c.t < 0.05) {
				rayQueryTerminate(q);
			}
		}
	}
	return rayQueryGetCommittedIntersection(q);
}

@compute @workgroup_size(64)
fn trace(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= arrayLength(&rays)) {
		return;
	}
	let r = rays[i];
	var q: ray_query;
	let h = cast(&q, r);
	var o: Hit;
	o.kind = h.kind;
	if (h.kind != RAY_QUERY_INTERSECTION_NONE) {
		o.t = h.t;
		o.custom = h.instance_custom_data;
		o.instance = h.instance_index;
		o.geometry = h.geometry_index;
		o.primitive = h.primitive_index;
		o.u = h.barycentrics.x;
		o.v = h.barycentrics.y;
		o.front = select(0u, 1u, h.front_face);
		let p = r.origin.xyz + r.dir.xyz * h.t;
		let local = h.world_to_object * vec4<f32>(p, 1.0);
		let world = h.object_to_world * vec4<f32>(local, 1.0);
		o.wx = world.x;
		o.wy = world.y;
		o.wz = world.z;
		o.ox = local.x;
		o.oy = local.y;
		o.oz = local.z;
	}
	hits[i] = o;
}
`
	mod, parsed := compileWGSLCompute(t, src)
	if !mod.UsesRayQuery {
		t.Fatal("UsesRayQuery = false, want true")
	}
	if !parsed.caps[capRayQueryKHR] {
		t.Error("missing Capability RayQueryKHR")
	}
	if !parsed.exts["SPV_KHR_ray_query"] {
		t.Error("missing Extension SPV_KHR_ray_query")
	}
	wantOps := []uint16{
		opTypeAccelerationStructureKHR,
		opTypeRayQueryKHR,
		opRayQueryInitializeKHR,
		opRayQueryProceedKHR,
		opRayQueryConfirmIntersectionKHR,
		opRayQueryTerminateKHR,
		opRayQueryGetIntersectionTypeKHR,
		opRayQueryGetIntersectionTKHR,
		opRayQueryGetIntersectionInstanceCustomIndexKHR,
		opRayQueryGetIntersectionInstanceIdKHR,
		opRayQueryGetIntersectionInstanceSBTRecordOffsetKHR,
		opRayQueryGetIntersectionGeometryIndexKHR,
		opRayQueryGetIntersectionPrimitiveIndexKHR,
		opRayQueryGetIntersectionBarycentricsKHR,
		opRayQueryGetIntersectionFrontFaceKHR,
		opRayQueryGetIntersectionObjectToWorldKHR,
		opRayQueryGetIntersectionWorldToObjectKHR,
	}
	for _, op := range wantOps {
		if parsed.opCounts[op] == 0 {
			t.Errorf("missing SPV_KHR_ray_query opcode %d", op)
		}
	}
}

func TestComputeWavefrontPathTracerRayQuery(t *testing.T) {
	// Realistic wavefront path-tracing + ray-query compute kernel modeled on
	// nsgo-cycles: uniform camera/scene, TLAS ray queries with alpha-test and
	// shadow rays, workgroup queue compaction, PCG RNG via pointer, nested
	// structs, switch on material kind, and framebuffer accumulation.
	const src = `
enable wgpu_ray_query;

struct CameraParams {
	inv_proj: mat4x4<f32>,
	origin: vec3<f32>,
	width: u32,
	height: u32,
	sample_idx: u32,
	max_bounces: u32,
	pad0: u32,
}

struct Material {
	albedo: vec3<f32>,
	roughness: f32,
	emission: vec3<f32>,
	kind: u32,
}

struct PathState {
	origin: vec3<f32>,
	tmin: f32,
	dir: vec3<f32>,
	tmax: f32,
	throughput: vec3<f32>,
	rng: u32,
	radiance: vec3<f32>,
	pixel: u32,
}

@group(0) @binding(0) var scene: acceleration_structure;
@group(0) @binding(1) var<uniform> cam: CameraParams;
@group(0) @binding(2) var<storage, read> mats: array<Material>;
@group(0) @binding(3) var<storage, read_write> paths: array<PathState>;
@group(0) @binding(4) var<storage, read_write> queue_count: array<atomic<u32>>;
@group(0) @binding(5) var<storage, read_write> accum: array<vec4<f32>>;

var<workgroup> wg_active: atomic<u32>;
var<workgroup> wg_base: u32;

fn next_rand(state: ptr<function, u32>) -> f32 {
	let old = *state;
	*state = old * 747796405u + 2891336453u;
	let word = ((*state >> ((*state >> 28u) + 4u)) ^ *state) * 277803737u;
	let res = (word >> 22u) ^ word;
	return f32(res) / 4294967296.0;
}

fn trace_shadow(origin: vec3<f32>, dir: vec3<f32>, dist: f32) -> bool {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(
		RAY_FLAG_TERMINATE_ON_FIRST_HIT | RAY_FLAG_FORCE_OPAQUE,
		0xFFu, 0.001, dist, origin, dir,
	));
	rayQueryProceed(&q);
	let hit = rayQueryGetCommittedIntersection(&q);
	return hit.kind != RAY_QUERY_INTERSECTION_NONE;
}

fn shade_bounce(st: ptr<function, PathState>) -> bool {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(
		RAY_FLAG_NONE, 0xFFu, st.tmin, st.tmax, st.origin, st.dir,
	));
	while (rayQueryProceed(&q)) {
		let cand = rayQueryGetCandidateIntersection(&q);
		if (cand.kind == RAY_QUERY_INTERSECTION_TRIANGLE && next_rand(&st.rng) > 0.25) {
			rayQueryConfirmIntersection(&q);
		}
	}
	let hit = rayQueryGetCommittedIntersection(&q);
	if (hit.kind == RAY_QUERY_INTERSECTION_NONE) {
		let sky = mix(vec3<f32>(0.5, 0.7, 1.0), vec3<f32>(1.0), saturate(st.dir.y * 0.5 + 0.5));
		st.radiance = st.radiance + st.throughput * sky;
		return false;
	}
	let mat = mats[hit.instance_custom_data % arrayLength(&mats)];
	st.radiance = st.radiance + st.throughput * mat.emission;

	let hit_p = st.origin + st.dir * hit.t;
	let n_world = normalize(hit.object_to_world * vec4<f32>(0.0, 1.0, 0.0, 0.0));
	let sun_dir = normalize(vec3<f32>(0.4, 0.8, 0.3));
	if (!trace_shadow(hit_p + n_world * 0.001, sun_dir, 1000.0)) {
		let ndotl = max(dot(n_world, sun_dir), 0.0);
		st.radiance = st.radiance + st.throughput * mat.albedo * ndotl;
	}

	switch (mat.kind) {
		case 0u: {
			st.throughput = st.throughput * mat.albedo;
			st.dir = normalize(n_world + vec3<f32>(next_rand(&st.rng) - 0.5, next_rand(&st.rng) - 0.5, next_rand(&st.rng) - 0.5));
		}
		case 1u: {
			st.throughput = st.throughput * mat.albedo;
			st.dir = reflect(st.dir, n_world);
		}
		default: {
			st.throughput = st.throughput * mat.albedo * (1.0 - mat.roughness);
			st.dir = refract(st.dir, n_world, 0.66);
		}
	}
	st.origin = hit_p + n_world * 0.001;
	return any(st.throughput > vec3<f32>(0.01));
}

@compute @workgroup_size(64)
fn wavefront_shade(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(local_invocation_index) lidx: u32) {
	if (lidx == 0u) {
		atomicStore(&wg_active, 0u);
	}
	workgroupBarrier();

	let idx = gid.x;
	var keep = false;
	var st: PathState;
	if (idx < arrayLength(&paths)) {
		st = paths[idx];
		keep = shade_bounce(&st);
		if (!keep) {
			let prev = accum[st.pixel];
			accum[st.pixel] = vec4<f32>(prev.xyz + st.radiance, prev.w + 1.0);
		}
	}
	var local_slot = 0u;
	if (keep) {
		local_slot = atomicAdd(&wg_active, 1u);
	}
	workgroupBarrier();
	if (lidx == 0u) {
		let n = atomicLoad(&wg_active);
		if (n > 0u) {
			wg_base = atomicAdd(&queue_count[0], n);
		}
	}
	workgroupBarrier();
	if (keep) {
		paths[wg_base + local_slot] = st;
	}
}
`
	mod, parsed := compileWGSLCompute(t, src)
	if !mod.UsesRayQuery {
		t.Fatal("UsesRayQuery = false, want true")
	}
	if len(mod.Bindings) != 6 {
		t.Fatalf("len(Bindings) = %d, want 6", len(mod.Bindings))
	}
	if parsed.opCounts[opRayQueryInitializeKHR] < 2 {
		t.Errorf("expected >= 2 OpRayQueryInitializeKHR (primary + shadow), got %d", parsed.opCounts[opRayQueryInitializeKHR])
	}
}

func TestComputeStorageTexture(t *testing.T) {
	const src = `
@group(0) @binding(0) var outTex: texture_storage_2d<rgba8unorm, write>;

@compute @workgroup_size(4, 4, 1)
fn fill(@builtin(global_invocation_id) gid: vec3<u32>) {
	let dims = textureDimensions(outTex);
	if (gid.x < dims.x && gid.y < dims.y) {
		let r = f32(gid.x) / f32(dims.x);
		let g = f32(gid.y) / f32(dims.y);
		textureStore(outTex, vec2<i32>(i32(gid.x), i32(gid.y)), vec4<f32>(r, g, 0.5, 1.0));
	}
}
`
	_, parsed := compileWGSLCompute(t, src)
	if !parsed.caps[capImageQuery] {
		t.Error("missing Capability ImageQuery")
	}
	if parsed.opCounts[opImageWrite] == 0 {
		t.Error("missing OpImageWrite")
	}
	if parsed.opCounts[opImageQuerySize] == 0 {
		t.Error("missing OpImageQuerySize")
	}
}

func TestComputeMultiStageIgnoresFragmentOnlyHelpers(t *testing.T) {
	const src = `
@group(0) @binding(0) var<storage, read_write> out: array<f32>;

fn frag_only(x: f32) -> f32 {
	return dpdx(x);
}

fn shared_helper(x: f32) -> f32 {
	return x * 2.0;
}

@fragment
fn fs_main(@builtin(position) pos: vec4<f32>) -> @location(0) vec4<f32> {
	return vec4<f32>(frag_only(pos.x) + shared_helper(pos.y), 0.0, 0.0, 1.0);
}

@compute @workgroup_size(1)
fn cs_main(@builtin(global_invocation_id) gid: vec3<u32>) {
	out[gid.x] = shared_helper(f32(gid.x));
}
`
	compileWGSLCompute(t, src)
}

func TestComputePreciseMathNoContraction(t *testing.T) {
	const src = `
@group(0) @binding(0) var<storage, read> inBuf: array<f32>;
@group(0) @binding(1) var<storage, read_write> outBuf: array<f32>;

@compute @workgroup_size(1)
fn fma_check(@builtin(global_invocation_id) gid: vec3<u32>) {
	let a = inBuf[0];
	let b = inBuf[1];
	let c = inBuf[2];
	outBuf[gid.x] = a * b - c;
}
`
	prog, err := wgsl.CompilePipeline(src)
	if err != nil {
		t.Fatalf("wgsl.CompilePipeline: %v", err)
	}
	fastMod, err := CompileComputeWithOptions(prog.IR, CompileOptions{PreciseMath: false})
	if err != nil {
		t.Fatalf("CompileComputeWithOptions(fast): %v", err)
	}
	preciseMod, err := CompileComputeWithOptions(prog.IR, CompileOptions{PreciseMath: true})
	if err != nil {
		t.Fatalf("CompileComputeWithOptions(precise): %v", err)
	}
	fastParsed := validateSPIRV(t, fastMod.Words)
	preciseParsed := validateSPIRV(t, preciseMod.Words)

	countNoContraction := func(p *parsedSPIRV) int {
		n := 0
		for _, ins := range p.insts {
			if ins.op == opDecorate && len(ins.operands) >= 2 && ins.operands[1] == decorNoContraction {
				n++
			}
		}
		return n
	}
	if got := countNoContraction(fastParsed); got != 0 {
		t.Errorf("fast mode emitted %d NoContraction decorations, want 0", got)
	}
	if got := countNoContraction(preciseParsed); got < 2 {
		t.Errorf("precise mode emitted %d NoContraction decorations, want >= 2 (FMul and FSub)", got)
	}
}
