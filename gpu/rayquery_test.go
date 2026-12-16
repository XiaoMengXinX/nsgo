package gpu_test

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

// rayQueryWGSL casts one ray per invocation through a WGSL ray_query, confirming
// the candidates of non-opaque triangles with an even primitive index as an alpha
// test would, and writes what the committed intersection reports.
const rayQueryWGSL = `
enable wgpu_ray_query;

struct Ray {
	origin: vec4<f32>, // w: t_max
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

const (
	rayGridW  = 40
	rayGridH  = 48 // 24 rows * 2 directions = 48 rows, 40 * 48 = 1920 rays
	rayStride = 48
	hitStride = 64
)

// rayQueryFragmentWGSL traces one ray per pixel from a fragment shader across
// the same scene and ray buffer as rayQueryWGSL, writing both the full Hit
// record to a storage buffer and an RGBA8 color encoding hit/miss and custom id.
const rayQueryFragmentWGSL = `
enable wgpu_ray_query;

struct Ray {
	origin: vec4<f32>, // w: t_max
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
		}
	}
	return rayQueryGetCommittedIntersection(q);
}

@vertex
fn vs_full(@builtin(vertex_index) vid: u32) -> @builtin(position) vec4<f32> {
	var pos = array<vec2<f32>, 3>(
		vec2<f32>(-1.0, -1.0),
		vec2<f32>(3.0, -1.0),
		vec2<f32>(-1.0, 3.0),
	);
	return vec4<f32>(pos[vid], 0.0, 1.0);
}

@fragment
fn fs_trace(@builtin(position) pos: vec4<f32>) -> @location(0) vec4<f32> {
	let x = u32(pos.x);
	let y = u32(pos.y);
	let i = y * 40u + x;
	if (i >= arrayLength(&rays)) {
		return vec4<f32>(0.0, 0.0, 0.0, 1.0);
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
	if (h.kind == RAY_QUERY_INTERSECTION_NONE) {
		return vec4<f32>(0.0, 0.0, 0.0, 1.0);
	}
	return vec4<f32>(
		f32((h.instance_index + 1u) * 40u) / 255.0,
		f32(select(64u, 200u, h.front_face)) / 255.0,
		f32((h.instance_custom_data & 0xFFu)) / 255.0,
		1.0,
	);
}
`

// rayQueryVertexWGSL traces one ray per instanced pixel-covering triangle from
// the vertex shader, writes the full Hit record on vertex 0 of each instance,
// and forwards the hit result through a flat varying to color the pixel.
const rayQueryVertexWGSL = `
enable wgpu_ray_query;

struct Ray {
	origin: vec4<f32>, // w: t_max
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

struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) @interpolate(flat) color: vec4<f32>,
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
		}
	}
	return rayQueryGetCommittedIntersection(q);
}

@vertex
fn vs_trace(@builtin(vertex_index) vid: u32, @builtin(instance_index) inst: u32) -> VSOut {
	var out: VSOut;
	let px = f32(inst % 40u);
	let py = f32(inst / 40u);
	// Cover pixel (px, py) with a single triangle in NDC (y=0 at top, +y down in pixel coords -> +1..-1 in NDC).
	let x0 = (px / 40.0) * 2.0 - 1.0;
	let x1 = ((px + 1.0) / 40.0) * 2.0 - 1.0;
	let y0 = 1.0 - (py / 48.0) * 2.0;
	let y1 = 1.0 - ((py + 1.0) / 48.0) * 2.0;
	// Keep the triangle strictly inside the 1x1 pixel cell so adjacent instances do not overlap.
	let cx = (x0 + x1) * 0.5;
	let cy = (y0 + y1) * 0.5;
	let hx = (x1 - x0) * 0.45;
	let hy = (y0 - y1) * 0.45;
	var tri = array<vec2<f32>, 3>(
		vec2<f32>(cx - hx, cy - hy),
		vec2<f32>(cx + hx, cy - hy),
		vec2<f32>(cx, cy + hy),
	);
	out.pos = vec4<f32>(tri[vid], 0.0, 1.0);

	let r = rays[inst];
	var q: ray_query;
	let h = cast(&q, r);
	if (vid == 0u) {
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
		hits[inst] = o;
	}
	if (h.kind == RAY_QUERY_INTERSECTION_NONE) {
		out.color = vec4<f32>(0.0, 0.0, 0.0, 1.0);
	} else {
		out.color = vec4<f32>(
			f32((h.instance_index + 1u) * 40u) / 255.0,
			f32(select(64u, 200u, h.front_face)) / 255.0,
			f32((h.instance_custom_data & 0xFFu)) / 255.0,
			1.0,
		);
	}
	return out;
}

