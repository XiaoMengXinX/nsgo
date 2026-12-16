package wgsl_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/shader/wgsl"
	"github.com/nsgo-dev/nsgo/internal/shaderir"
	"github.com/nsgo-dev/nsgo/internal/shaderir/glsl"
	"github.com/nsgo-dev/nsgo/internal/shaderir/hlsl"
	"github.com/nsgo-dev/nsgo/internal/shaderir/msl"
	irwgsl "github.com/nsgo-dev/nsgo/internal/shaderir/wgsl"
)

// rayQueryModule casts a ray from a helper that takes the acceleration
// structure and the query by pointer, steps the query and confirms its
// candidates, and reads the committed and candidate intersections.
const rayQueryModule = `
enable wgpu_ray_query;

@group(0) @binding(0) var scene: acceleration_structure;

struct Out {
	t: f32,
	kind: u32,
	ids: vec4<u32>,
	bary: vec2<f32>,
	front: u32,
	world: vec3<f32>,
}

@group(0) @binding(1) var<storage, read_write> results: array<Out>;

fn trace(q: ptr<function, ray_query>, acs: acceleration_structure, origin: vec3<f32>, dir: vec3<f32>) -> RayIntersection {
	rayQueryInitialize(q, acs, RayDesc(RAY_FLAG_NONE, 0xFFu, 0.0, 1000.0, origin, dir));
	while (rayQueryProceed(q)) {
		let c = rayQueryGetCandidateIntersection(q);
		if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE) {
			rayQueryConfirmIntersection(q);
		}
	}
	return rayQueryGetCommittedIntersection(q);
}

@compute @workgroup_size(8)
fn main(@builtin(global_invocation_id) gid: vec3<u32>) {
	var rq: ray_query;
	let hit = trace(&rq, scene, vec3<f32>(f32(gid.x), 0.0, -5.0), vec3<f32>(0.0, 0.0, 1.0));
	var o: Out;
	o.t = hit.t;
	o.kind = hit.kind;
	o.ids = vec4<u32>(hit.instance_custom_data, hit.instance_index, hit.geometry_index, hit.primitive_index);
	o.bary = hit.barycentrics;
	o.front = select(0u, 1u, hit.front_face);
	o.world = hit.object_to_world * vec4<f32>(0.0, 0.0, 0.0, 1.0);
	var shadow: ray_query;
	rayQueryInitialize(&shadow, scene, RayDesc(RAY_FLAG_TERMINATE_ON_FIRST_HIT | RAY_FLAG_CULL_BACK_FACING, 1u, 0.01, hit.t, o.world, vec3<f32>(0.0, 1.0, 0.0)));
	rayQueryProceed(&shadow);
	rayQueryTerminate(&shadow);
	results[gid.x] = o;
}
`