@fragment
fn fs_color(in: VSOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

type queryHit struct {
	kind, custom, instance, geometry, primitive, front uint32
	t, u, v                                            float32
	world, local                                       [3]float32
}

// rayScene is a small scene of three meshes in four instances on one device.
type rayScene struct {
	ct          computeTarget
	quadVerts   *gpu.Buffer
	quad, mixed *gpu.BLAS
	tlas        *gpu.TLAS
	instances   []gpu.TLASInstance
	rays, hits  *gpu.Buffer
	pipe        *gpu.ComputePipeline
	group       *gpu.BindGroup
	count       int
}

// translate returns a 3x4 affine transform that scales by s, rotates by angle about z and then moves to (x, y, z).
func translate(s, angle, x, y, z float32) [3][4]float32 {
	c, sn := float32(math.Cos(float64(angle))), float32(math.Sin(float64(angle)))
	return [3][4]float32{
		{s * c, -s * sn, 0, x},
		{s * sn, s * c, 0, y},
		{0, 0, s, z},
	}
}

func newRayScene(t testing.TB, ct computeTarget, rays []float32, raysU []uint32) *rayScene {
	t.Helper()
	dev := ct.dev
	if !dev.SupportsRayQuery() {
		t.Skipf("%s does not support ray queries", ct.name)
	}
	sc := &rayScene{ct: ct}
	var err error
	// A unit quad of two indexed triangles in the z = 0 plane.
	sc.quadVerts, err = dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex | gpu.UsageCopyDst, Data: packFloat32s(
		-1, -1, 0, 1, -1, 0, 1, 1, 0, -1, 1, 0,
	)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	quadIdx, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageIndex, Data: packUint16s(0, 1, 2, 0, 2, 3)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	sc.quad, err = dev.CreateBLAS(nil, gpu.BLASDesc{Label: "quad", Flags: gpu.AccelBuildAllowUpdate, Geometries: []gpu.BLASTriangleGeometry{{
		VertexBuffer: sc.quadVerts, VertexCount: 4, IndexBuffer: quadIdx, IndexCount: 6, IndexFormat: gpu.IndexUint16, Flags: gpu.AccelGeometryOpaque,
	}}})
	if err != nil {
		t.Fatalf("CreateBLAS quad: %v", err)
	}
	// Two non-opaque triangles side by side at z = 0 (float4 positions), in front of one opaque triangle at z = 1 (float3 positions in a 24-byte stride, indexed by u32).
	alpha, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: packFloat32s(
		-1, -1, 0, 1, 0, -1, 0, 1, -1, 1, 0, 1,
		0, -1, 0, 1, 1, -1, 0, 1, 1, 1, 0, 1,
	)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	back, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: packFloat32s(
		9, 9, 9, 9, 9, 9,
		-1.5, -1.5, 1, 0, 0, 0,
		1.5, -1.5, 1, 0, 0, 0,
		0, 1.5, 1, 0, 0, 0,
	)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	backIdx, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageIndex, Data: packUint32s(1, 2, 3)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	sc.mixed, err = dev.CreateBLAS(nil, gpu.BLASDesc{Label: "mixed", Geometries: []gpu.BLASTriangleGeometry{
		{VertexBuffer: alpha, VertexCount: 6, VertexFormat: gpu.VertexFloat32x4},
		{VertexBuffer: back, VertexStride: 24, VertexCount: 4, IndexBuffer: backIdx, IndexCount: 3, IndexFormat: gpu.IndexUint32, Flags: gpu.AccelGeometryOpaque},
	}})
	if err != nil {
		t.Fatalf("CreateBLAS mixed: %v", err)
	}
	sc.instances = []gpu.TLASInstance{
		{BLAS: sc.quad, Transform: translate(1, 0, 0, 0, 5), CustomIndex: 7, Mask: 0x01},
		{BLAS: sc.quad, Transform: translate(0.5, math.Pi/2, 3, 0, 6), CustomIndex: 11, Mask: 0x02, Flags: gpu.AccelInstanceTriangleCullDisable},
		{BLAS: sc.mixed, Transform: translate(1, 0, -3, 0, 4), CustomIndex: 0xABCDEF, Mask: 0x04},
		{BLAS: sc.quad, Transform: translate(1.5, 0.3, 0, 3, 8), CustomIndex: 3, Mask: 0x01, Flags: gpu.AccelInstanceTriangleFrontFaceCCW},
		// Mirrored in x: a transform of negative determinant, which leaves facing as the object space has it.
		{BLAS: sc.quad, Transform: [3][4]float32{{-0.7, 0, 0, 3}, {0, 0.7, 0, 3.2}, {0, 0, 0.7, 7}}, CustomIndex: 5, Mask: 0x02},
	}
	sc.tlas, err = dev.CreateTLAS(nil, gpu.TLASDesc{Label: "scene", Flags: gpu.AccelBuildAllowUpdate, MaxInstances: uint32(len(sc.instances))})
	if err != nil {
		t.Fatalf("CreateTLAS: %v", err)
	}
	enc := dev.BeginEncoder()
	for _, b := range []*gpu.BLAS{sc.quad, sc.mixed} {
		if err := enc.BuildBLAS(b); err != nil {
			t.Fatalf("BuildBLAS: %v", err)
		}
	}
	if err := enc.BuildTLAS(sc.tlas, sc.instances); err != nil {
		t.Fatalf("BuildTLAS: %v", err)
	}
	ct.submit(t, enc)

	sc.count = len(raysU) / 2
	data := make([]byte, sc.count*rayStride)
	for i := range sc.count {
		for k := range 8 {
			binary.LittleEndian.PutUint32(data[i*rayStride+k*4:], math.Float32bits(rays[i*8+k]))
		}
		binary.LittleEndian.PutUint32(data[i*rayStride+32:], raysU[i*2])
		binary.LittleEndian.PutUint32(data[i*rayStride+36:], raysU[i*2+1])
	}
	sc.rays, err = dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageStorage, Data: data})
	if err != nil {
		t.Fatalf("CreateBuffer rays: %v", err)
	}
	sc.hits, err = dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageStorage | gpu.UsageCopySrc, Size: uint64(sc.count * hitStride)})
	if err != nil {
		t.Fatalf("CreateBuffer hits: %v", err)
	}
	layout, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingAccelerationStructure},
		{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingTypeReadOnlyStorageBuffer},
		{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingTypeStorageBuffer},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayout: %v", err)
	}
	sc.group, err = dev.CreateBindGroup(nil, layout, []gpu.BindGroupEntry{{Binding: 0, TLAS: sc.tlas}, {Binding: 1, Buffer: sc.rays}, {Binding: 2, Buffer: sc.hits}})
	if err != nil {
		t.Fatalf("CreateBindGroup: %v", err)
	}
	sc.pipe, err = dev.CreateComputePipeline(nil, gpu.ComputePipelineDesc{
		Compute: gpu.ShaderStage{Module: gpu.MustCompileWGSL(rayQueryWGSL), EntryPoint: "trace"},
		Layouts: []*gpu.BindGroupLayout{layout},
	})
	if err != nil {
		t.Fatalf("CreateComputePipeline: %v", err)
	}
	return sc
}

func decodeQueryHits(raw []byte, count int) []queryHit {
	out := make([]queryHit, count)
	for i := range out {
		w := func(k int) uint32 { return binary.LittleEndian.Uint32(raw[i*hitStride+k*4:]) }
		f := func(k int) float32 { return math.Float32frombits(w(k)) }
		out[i] = queryHit{
			kind: w(0), t: f(1), custom: w(2), instance: w(3), geometry: w(4), primitive: w(5), u: f(6), v: f(7), front: w(8),
			world: [3]float32{f(10), f(11), f(12)}, local: [3]float32{f(13), f(14), f(15)},
		}
	}
	return out
}

func (sc *rayScene) trace(t testing.TB) []queryHit {
	t.Helper()
	enc := sc.ct.dev.BeginEncoder()
	pass := enc.BeginComputePass()
	pass.SetPipeline(sc.pipe)
	pass.SetBindGroup(0, sc.group)
	pass.Dispatch(uint32((sc.count+63)/64), 1, 1)
	pass.End()
	sc.ct.submit(t, enc)
	return decodeQueryHits(sc.ct.readBytes(t, sc.hits, 0, uint64(sc.count*hitStride)), sc.count)
}

func (sc *rayScene) refit(t testing.TB) {
	t.Helper()
	moved := packFloat32s(-1.2, -0.8, 0.3, 0.9, -1.1, 0, 1.1, 1.2, -0.2, -0.8, 0.9, 0.1)
	sc.ct.dev.WriteBuffer(sc.quadVerts, 0, moved)
	insts := append([]gpu.TLASInstance(nil), sc.instances...)
	insts[0].Transform = translate(1.2, 0.2, 0.3, -0.2, 5.5)
	insts[2].Transform = translate(0.8, -0.4, -2.6, 0.3, 4.2)
	enc := sc.ct.dev.BeginEncoder()
	if err := enc.RefitBLAS(sc.quad); err != nil {
		t.Fatalf("RefitBLAS: %v", err)
	}
	if err := enc.RefitTLAS(sc.tlas, insts); err != nil {
		t.Fatalf("RefitTLAS: %v", err)
	}
	sc.ct.submit(t, enc)
}