func TestRayQueryCompiles(t *testing.T) {
	pp, err := wgsl.CompilePipeline(rayQueryModule)
	if err != nil {
		t.Fatalf("CompilePipeline: %v", err)
	}
	p := pp.IR
	if !p.UsesRayQuery() {
		t.Fatal("UsesRayQuery() = false")
	}
	if len(p.Bindings) != 2 || p.Bindings[0].Kind != shaderir.BindingAccelerationStructure || p.Bindings[0].Type.Main != shaderir.AccelerationStructure {
		t.Fatalf("bindings = %+v, want an acceleration structure at binding 0", p.Bindings)
	}
	calls := map[shaderir.BuiltinFunc]int{}
	var visit func(e shaderir.Expr)
	visit = func(e shaderir.Expr) {
		if e.Type == shaderir.BuiltinFuncExpr {
			calls[e.BuiltinFunc]++
		}
		for _, sub := range e.Exprs {
			visit(sub)
		}
	}
	var visitBlock func(b *shaderir.Block)
	visitBlock = func(b *shaderir.Block) {
		if b == nil {
			return
		}
		for _, s := range b.Stmts {
			for _, e := range s.Exprs {
				visit(e)
			}
			for _, sub := range s.Blocks {
				visitBlock(sub)
			}
		}
	}
	for _, f := range p.Funcs {
		visitBlock(f.Block)
	}
	visitBlock(p.ComputeFunc.Block)
	for _, fn := range []shaderir.BuiltinFunc{
		shaderir.RayQueryInitialize, shaderir.RayQueryProceed, shaderir.RayQueryConfirmIntersection, shaderir.RayQueryTerminate,
		shaderir.RayQueryGetCommittedIntersection, shaderir.RayQueryGetCandidateIntersection,
	} {
		if calls[fn] == 0 {
			t.Errorf("the IR calls no %s", fn)
		}
	}
	var trace *shaderir.Func
	for i := range p.Funcs {
		if len(p.Funcs[i].InParams) == 4 {
			trace = &p.Funcs[i]
		}
	}
	if trace == nil {
		t.Fatal("no helper takes the query, the acceleration structure and the ray")
	}
	if q := trace.InParams[0]; q.Main != shaderir.PtrFunction || q.Deref().Main != shaderir.RayQuery {
		t.Errorf("trace's first parameter is %s, want ptr<function,ray_query>", q)
	}
	if as := trace.InParams[1]; as.Main != shaderir.AccelerationStructure {
		t.Errorf("trace's second parameter is %s, want acceleration_structure", as)
	}
	if want := shaderir.RayIntersectionType(); !trace.Return.Equal(&want) {
		t.Errorf("trace returns %s, want %s", trace.Return, want)
	}

	// Precompiled IR keeps the handles and the built-in calls.
	data, err := shaderir.MarshalProgram(p)
	if err != nil {
		t.Fatalf("MarshalProgram: %v", err)
	}
	back, err := shaderir.UnmarshalProgram(data)
	if err != nil {
		t.Fatalf("UnmarshalProgram: %v", err)
	}
	again, err := shaderir.MarshalProgram(back)
	if err != nil {
		t.Fatalf("MarshalProgram after a round trip: %v", err)
	}
	if !back.UsesRayQuery() || string(again) != string(data) {
		t.Error("a ray query program changes through MarshalProgram and UnmarshalProgram")
	}
}