// testRays returns a grid of rays toward +z and back toward -z across the scene, with each grid point's mask and flags varied.
func testRays() ([]float32, []uint32) {
	masks := []uint32{0xFF, 0x01, 0x06, 0x04}
	flags := []uint32{0, 0x10, 0x20, 0x01, 0x02 | 0x80, 0x40, 0x04, 0x100}
	var rays []float32
	var ints []uint32
	i := 0
	for y := range 24 {
		for x := range 40 {
			// Positions off the quads' diagonals and edges, so each backend's watertight test picks the same triangle.
			px := -4.6 + float32(x)*0.237 + 0.0131
			py := -1.7 + float32(y)*0.29 + 0.0077
			for dir := range 2 {
				oz, dz := float32(-1), float32(1)
				if dir == 1 {
					oz, dz = 12, -1
				}
				dx := 0.02 * float32(i%5-2)
				rays = append(rays, px, py, oz, 100, dx, 0.01*float32(i%3-1), dz, 0)
				ints = append(ints, masks[i%len(masks)], flags[(i/len(masks))%len(flags)])
				i++
			}
		}
	}
	return rays, ints
}

func TestRayQueryMatchesSoftware(t *testing.T) {
	rays, ints := testRays()
	soft := newRayScene(t, softwareTarget(t, 1, 1), rays, ints)
	want := soft.trace(t)
	checkRaySceneHits(t, want, ints)

	ct, ok := hardwareTarget(t, 1, 1)
	if !ok || !ct.dev.SupportsRayQuery() {
		t.Skip("no hardware GPU that runs ray queries")
	}
	hw := newRayScene(t, ct, rays, ints)
	compareRayHits(t, ct.name, hw.trace(t), want, ints)

	// Move the quad's vertices and the instances, refit both levels, and trace again.
	moved := packFloat32s(-1.2, -0.8, 0.3, 0.9, -1.1, 0, 1.1, 1.2, -0.2, -0.8, 0.9, 0.1)
	for _, sc := range []*rayScene{soft, hw} {
		sc.ct.dev.WriteBuffer(sc.quadVerts, 0, moved)
		insts := append([]gpu.TLASInstance(nil), sc.instances...)
		insts[0].Transform = translate(1.2, 0.2, 0.3, -0.2, 5.5)
		insts[2].Transform = translate(0.8, -0.4, -2.6, 0.3, 4.2)
		enc := sc.ct.dev.BeginEncoder()
		if err := enc.RefitBLAS(sc.quad); err != nil {
			t.Fatalf("RefitBLAS: %v", err)
		}
		if err := enc.RefitTLAS(sc.tlas, insts); err != nil {
			t.Fatalf("RefitTLAS: %v", err)
		}
		sc.ct.submit(t, enc)
	}
	refit := soft.trace(t)
	changed := 0
	for i := range refit {
		if refit[i].kind != want[i].kind || math.Abs(float64(refit[i].t-want[i].t)) > 1e-3 {
			changed++
		}
	}
	if changed == 0 {
		t.Fatal("refitting changed no hit on the software device")
	}
	compareRayHits(t, ct.name+" after refit", hw.trace(t), refit, ints)

	// Swap an instance's BLAS while keeping the same unique BLAS set and instance count:
	// Metal must rebuild rather than refit in place with a changed accelerationStructureIndex.
	for _, sc := range []*rayScene{soft, hw} {
		swapped := append([]gpu.TLASInstance(nil), sc.instances...)
		swapped[1].BLAS = sc.mixed
		enc := sc.ct.dev.BeginEncoder()
		if err := enc.RefitTLAS(sc.tlas, swapped); err != nil {
			t.Fatalf("RefitTLAS(swapped BLAS): %v", err)
		}
		sc.ct.submit(t, enc)
	}
	compareRayHits(t, ct.name+" after BLAS swap", hw.trace(t), soft.trace(t), ints)
}

// checkRaySceneHits holds the software device to hits worked out by hand.
func checkRaySceneHits(t *testing.T, hits []queryHit, ints []uint32) {
	t.Helper()
	counts := map[uint32]int{}
	for _, h := range hits {
		if h.kind == 1 {
			counts[h.custom]++
		}
	}
	for _, custom := range []uint32{7, 11, 0xABCDEF, 3, 5} {
		if counts[custom] == 0 {
			t.Errorf("no ray hit the instance of custom index %#x; hits per instance: %v", custom, counts)
		}
	}
	// The first ray of the grid's middle row toward +z at x near 0: find one that hits the quad at z = 5 head on.
	found := false
	for i, h := range hits {
		if h.kind == 1 && h.custom == 7 && ints[i*2+1] == 0 {
			found = true
			if h.instance != 0 || h.geometry != 0 || h.primitive > 1 {
				t.Errorf("hit %d on the first quad = %+v", i, h)
			}
			if math.Abs(float64(h.local[2])) > 1e-4 {
				t.Errorf("hit %d lies at z %v in the quad's space, want 0", i, h.local[2])
			}
		}
	}
	if !found {
		t.Error("no unflagged ray hit the first quad")
	}
}

func compareRayHits(t *testing.T, name string, got, want []queryHit, ints []uint32) {
	t.Helper()
	near := func(a, b, tol float32) bool {
		return math.Abs(float64(a-b)) <= float64(tol)*max(1, math.Abs(float64(b)))
	}
	bad := 0
	for i := range want {
		g, w := got[i], want[i]
		ok := g.kind == w.kind
		// A ray that accepts any hit may end on any triangle it crosses.
		if ok && w.kind != 0 && ints[i*2+1]&0x04 == 0 {
			ok = g.custom == w.custom && g.instance == w.instance && g.geometry == w.geometry && g.primitive == w.primitive &&
				g.front == w.front && near(g.t, w.t, 1e-4) && near(g.u, w.u, 1e-4) && near(g.v, w.v, 1e-4)
			for k := range 3 {
				ok = ok && near(g.world[k], w.world[k], 1e-4) && near(g.local[k], w.local[k], 1e-4)
			}
		}
		if !ok {
			if bad < 10 {
				t.Errorf("%s ray %d (mask %#x, flags %#x): got %+v, want %+v", name, i, ints[i*2], ints[i*2+1], g, w)
			}
			bad++
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d of %d rays differ from the software device", name, bad, len(want))
	}
}

func TestRayQueryHardwareFlag(t *testing.T) {
	ct, ok := hardwareTarget(t, 1, 1)
	if !ok {
		t.Skip("no hardware GPU that runs compute")
	}
	caps := ct.dev.Capabilities()
	t.Logf("host GPU %q (%s): RayQuery=%v RayQueryHardware=%v", caps.Adapter.Description, caps.Adapter.API, caps.Features.RayQuery, caps.Features.RayQueryHardware)
	if caps.Features.RayQuery != ct.dev.SupportsRayQuery() {
		t.Fatalf("Features.RayQuery (%v) != SupportsRayQuery() (%v)", caps.Features.RayQuery, ct.dev.SupportsRayQuery())
	}
	if caps.Features.RayQueryHardware != ct.dev.SupportsHardwareRayQuery() {
		t.Fatalf("Features.RayQueryHardware (%v) != SupportsHardwareRayQuery() (%v)", caps.Features.RayQueryHardware, ct.dev.SupportsHardwareRayQuery())
	}
	if caps.Features.RayQueryHardware && !caps.Features.RayQuery {
		t.Fatal("Features.RayQueryHardware is true while Features.RayQuery is false")
	}
}

func TestRayQueryUnsupportedDevice(t *testing.T) {
	ct, ok := hardwareTarget(t, 1, 1)
	if !ok {
		t.Skip("no hardware GPU that runs compute")
	}
	if ct.dev.SupportsRayQuery() {
		t.Skip("the hardware GPU runs ray queries")
	}
	if ct.dev.Capabilities().Features.RayQuery {
		t.Fatal("Features.RayQuery is true where SupportsRayQuery is false")
	}
	if ct.dev.SupportsHardwareRayQuery() || ct.dev.Capabilities().Features.RayQueryHardware {
		t.Fatal("RayQueryHardware is true where SupportsRayQuery is false")
	}
	_, err := ct.dev.CreateTLAS(nil, gpu.TLASDesc{MaxInstances: 1})
	if !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("CreateTLAS error = %v, want ErrUnsupported", err)
	}
	_, err = ct.dev.CreateComputePipeline(nil, gpu.ComputePipelineDesc{Compute: gpu.ShaderStage{Module: gpu.MustCompileWGSL(rayQueryWGSL), EntryPoint: "trace"}})
	if !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("CreateComputePipeline error = %v, want ErrUnsupported", err)
	}
	fragMod := gpu.MustCompileWGSL(rayQueryFragmentWGSL)
	_, err = ct.dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:   gpu.ShaderStage{Module: fragMod, EntryPoint: "vs_full"},
		Fragment: gpu.ShaderStage{Module: fragMod, EntryPoint: "fs_trace"},
		Targets:  []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
	})
	if !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("CreatePipeline(fragment ray_query) error = %v, want ErrUnsupported", err)
	}
}