func TestRayQueryRejects(t *testing.T) {
	const head = "enable wgpu_ray_query;\n@group(0) @binding(0) var scene: acceleration_structure;\n"
	for _, tc := range []struct {
		name, src, want string
	}{
		{"no enable", `@group(0) @binding(0) var scene: acceleration_structure;
@compute @workgroup_size(1) fn main() {}`, "needs the wgpu_ray_query extension"},
		{"builtin without enable", `@compute @workgroup_size(1) fn main() { var q: i32; rayQueryProceed(&q); }`, "needs the wgpu_ray_query extension"},
		{"unknown extension", "enable f16;\n@compute @workgroup_size(1) fn main() {}", "extension f16 is not supported"},
		{"enable after a declaration", "const k = 1;\nenable wgpu_ray_query;\n@compute @workgroup_size(1) fn main() {}", "comes before the module's declarations"},
		{"copy", head + `@compute @workgroup_size(1) fn main() { var q: ray_query; let c = q; }`, "cannot be copied"},
		{"initializer", head + `@compute @workgroup_size(1) fn main() { var q: ray_query; var r: ray_query = q; }`, "takes no value"},
		{"by value", head + `fn f(q: ray_query) {}
@compute @workgroup_size(1) fn main() {}`, "ptr<function, ray_query>"},
		{"private", head + `var<private> q: ray_query;
@compute @workgroup_size(1) fn main() {}`, "cannot hold ray_query"},
		{"in a struct", head + `struct S { q: ray_query, }
@compute @workgroup_size(1) fn main() {}`, "cannot hold ray_query"},
		{"wrong pointer", head + `@compute @workgroup_size(1) fn main() { var x: u32; rayQueryProceed(&x); }`, "takes a ptr<function, ray_query> first"},
		{"wrong structure", head + `@compute @workgroup_size(1) fn main() { var q: ray_query; rayQueryInitialize(&q, 1u, RayDesc()); }`, "takes an acceleration_structure second"},
		{"generated", head + `@compute @workgroup_size(1) fn main() { var q: ray_query; rayQueryGenerateIntersection(&q, 1.0); }`, "bounding box"},
		{"returned", head + `fn f() -> acceleration_structure { return scene; }
@compute @workgroup_size(1) fn main() {}`, "cannot return acceleration_structure"},
		{"uniform ray_query", `enable wgpu_ray_query;
@group(0) @binding(0) var<uniform> u: ray_query;
@compute @workgroup_size(1) fn main() {}`, "cannot hold ray_query"},
		{"uniform accel", `enable wgpu_ray_query;
@group(0) @binding(0) var<uniform> u: acceleration_structure;
@compute @workgroup_size(1) fn main() {}`, "cannot hold acceleration_structure"},
		{"storage ray_query", `enable wgpu_ray_query;
@group(0) @binding(0) var<storage, read_write> s: ray_query;
@compute @workgroup_size(1) fn main() {}`, "cannot hold ray_query"},
		{"storage accel array", `enable wgpu_ray_query;
@group(0) @binding(0) var<storage, read> s: array<acceleration_structure>;
@compute @workgroup_size(1) fn main() {}`, "cannot hold array<acceleration_structure>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := wgsl.CompilePipeline(tc.src)
			if err == nil {
				t.Fatalf("CompilePipeline succeeded, want an error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CompilePipeline error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestRayQueryLocalOnlyAndAlias(t *testing.T) {
	// A shader with only a ray_query var (no binding, no calls) must still report UsesRayQuery,
	// emit the MSL prelude, and be rejected by unsupported backends.
	pp, err := wgsl.CompilePipeline(`enable wgpu_ray_query;
@compute @workgroup_size(1) fn main() { var q: ray_query; }`)
	if err != nil {
		t.Fatalf("CompilePipeline(var only): %v", err)
	}
	if !pp.IR.UsesRayQuery() {
		t.Fatal("UsesRayQuery() = false for shader declaring var q: ray_query")
	}
	mslSrc, err := msl.CompilePipeline(pp.IR)
	if err != nil {
		t.Fatalf("msl.CompilePipeline: %v", err)
	}
	if !strings.Contains(mslSrc.Source, "#include <metal_raytracing>") || !strings.Contains(mslSrc.Source, "typedef ") {
		t.Errorf("MSL output missing ray query prelude:\n%s", mslSrc.Source)
	}
	if _, err := glsl.CompilePipeline(pp.IR, glsl.GLSLVersion430); err == nil {
		t.Error("glsl.CompilePipeline succeeded for ray_query var")
	}
	if _, err := hlsl.CompilePipeline(pp.IR); err == nil {
		t.Error("hlsl.CompilePipeline succeeded for ray_query var")
	}
	if _, err := irwgsl.CompilePipeline(pp.IR); err == nil {
		t.Error("wgsl.CompilePipeline succeeded for ray_query var")
	}

	// let aliasing an acceleration_structure must compile cleanly without a local variable copy.
	ppAlias, err := wgsl.CompilePipeline(`enable wgpu_ray_query;
@group(0) @binding(0) var scene: acceleration_structure;
@compute @workgroup_size(1) fn main() {
	let a = scene;
	var q: ray_query;
	rayQueryInitialize(&q, a, RayDesc(RAY_FLAG_NONE, 0xFFu, 0.0, 10.0, vec3<f32>(0.0), vec3<f32>(0.0, 0.0, 1.0)));
	rayQueryProceed(&q);
}`)
	if err != nil {
		t.Fatalf("CompilePipeline(let alias): %v", err)
	}
	mslAlias, err := msl.CompilePipeline(ppAlias.IR)
	if err != nil {
		t.Fatalf("msl.CompilePipeline(let alias): %v", err)
	}
	if strings.Contains(mslAlias.Source, "instance_acceleration_structure l") {
		t.Errorf("MSL emitted a local acceleration_structure variable for let alias:\n%s", mslAlias.Source)
	}

	// Render stages declaring a ray_query var or tracing an acceleration_structure must report
	// UsesRayQuery, lower to MSL with render buffer slots (>= 8), and be rejected by unsupported backends.
	ppRender, err := wgsl.CompilePipeline(`enable wgpu_ray_query;
@group(0) @binding(0) var scene: acceleration_structure;
@vertex fn vs() -> @builtin(position) vec4<f32> {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(RAY_FLAG_NONE, 0xFFu, 0.0, 10.0, vec3<f32>(0.0), vec3<f32>(0.0, 0.0, 1.0)));
	rayQueryProceed(&q);
	let h = rayQueryGetCommittedIntersection(&q);
	return vec4<f32>(h.t, 0.0, 0.0, 1.0);
}
@fragment fn fs() -> @location(0) vec4<f32> {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(RAY_FLAG_NONE, 0xFFu, 0.0, 10.0, vec3<f32>(0.0), vec3<f32>(0.0, 0.0, 1.0)));
	rayQueryProceed(&q);
	let h = rayQueryGetCommittedIntersection(&q);
	return vec4<f32>(h.t, 0.0, 0.0, 1.0);
}`)
	if err != nil {
		t.Fatalf("CompilePipeline(render ray_query): %v", err)
	}
	if !ppRender.IR.UsesRayQuery() {
		t.Fatal("UsesRayQuery() = false for render stages using ray_query")
	}
	mslRender, err := msl.CompilePipeline(ppRender.IR)
	if err != nil {
		t.Fatalf("msl.CompilePipeline(render ray_query): %v", err)
	}
	if !strings.Contains(mslRender.Source, "#include <metal_raytracing>") ||
		!strings.Contains(mslRender.Source, "raytracing::instance_acceleration_structure B0 [[buffer(8)]]") {
		t.Errorf("MSL render output missing ray query prelude or buffer(8) binding:\n%s", mslRender.Source)
	}
	if len(mslRender.Slots) != 1 || mslRender.Slots[0].Kind != shaderir.BindingAccelerationStructure || mslRender.Slots[0].Slot != 8 {
		t.Errorf("MSL render slots = %+v, want BindingAccelerationStructure at slot 8", mslRender.Slots)
	}
	if _, err := glsl.CompilePipeline(ppRender.IR, glsl.GLSLVersion430); err == nil {
		t.Error("glsl.CompilePipeline succeeded for render ray_query")
	}
	if _, err := hlsl.CompilePipeline(ppRender.IR); err == nil {
		t.Error("hlsl.CompilePipeline succeeded for render ray_query")
	}
	if _, err := irwgsl.CompilePipeline(ppRender.IR); err == nil {
		t.Error("wgsl.CompilePipeline succeeded for render ray_query")
	}

	// Render stage declaring only a ray_query var without a binding or built-in call must still report UsesRayQuery.
	ppRenderVar, err := wgsl.CompilePipeline(`enable wgpu_ray_query;
@vertex fn vs() -> @builtin(position) vec4<f32> { return vec4<f32>(0.0, 0.0, 0.0, 1.0); }
@fragment fn fs() -> @location(0) vec4<f32> { var q: ray_query; return vec4<f32>(1.0); }`)
	if err != nil {
		t.Fatalf("CompilePipeline(render var only): %v", err)
	}
	if !ppRenderVar.IR.UsesRayQuery() {
		t.Fatal("UsesRayQuery() = false for fragment declaring var q: ray_query")
	}

	// Selecting an alternate @compute entry point in a multi-entry ray query module must work.
	ppMulti, err := wgsl.CompilePipeline(`enable wgpu_ray_query;
@group(0) @binding(0) var scene: acceleration_structure;
@compute @workgroup_size(1) fn primary() {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(RAY_FLAG_NONE, 0xFFu, 0.0, 10.0, vec3<f32>(0.0), vec3<f32>(0.0, 0.0, 1.0)));
	rayQueryProceed(&q);
}
@compute @workgroup_size(1) fn shadow() {
	var q: ray_query;
	rayQueryInitialize(&q, scene, RayDesc(RAY_FLAG_TERMINATE_ON_FIRST_HIT, 0xFFu, 0.0, 10.0, vec3<f32>(0.0), vec3<f32>(0.0, 1.0, 0.0)));
	rayQueryProceed(&q);
}`)
	if err != nil {
		t.Fatalf("CompilePipeline(multi-compute): %v", err)
	}
	alt, err := ppMulti.SelectEntries("", "", "shadow")
	if err != nil {
		t.Fatalf("SelectEntries(shadow): %v", err)
	}
	if !alt.UsesRayQuery() || alt.ComputeEntry != "shadow" {
		t.Fatalf("SelectEntries(shadow) = (UsesRayQuery=%v, entry=%q), want (true, shadow)", alt.UsesRayQuery(), alt.ComputeEntry)
	}
}