func TestRayQueryRenderStageUnsupportedDevice(t *testing.T) {
	noRT := gpu.NewSoftwareRendererWithFeatures(8, 8, gpu.FormatUndefined, gpu.Features{Compute: true, StorageBuffers: true})
	t.Cleanup(noRT.Close)
	dev := noRT.Device()

	mod := gpu.MustCompileWGSL(`enable wgpu_ray_query;
@group(0) @binding(0) var scene: acceleration_structure;

@vertex fn vs_plain() -> @builtin(position) vec4<f32> {
	return vec4<f32>(0.0, 0.0, 0.0, 1.0);
}

@vertex fn vs_ray() -> @builtin(position) vec4<f32> {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(RAY_FLAG_NONE, 0xFFu, 0.0, 10.0, vec3<f32>(0.0), vec3<f32>(0.0, 0.0, 1.0)));
	rayQueryProceed(&q);
	return vec4<f32>(0.0, 0.0, 0.0, 1.0);
}

@fragment fn fs_plain() -> @location(0) vec4<f32> {
	return vec4<f32>(1.0);
}

@fragment fn fs_ray() -> @location(0) vec4<f32> {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(RAY_FLAG_NONE, 0xFFu, 0.0, 10.0, vec3<f32>(0.0), vec3<f32>(0.0, 0.0, 1.0)));
	rayQueryProceed(&q);
	return vec4<f32>(1.0);
}
`)
	if _, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_plain"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_ray"},
		Targets:  []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
	}); !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("CreatePipeline(fragment ray_query without RayQuery) error = %v, want ErrUnsupported", err)
	}
	if _, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_ray"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_plain"},
		Targets:  []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
	}); !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("CreatePipeline(vertex ray_query without RayQuery) error = %v, want ErrUnsupported", err)
	}
}

func runRenderRayQuery(t *testing.T, sc *rayScene, stage gpu.ShaderStageFlags, src, vsEntry, fsEntry string, draw func(*gpu.RenderPass)) ([]queryHit, []byte) {
	t.Helper()
	dev := sc.ct.dev
	hitsBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageStorage | gpu.UsageCopySrc, Size: uint64(sc.count * hitStride)})
	if err != nil {
		t.Fatalf("CreateBuffer hits: %v", err)
	}
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width:  rayGridW,
		Height: rayGridH,
		Format: gpu.FormatRGBA8Unorm,
		Usage:  gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture: %v", err)
	}
	layout, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: stage, Type: gpu.BindingAccelerationStructure},
		{Binding: 1, Visibility: stage, Type: gpu.BindingTypeReadOnlyStorageBuffer},
		{Binding: 2, Visibility: stage, Type: gpu.BindingTypeStorageBuffer},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayout: %v", err)
	}
	group, err := dev.CreateBindGroup(nil, layout, []gpu.BindGroupEntry{
		{Binding: 0, TLAS: sc.tlas},
		{Binding: 1, Buffer: sc.rays},
		{Binding: 2, Buffer: hitsBuf},
	})
	if err != nil {
		t.Fatalf("CreateBindGroup: %v", err)
	}
	mod := gpu.MustCompileWGSL(src)
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: vsEntry},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: fsEntry},
		Layouts:  []*gpu.BindGroupLayout{layout},
		Targets:  []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: tex,
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, group)
	draw(pass)
	pass.End()
	sc.ct.submit(t, enc)
	hits := decodeQueryHits(sc.ct.readBytes(t, hitsBuf, 0, uint64(sc.count*hitStride)), sc.count)
	pixels := sc.ct.readTexture(t, tex, gpu.TextureRegion{Width: rayGridW, Height: rayGridH})
	return hits, pixels
}

func compareRayPixels(t *testing.T, name string, got, want []byte, ints []uint32) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: pixel buffer length = %d, want %d", name, len(got), len(want))
	}
	bad := 0
	for i := range len(want) / 4 {
		// Rays with TerminateOnFirstHit may hit different triangles across backends.
		if ints[i*2+1]&0x04 != 0 {
			continue
		}
		g := got[i*4 : i*4+4]
		w := want[i*4 : i*4+4]
		if g[0] != w[0] || g[1] != w[1] || g[2] != w[2] || g[3] != w[3] {
			if bad < 10 {
				t.Errorf("%s pixel %d: got RGBA(%d,%d,%d,%d), want (%d,%d,%d,%d)", name, i, g[0], g[1], g[2], g[3], w[0], w[1], w[2], w[3])
			}
			bad++
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d of %d pixels differ", name, bad, len(want)/4)
	}
}

func TestRayQueryFragmentMatchesCompute(t *testing.T) {
	rays, ints := testRays()
	soft := newRayScene(t, softwareTarget(t, rayGridW, rayGridH), rays, ints)
	wantCompute := soft.trace(t)

	drawFull := func(pass *gpu.RenderPass) { pass.Draw(3, 0) }
	softHits, softPixels := runRenderRayQuery(t, soft, gpu.StageFragment, rayQueryFragmentWGSL, "vs_full", "fs_trace", drawFull)
	compareRayHits(t, "software fragment vs compute", softHits, wantCompute, ints)

	var hw *rayScene
	if ct, ok := hardwareTarget(t, rayGridW, rayGridH); ok && ct.dev.SupportsRayQuery() {
		hw = newRayScene(t, ct, rays, ints)
		hwHits, hwPixels := runRenderRayQuery(t, hw, gpu.StageFragment, rayQueryFragmentWGSL, "vs_full", "fs_trace", drawFull)
		compareRayHits(t, ct.name+" fragment vs compute", hwHits, wantCompute, ints)
		compareRayPixels(t, ct.name+" fragment pixels vs software", hwPixels, softPixels, ints)
	}

	// Refit BLAS and TLAS and verify fragment ray queries see the updated geometry.
	soft.refit(t)
	wantRefit := soft.trace(t)
	softRefitHits, softRefitPixels := runRenderRayQuery(t, soft, gpu.StageFragment, rayQueryFragmentWGSL, "vs_full", "fs_trace", drawFull)
	compareRayHits(t, "software fragment after refit", softRefitHits, wantRefit, ints)
	if hw != nil {
		hw.refit(t)
		hwRefitHits, hwRefitPixels := runRenderRayQuery(t, hw, gpu.StageFragment, rayQueryFragmentWGSL, "vs_full", "fs_trace", drawFull)
		compareRayHits(t, hw.ct.name+" fragment after refit", hwRefitHits, wantRefit, ints)
		compareRayPixels(t, hw.ct.name+" fragment pixels after refit", hwRefitPixels, softRefitPixels, ints)
	}
}

func TestRayQueryVertexMatchesCompute(t *testing.T) {
	rays, ints := testRays()
	soft := newRayScene(t, softwareTarget(t, rayGridW, rayGridH), rays, ints)
	wantCompute := soft.trace(t)

	drawInst := func(pass *gpu.RenderPass) { pass.DrawInstanced(3, uint32(soft.count), 0, 0) }
	softHits, softPixels := runRenderRayQuery(t, soft, gpu.StageVertex, rayQueryVertexWGSL, "vs_trace", "fs_color", drawInst)
	compareRayHits(t, "software vertex vs compute", softHits, wantCompute, ints)

	if ct, ok := hardwareTarget(t, rayGridW, rayGridH); ok && ct.dev.SupportsRayQuery() {
		hw := newRayScene(t, ct, rays, ints)
		hwHits, hwPixels := runRenderRayQuery(t, hw, gpu.StageVertex, rayQueryVertexWGSL, "vs_trace", "fs_color", drawInst)
		compareRayHits(t, ct.name+" vertex vs compute", hwHits, wantCompute, ints)
		compareRayPixels(t, ct.name+" vertex pixels vs software", hwPixels, softPixels, ints)
	}
}

// TestRayQuerySeparateRenderModulesAndParallelRaster tests a pure read-only
// hybrid pipeline split across separate vertex and fragment ShaderModules where
// both stages trace the same acceleration structure at different Metal buffer
// slots (and without read_write storage buffers, exercising parallel software
// vertex and fragment rasterization workers).
func TestRayQuerySeparateRenderModulesAndParallelRaster(t *testing.T) {
	const (
		w, h  = 128, 128
		vsSrc = `
enable wgpu_ray_query;

struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) @interpolate(flat) vhit: f32,
}

@group(0) @binding(0) var scene: acceleration_structure;

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> VSOut {
	var pos = array<vec2<f32>, 3>(
		vec2<f32>(-1.0, -1.0),
		vec2<f32>(3.0, -1.0),
		vec2<f32>(-1.0, 3.0),
	);
	var q: ray_query;
	// Shoot straight at the center quad at z = 5.
	rayQueryInitialize(&q, scene, RayDesc(RAY_FLAG_NONE, 0xFFu, 0.001, 100.0, vec3<f32>(0.1, 0.1, -1.0), vec3<f32>(0.0, 0.0, 1.0)));
	while (rayQueryProceed(&q)) {}
	let h = rayQueryGetCommittedIntersection(&q);
	var out: VSOut;
	out.pos = vec4<f32>(pos[vid], 0.0, 1.0);
	out.vhit = select(0.0, 1.0, h.kind == RAY_QUERY_INTERSECTION_TRIANGLE && h.instance_custom_data == 7u);
	return out;
}
`
		fsSrc = `
enable wgpu_ray_query;

struct Params {
	z_origin: f32,
	pad0: f32,
	pad1: f32,
	pad2: f32,
}

@group(0) @binding(1) var<uniform> params: Params;
@group(0) @binding(0) var scene: acceleration_structure;

@fragment
fn fs_main(@builtin(position) pos: vec4<f32>, @location(0) @interpolate(flat) vhit: f32) -> @location(0) vec4<f32> {
	let x = (pos.x / 128.0) * 6.0 - 3.0;
	let y = (pos.y / 128.0) * 4.0 - 2.0;
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(RAY_FLAG_NONE, 0xFFu, 0.001, 100.0, vec3<f32>(x, y, params.z_origin), vec3<f32>(0.0, 0.0, 1.0)));
	while (rayQueryProceed(&q)) {
		let c = rayQueryGetCandidateIntersection(&q);
		if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE && (c.primitive_index & 1u) == 0u) {
			rayQueryConfirmIntersection(&q);
		}
	}
	let h = rayQueryGetCommittedIntersection(&q);
	let fhit = select(0.0, 1.0, h.kind == RAY_QUERY_INTERSECTION_TRIANGLE);
	return vec4<f32>(vhit, fhit, 0.0, 1.0);
}
`
	)
	rays, ints := testRays()
	run := func(ct computeTarget) []byte {
		sc := newRayScene(t, ct, rays, ints)
		dev := ct.dev
		ub, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform, Data: packFloat32s(-1, 0, 0, 0)})
		if err != nil {
			t.Fatalf("CreateBuffer uniform: %v", err)
		}
		tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Width: w, Height: h, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureRenderAttachment | gpu.TextureCopySrc,
		})
		if err != nil {
			t.Fatalf("CreateTexture: %v", err)
		}
		layout, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingAccelerationStructure},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		})
		if err != nil {
			t.Fatalf("CreateBindGroupLayout: %v", err)
		}
		group, err := dev.CreateBindGroup(nil, layout, []gpu.BindGroupEntry{
			{Binding: 0, TLAS: sc.tlas},
			{Binding: 1, Buffer: ub},
		})
		if err != nil {
			t.Fatalf("CreateBindGroup: %v", err)
		}
		pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
			Vertex:   gpu.ShaderStage{Module: gpu.MustCompileWGSL(vsSrc), EntryPoint: "vs_main"},
			Fragment: gpu.ShaderStage{Module: gpu.MustCompileWGSL(fsSrc), EntryPoint: "fs_main"},
			Layouts:  []*gpu.BindGroupLayout{layout},
			Targets:  []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
		})
		if err != nil {
			t.Fatalf("CreatePipeline: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: tex, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, group)
		pass.Draw(3, 0)
		pass.End()
		ct.submit(t, enc)
		return ct.readTexture(t, tex, gpu.TextureRegion{Width: w, Height: h})
	}

	softPx := run(softwareTarget(t, w, h))
	hits := 0
	for i := range w * h {
		if softPx[i*4] != 255 {
			t.Fatalf("software pixel %d red (vertex ray hit) = %d, want 255", i, softPx[i*4])
		}
		if softPx[i*4+1] == 255 {
			hits++
		}
	}
	if hits == 0 || hits == w*h {
		t.Fatalf("software fragment hit count = %d of %d, want both hits and misses", hits, w*h)
	}

	if ct, ok := hardwareTarget(t, w, h); ok && ct.dev.SupportsRayQuery() {
		hwPx := run(ct)
		diffs := 0
		for i := range w * h {
			if hwPx[i*4] != softPx[i*4] || hwPx[i*4+1] != softPx[i*4+1] {
				diffs++
			}
		}
		// Allow a handful of exact triangle-edge pixels to differ due to float rounding.
		if diffs > 16 {
			t.Fatalf("%s separate-module hybrid render differs from software at %d of %d pixels", ct.name, diffs, w*h)
		}
	}
}
