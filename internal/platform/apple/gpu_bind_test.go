//go:build darwin

package apple

import (
	"slices"
	"strings"
	"testing"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/shader/wgsl"
	"github.com/nsgo-dev/nsgo/internal/shaderir"
	"github.com/nsgo-dev/nsgo/internal/shaderir/msl"
)

// TestGPUBindGroupsDirtyAndOffsetOnly verifies that bindGroups only binds
// dirty groups, honors shader stage visibility, emits offset-only updates when
// only dynamic offsets change on an already-bound group, skips no-op rebinds,
// and re-binds all groups when switching to a different pipeline.
func TestGPUBindGroupsDirtyAndOffsetOnly(t *testing.T) {
	const (
		bufCamera  driver.GPUID = 1
		bufObject  driver.GPUID = 2
		bufStatic  driver.GPUID = 3
		texAlbedo  driver.GPUID = 4
		sampLinear driver.GPUID = 5

		layoutCamera driver.GPUID = 10
		layoutMat    driver.GPUID = 11
		layoutScene  driver.GPUID = 12

		groupCamera driver.GPUID = 20
		groupMat    driver.GPUID = 21
		groupScene  driver.GPUID = 22
		groupSceneB driver.GPUID = 23
	)

	var ops []gpuBindOp
	r := &gpuRender{
		buffers: map[driver.GPUID]objc.ID{
			bufCamera: 0x101,
			bufObject: 0x102,
			bufStatic: 0x103,
		},
		textures: map[driver.GPUID]*gpuTexture{
			texAlbedo: {object: 0x201},
		},
		samplers: map[driver.GPUID]objc.ID{
			sampLinear: 0x301,
		},
		layouts:      map[driver.GPUID]*gpuBindGroupLayout{},
		groups:       map[driver.GPUID]*gpuBindGroup{},
		bindRecorder: func(op gpuBindOp) { ops = append(ops, op) },
	}

	// Layout 0: vertex-only camera uniform buffer.
	r.layouts[layoutCamera] = newBindGroupLayout(&driver.GPUBindGroupLayoutDesc{
		Entries: []driver.GPUBindGroupLayoutEntry{
			{Binding: 0, Visibility: driver.GPUStageVertex, Type: driver.GPUBindingUniform},
		},
	})
	// Layout 1: fragment-only albedo texture + sampler.
	r.layouts[layoutMat] = newBindGroupLayout(&driver.GPUBindGroupLayoutDesc{
		Entries: []driver.GPUBindGroupLayoutEntry{
			{Binding: 0, Visibility: driver.GPUStageFragment, Type: driver.GPUBindingTexture},
			{Binding: 1, Visibility: driver.GPUStageFragment, Type: driver.GPUBindingSampler},
		},
	})
	// Layout 2: two dynamic buffers listed out of binding order (binding 2 before binding 0)
	// plus a static buffer at binding 1.
	r.layouts[layoutScene] = newBindGroupLayout(&driver.GPUBindGroupLayoutDesc{
		Entries: []driver.GPUBindGroupLayoutEntry{
			{Binding: 2, Visibility: driver.GPUStageFragment, Type: driver.GPUBindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: driver.GPUStageVertex | driver.GPUStageFragment, Type: driver.GPUBindingUniform},
			{Binding: 0, Visibility: driver.GPUStageVertex, Type: driver.GPUBindingUniform, HasDynamicOffset: true},
		},
	})

	r.groups[groupCamera] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout:  layoutCamera,
		Entries: []driver.GPUBindGroupEntry{{Binding: 0, Buffer: bufCamera, Offset: 16}},
	})
	r.groups[groupMat] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout: layoutMat,
		Entries: []driver.GPUBindGroupEntry{
			{Binding: 0, Texture: texAlbedo},
			{Binding: 1, Sampler: sampLinear},
		},
	})
	r.groups[groupScene] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout: layoutScene,
		Entries: []driver.GPUBindGroupEntry{
			{Binding: 0, Buffer: bufObject, Offset: 64},
			{Binding: 1, Buffer: bufStatic, Offset: 0},
			{Binding: 2, Buffer: bufObject, Offset: 128},
		},
	})
	r.groups[groupSceneB] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout: layoutScene,
		Entries: []driver.GPUBindGroupEntry{
			{Binding: 0, Buffer: bufObject, Offset: 0},
			{Binding: 1, Buffer: bufStatic, Offset: 32},
			{Binding: 2, Buffer: bufObject, Offset: 0},
		},
	})

	p1 := &gpuPipeline{
		fragment: 0x999,
		slots: []gpuBindingSlot{
			{Group: 0, Binding: 0, Kind: shaderir.BindingUniformBuffer, Slot: 8},
			{Group: 1, Binding: 0, Kind: shaderir.BindingTexture, Slot: 0},
			{Group: 1, Binding: 1, Kind: shaderir.BindingSampler, Slot: 0},
			{Group: 2, Binding: 0, Kind: shaderir.BindingUniformBuffer, Slot: 9},
			{Group: 2, Binding: 1, Kind: shaderir.BindingUniformBuffer, Slot: 10},
			{Group: 2, Binding: 2, Kind: shaderir.BindingUniformBuffer, Slot: 11},
		},
	}
	p1.indexSlots()

	p2 := &gpuPipeline{
		fragment: 0, // depth-only pipeline with no fragment stage
		slots: []gpuBindingSlot{
			{Group: 0, Binding: 0, Kind: shaderir.BindingUniformBuffer, Slot: 12},
			{Group: 2, Binding: 0, Kind: shaderir.BindingUniformBuffer, Slot: 13},
		},
	}
	p2.indexSlots()

	var ps passState
	ps.pipeline = p1
	for _, cmd := range []driver.GPUCommand{
		{Kind: driver.GPUCmdSetBindGroup, Slot: 0, ID: groupCamera},
		{Kind: driver.GPUCmdSetBindGroup, Slot: 1, ID: groupMat},
		{Kind: driver.GPUCmdSetBindGroup, Slot: 2, ID: groupScene, DynamicOffsets: []uint32{256, 512}},
	} {
		if err := r.command(&ps, cmd); err != nil {
			t.Fatal(err)
		}
	}

	// First draw: full bind of groups 0, 1, 2 respecting stage visibility and sorted dynamic bindings.
	r.bindGroups(&ps)
	wantInitial := []gpuBindOp{
		{kind: gpuBindVertexBuffer, obj: 0x101, offset: 16, slot: 8},
		{kind: gpuBindFragmentTexture, obj: 0x201, slot: 0},
		{kind: gpuBindFragmentSampler, obj: 0x301, slot: 0},
		{kind: gpuBindVertexBuffer, obj: 0x102, offset: 64 + 256, slot: 9},
		{kind: gpuBindVertexBuffer, obj: 0x103, offset: 0, slot: 10},
		{kind: gpuBindFragmentBuffer, obj: 0x103, offset: 0, slot: 10},
		{kind: gpuBindFragmentBuffer, obj: 0x102, offset: 128 + 512, slot: 11},
	}
	if !slices.Equal(ops, wantInitial) {
		t.Fatalf("initial bind ops:\n got  %+v\n want %+v", ops, wantInitial)
	}

	// Dynamic offset update on group 2: only offset-only updates for group 2's dynamic buffers;
	// unchanged groups 0 and 1 and group 2's static buffer (slot 10) must not be touched.
	ops = ops[:0]
	if err := r.command(&ps, driver.GPUCommand{Kind: driver.GPUCmdSetBindGroup, Slot: 2, ID: groupScene, DynamicOffsets: []uint32{768, 1024}}); err != nil {
		t.Fatal(err)
	}
	r.bindGroups(&ps)
	wantDyn := []gpuBindOp{
		{kind: gpuBindVertexBufferOffset, offset: 64 + 768, slot: 9},
		{kind: gpuBindFragmentBufferOffset, offset: 128 + 1024, slot: 11},
	}
	if !slices.Equal(ops, wantDyn) {
		t.Fatalf("dynamic offset update ops:\n got  %+v\n want %+v", ops, wantDyn)
	}

	// Identical SetBindGroup is a no-op.
	ops = ops[:0]
	if err := r.command(&ps, driver.GPUCommand{Kind: driver.GPUCmdSetBindGroup, Slot: 2, ID: groupScene, DynamicOffsets: []uint32{768, 1024}}); err != nil {
		t.Fatal(err)
	}
	if ps.dirtyGroups != 0 {
		t.Fatalf("identical SetBindGroup marked dirtyGroups = %#x, want 0", ps.dirtyGroups)
	}

	// Switching group 2 to a different group ID full-binds only group 2 (groups 0 and 1 stay untouched).
	ops = ops[:0]
	if err := r.command(&ps, driver.GPUCommand{Kind: driver.GPUCmdSetBindGroup, Slot: 2, ID: groupSceneB, DynamicOffsets: []uint32{256, 512}}); err != nil {
		t.Fatal(err)
	}
	r.bindGroups(&ps)
	wantGroupB := []gpuBindOp{
		{kind: gpuBindVertexBuffer, obj: 0x102, offset: 256, slot: 9},
		{kind: gpuBindVertexBuffer, obj: 0x103, offset: 32, slot: 10},
		{kind: gpuBindFragmentBuffer, obj: 0x103, offset: 32, slot: 10},
		{kind: gpuBindFragmentBuffer, obj: 0x102, offset: 512, slot: 11},
	}
	if !slices.Equal(ops, wantGroupB) {
		t.Fatalf("group replacement ops:\n got  %+v\n want %+v", ops, wantGroupB)
	}

	// Switching pipeline invalidates boundIDs and re-binds all set groups for the new pipeline;
	// depth-only p2 has no fragment stage, so only vertex slots bind.
	ops = ops[:0]
	ps.pipeline = p2
	ps.boundIDs = [maxFastBindGroups]driver.GPUID{}
	ps.dirtyGroups = ps.setGroups
	r.bindGroups(&ps)
	wantP2 := []gpuBindOp{
		{kind: gpuBindVertexBuffer, obj: 0x101, offset: 16, slot: 12},
		{kind: gpuBindVertexBuffer, obj: 0x102, offset: 256, slot: 13},
	}
	if !slices.Equal(ops, wantP2) {
		t.Fatalf("pipeline switch ops:\n got  %+v\n want %+v", ops, wantP2)
	}
}

// TestGPUBindGroupsZeroAllocs verifies that updating dynamic offsets and
// binding dirty groups performs zero heap allocations in steady state.
func TestGPUBindGroupsZeroAllocs(t *testing.T) {
	const (
		bufID    driver.GPUID = 1
		layoutID driver.GPUID = 2
		groupID  driver.GPUID = 3
	)
	var calls int
	r := &gpuRender{
		buffers:      map[driver.GPUID]objc.ID{bufID: 0x101},
		layouts:      map[driver.GPUID]*gpuBindGroupLayout{},
		groups:       map[driver.GPUID]*gpuBindGroup{},
		bindRecorder: func(gpuBindOp) { calls++ },
	}
	r.layouts[layoutID] = newBindGroupLayout(&driver.GPUBindGroupLayoutDesc{
		Entries: []driver.GPUBindGroupLayoutEntry{
			{Binding: 0, Visibility: driver.GPUStageVertex, Type: driver.GPUBindingUniform, HasDynamicOffset: true},
		},
	})
	r.groups[groupID] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout:  layoutID,
		Entries: []driver.GPUBindGroupEntry{{Binding: 0, Buffer: bufID}},
	})
	p := &gpuPipeline{
		fragment: 0x999,
		slots:    []gpuBindingSlot{{Group: 2, Binding: 0, Kind: shaderir.BindingUniformBuffer, Slot: 8}},
	}
	p.indexSlots()

	var ps passState
	ps.pipeline = p
	cmdA := driver.GPUCommand{Kind: driver.GPUCmdSetBindGroup, Slot: 2, ID: groupID, DynamicOffsets: []uint32{0}}
	cmdB := driver.GPUCommand{Kind: driver.GPUCmdSetBindGroup, Slot: 2, ID: groupID, DynamicOffsets: []uint32{256}}
	if err := r.command(&ps, cmdA); err != nil {
		t.Fatal(err)
	}
	r.bindGroups(&ps)

	toggle := false
	allocs := testing.AllocsPerRun(200, func() {
		toggle = !toggle
		if toggle {
			_ = r.command(&ps, cmdB)
		} else {
			_ = r.command(&ps, cmdA)
		}
		r.bindGroups(&ps)
	})
	if allocs != 0 {
		t.Fatalf("dynamic-offset bindGroups allocated %v times per draw, want 0", allocs)
	}
	if calls == 0 {
		t.Fatal("expected recorded Metal bind calls")
	}
}

// TestCompileMetalPipelineSeparateModules verifies that separate vertex and
// fragment WGSL modules compile independently with stage-tagged Metal binding
// slots, keeping each stage's bindings, helpers, privates, and distinct
// per-stage buffer indices intact during bindGroups dispatch.
func TestCompileMetalPipelineSeparateModules(t *testing.T) {
	vsProg, err := wgsl.CompilePipeline(`
struct Cam {
	offset: vec2<f32>,
}
struct Shared {
	scale: f32,
}
@group(0) @binding(0) var<uniform> cam: Cam;
@group(0) @binding(3) var<uniform> shared_u: Shared;
var<private> p_vs: f32 = 0.25;

fn f_vs(p: vec2<f32>) -> vec2<f32> {
	p_vs = p_vs + 0.0;
	return p * shared_u.scale + cam.offset;
}

struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec2<f32>, @location(1) uv: vec2<f32>) -> VSOut {
	var out: VSOut;
	out.pos = vec4<f32>(f_vs(pos), 0.0, 1.0);
	out.uv = uv;
	return out;
}
`)
	if err != nil {
		t.Fatalf("compile vs: %v", err)
	}

	fsProg, err := wgsl.CompilePipeline(`
struct Shared {
	scale: f32,
}
@group(0) @binding(1) var tex: texture_2d<f32>;
@group(0) @binding(2) var samp: sampler;
@group(0) @binding(3) var<uniform> shared_u: Shared;
var<private> p_fs: f32 = 0.5;

fn f_fs(uv: vec2<f32>) -> vec4<f32> {
	let c = textureSample(tex, samp, uv);
	return vec4<f32>(c.rgb * p_fs * shared_u.scale, c.a);
}

@fragment
fn fs_main(@location(0) uv: vec2<f32>) -> @location(0) vec4<f32> {
	return f_fs(uv);
}
`)
	if err != nil {
		t.Fatalf("compile fs: %v", err)
	}

	compiled, err := compileMetalPipeline(&driver.GPUPipelineDesc{
		Label:    "separate-metal",
		Vertex:   driver.GPUShaderStage{IR: vsProg.IR, EntryPoint: "vs_main"},
		Fragment: driver.GPUShaderStage{IR: fsProg.IR, EntryPoint: "fs_main"},
	})
	if err != nil {
		t.Fatalf("compileMetalPipeline: %v", err)
	}
	if compiled.sharedSource {
		t.Fatal("expected separate Metal libraries for distinct VS and FS modules")
	}
	if compiled.vertexEntry != "vs_main" || compiled.fragmentEntry != "fs_main" {
		t.Fatalf("entries = (%q, %q), want (vs_main, fs_main)", compiled.vertexEntry, compiled.fragmentEntry)
	}
	for _, want := range []string{
		"constant S0& B0 [[buffer(8)]]",
		"constant S1& B1 [[buffer(9)]]",
		"struct Privates {",
		"privates.P0",
		"vertex StageOut vs_main(",
	} {
		if !strings.Contains(compiled.vertexSource, want) {
			t.Errorf("vertex MSL missing %q:\n%s", want, compiled.vertexSource)
		}
	}
	for _, want := range []string{
		"texture2d<float> B0 [[texture(0)]]",
		"sampler B1 [[sampler(0)]]",
		"constant S0& B2 [[buffer(8)]]",
		"struct Privates {",
		"privates.P0",
		"B0.sample(B1,",
		"fragment float4 fs_main(",
	} {
		if !strings.Contains(compiled.fragmentSource, want) {
			t.Errorf("fragment MSL missing %q:\n%s", want, compiled.fragmentSource)
		}
	}

	// Shared binding (0,3) has Metal buffer slot 9 in VS and buffer slot 8 in FS.
	wantSlots := []gpuBindingSlot{
		{Group: 0, Binding: 0, Kind: shaderir.BindingUniformBuffer, Slot: 8, Stage: driver.GPUStageVertex},
		{Group: 0, Binding: 3, Kind: shaderir.BindingUniformBuffer, Slot: 9, Stage: driver.GPUStageVertex},
		{Group: 0, Binding: 1, Kind: shaderir.BindingTexture, Slot: 0, Stage: driver.GPUStageFragment},
		{Group: 0, Binding: 2, Kind: shaderir.BindingSampler, Slot: 0, Stage: driver.GPUStageFragment},
		{Group: 0, Binding: 3, Kind: shaderir.BindingUniformBuffer, Slot: 8, Stage: driver.GPUStageFragment},
	}
	if !slices.Equal(compiled.slots, wantSlots) {
		t.Fatalf("compiled slots:\n got  %+v\n want %+v", compiled.slots, wantSlots)
	}

	// Verify bindGroups dispatches each binding to its exact per-stage Metal slot
	// even when bind group layout visibility includes both Vertex and Fragment.
	const (
		bufCam    driver.GPUID = 1
		bufShared driver.GPUID = 2
		texID     driver.GPUID = 3
		sampID    driver.GPUID = 4
		layoutID  driver.GPUID = 10
		groupID   driver.GPUID = 20
	)
	var ops []gpuBindOp
	r := &gpuRender{
		buffers: map[driver.GPUID]objc.ID{
			bufCam:    0x101,
			bufShared: 0x102,
		},
		textures:     map[driver.GPUID]*gpuTexture{texID: {object: 0x201}},
		samplers:     map[driver.GPUID]objc.ID{sampID: 0x301},
		layouts:      map[driver.GPUID]*gpuBindGroupLayout{},
		groups:       map[driver.GPUID]*gpuBindGroup{},
		bindRecorder: func(op gpuBindOp) { ops = append(ops, op) },
	}
	r.layouts[layoutID] = newBindGroupLayout(&driver.GPUBindGroupLayoutDesc{
		Entries: []driver.GPUBindGroupLayoutEntry{
			{Binding: 0, Visibility: driver.GPUStageVertex | driver.GPUStageFragment, Type: driver.GPUBindingUniform},
			{Binding: 1, Visibility: driver.GPUStageFragment, Type: driver.GPUBindingTexture},
			{Binding: 2, Visibility: driver.GPUStageFragment, Type: driver.GPUBindingSampler},
			{Binding: 3, Visibility: driver.GPUStageVertex | driver.GPUStageFragment, Type: driver.GPUBindingUniform},
		},
	})
	r.groups[groupID] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout: layoutID,
		Entries: []driver.GPUBindGroupEntry{
			{Binding: 0, Buffer: bufCam},
			{Binding: 1, Texture: texID},
			{Binding: 2, Sampler: sampID},
			{Binding: 3, Buffer: bufShared},
		},
	})
	p := &gpuPipeline{fragment: 0x999, slots: compiled.slots}
	p.indexSlots()
	var ps passState
	ps.pipeline = p
	if err := r.command(&ps, driver.GPUCommand{Kind: driver.GPUCmdSetBindGroup, Slot: 0, ID: groupID}); err != nil {
		t.Fatal(err)
	}
	r.bindGroups(&ps)

	wantOps := []gpuBindOp{
		{kind: gpuBindVertexBuffer, obj: 0x101, offset: 0, slot: 8},
		{kind: gpuBindFragmentTexture, obj: 0x201, slot: 0},
		{kind: gpuBindFragmentSampler, obj: 0x301, slot: 0},
		{kind: gpuBindVertexBuffer, obj: 0x102, offset: 0, slot: 9},
		{kind: gpuBindFragmentBuffer, obj: 0x102, offset: 0, slot: 8},
	}
	if !slices.Equal(ops, wantOps) {
		t.Fatalf("separate-module bind ops:\n got  %+v\n want %+v", ops, wantOps)
	}
}

func TestCompileMetalPipelineCachedArtifactsFastPath(t *testing.T) {
	const singleWGSL = `
struct UBO { mvp: mat4x4<f32> };
@group(0) @binding(0) var<uniform> ubo: UBO;

struct VSOut {
	@builtin(position) pos: vec4<f32>,
};

@vertex
fn vs_main(@location(0) p: vec3<f32>) -> VSOut {
	var out: VSOut;
	out.pos = ubo.mvp * vec4<f32>(p, 1.0);
	return out;
}

@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	return vec4<f32>(1.0, 0.5, 0.25, 1.0);
}
`
	const sepVSWGSL = `
struct Cam { vp: mat4x4<f32> };
@group(0) @binding(0) var<uniform> cam: Cam;
struct VSOut { @builtin(position) pos: vec4<f32>, @location(0) uv: vec2<f32> };
@vertex
fn vs_main(@location(0) p: vec3<f32>, @location(1) uv: vec2<f32>) -> VSOut {
	var out: VSOut;
	out.pos = cam.vp * vec4<f32>(p, 1.0);
	out.uv = uv;
	return out;
}
`
	const sepFSWGSL = `
@group(0) @binding(1) var tex: texture_2d<f32>;
@group(0) @binding(2) var samp: sampler;
struct FSIn { @builtin(position) pos: vec4<f32>, @location(0) uv: vec2<f32> };
@fragment
fn fs_main(in: FSIn) -> @location(0) vec4<f32> {
	return textureSample(tex, samp, in.uv);
}
`

	singleProg, err := wgsl.CompilePipeline(singleWGSL)
	if err != nil {
		t.Fatalf("compile singleWGSL: %v", err)
	}
	vsProg, err := wgsl.CompilePipeline(sepVSWGSL)
	if err != nil {
		t.Fatalf("compile sepVSWGSL: %v", err)
	}
	fsProg, err := wgsl.CompilePipeline(sepFSWGSL)
	if err != nil {
		t.Fatalf("compile sepFSWGSL: %v", err)
	}

	var compileCalls int
	orig := mslCompilePipeline
	mslCompilePipeline = func(p *shaderir.Program) (msl.PipelineSource, error) {
		compileCalls++
		return orig(p)
	}
	t.Cleanup(func() { mslCompilePipeline = orig })

	toArtifactSlots := func(in []gpuBindingSlot, stage driver.GPUShaderStageFlags) []driver.GPUPipelineBindingSlot {
		var out []driver.GPUPipelineBindingSlot
		for _, s := range in {
			if stage == 0 || s.Stage&stage != 0 {
				out = append(out, driver.GPUPipelineBindingSlot{
					Group:   s.Group,
					Binding: s.Binding,
					Kind:    uint8(s.Kind),
					Slot:    s.Slot,
				})
			}
		}
		return out
	}

	// 1. Single-module pipeline: cold compiles once, warm hits CachedArtifacts with 0 IR translations.
	coldSingle, err := compileMetalPipeline(&driver.GPUPipelineDesc{
		Vertex:   driver.GPUShaderStage{IR: singleProg.IR, EntryPoint: "vs_main"},
		Fragment: driver.GPUShaderStage{IR: singleProg.IR, EntryPoint: "fs_main"},
	})
	if err != nil {
		t.Fatalf("cold single compileMetalPipeline: %v", err)
	}
	if compileCalls != 1 {
		t.Fatalf("cold single compileCalls = %d, want 1", compileCalls)
	}
	compileCalls = 0
	warmSingle, err := compileMetalPipeline(&driver.GPUPipelineDesc{
		Vertex:   driver.GPUShaderStage{IR: singleProg.IR, EntryPoint: "vs_main"},
		Fragment: driver.GPUShaderStage{IR: singleProg.IR, EntryPoint: "fs_main"},
		CachedArtifacts: &driver.GPUPipelineArtifacts{
			MSLSource:        coldSingle.vertexSource,
			MSLVertexEntry:   coldSingle.vertexEntry,
			MSLFragmentEntry: coldSingle.fragmentEntry,
			MSLSlots:         toArtifactSlots(coldSingle.slots, 0),
		},
	})
	if err != nil {
		t.Fatalf("warm single compileMetalPipeline: %v", err)
	}
	if compileCalls != 0 {
		t.Fatalf("warm single compileCalls = %d, want 0", compileCalls)
	}
	if warmSingle.vertexSource != coldSingle.vertexSource || warmSingle.vertexEntry != coldSingle.vertexEntry ||
		warmSingle.fragmentEntry != coldSingle.fragmentEntry || !warmSingle.sharedSource || !slices.Equal(warmSingle.slots, coldSingle.slots) {
		t.Fatalf("warm single mismatch:\n got  %+v\n want %+v", warmSingle, coldSingle)
	}

	// 2. Separate VS/FS modules: cold compiles twice, warm hits CachedArtifacts with 0 IR translations.
	coldSep, err := compileMetalPipeline(&driver.GPUPipelineDesc{
		Vertex:   driver.GPUShaderStage{IR: vsProg.IR, EntryPoint: "vs_main"},
		Fragment: driver.GPUShaderStage{IR: fsProg.IR, EntryPoint: "fs_main"},
	})
	if err != nil {
		t.Fatalf("cold separate compileMetalPipeline: %v", err)
	}
	if compileCalls != 2 {
		t.Fatalf("cold separate compileCalls = %d, want 2", compileCalls)
	}
	compileCalls = 0
	warmSep, err := compileMetalPipeline(&driver.GPUPipelineDesc{
		Vertex:   driver.GPUShaderStage{IR: vsProg.IR, EntryPoint: "vs_main"},
		Fragment: driver.GPUShaderStage{IR: fsProg.IR, EntryPoint: "fs_main"},
		CachedArtifacts: &driver.GPUPipelineArtifacts{
			MSLSource:         coldSep.vertexSource,
			MSLFragmentSource: coldSep.fragmentSource,
			MSLVertexEntry:    coldSep.vertexEntry,
			MSLFragmentEntry:  coldSep.fragmentEntry,
			MSLSlots:          toArtifactSlots(coldSep.slots, driver.GPUStageVertex),
			MSLFragmentSlots:  toArtifactSlots(coldSep.slots, driver.GPUStageFragment),
		},
	})
	if err != nil {
		t.Fatalf("warm separate compileMetalPipeline: %v", err)
	}
	if compileCalls != 0 {
		t.Fatalf("warm separate compileCalls = %d, want 0", compileCalls)
	}
	if warmSep.vertexSource != coldSep.vertexSource || warmSep.fragmentSource != coldSep.fragmentSource ||
		warmSep.vertexEntry != coldSep.vertexEntry || warmSep.fragmentEntry != coldSep.fragmentEntry ||
		warmSep.sharedSource || !slices.Equal(warmSep.slots, coldSep.slots) {
		t.Fatalf("warm separate mismatch:\n got  %+v\n want %+v", warmSep, coldSep)
	}

	// 3. Depth-only pipeline (Fragment.IR == nil): warm hits CachedArtifacts with 0 IR translations.
	compileCalls = 0
	warmDepth, err := compileMetalPipeline(&driver.GPUPipelineDesc{
		Vertex: driver.GPUShaderStage{IR: singleProg.IR, EntryPoint: "vs_main"},
		CachedArtifacts: &driver.GPUPipelineArtifacts{
			MSLSource:      coldSingle.vertexSource,
			MSLVertexEntry: coldSingle.vertexEntry,
			MSLSlots:       toArtifactSlots(coldSingle.slots, 0),
		},
	})
	if err != nil {
		t.Fatalf("warm depth-only compileMetalPipeline: %v", err)
	}
	if compileCalls != 0 {
		t.Fatalf("warm depth-only compileCalls = %d, want 0", compileCalls)
	}
	if warmDepth.fragmentEntry != "" || !warmDepth.sharedSource {
		t.Fatalf("warm depth-only unexpected result: %+v", warmDepth)
	}
}

// TestMetalBufferSizesBindAndCachedArtifacts verifies that apple/gpu.go
// preserves __nsgo_buffer_sizes metadata across CachedArtifacts (and falls back
// if a stale cache entry omits it) and populates effective bound byte lengths
// accounting for buffer Size, Offset, and dynamic offsets.
func TestMetalBufferSizesBindAndCachedArtifacts(t *testing.T) {
	const src = `
struct Header {
	count: u32,
	items: array<vec3<f32>>,
}

@group(0) @binding(0) var<storage, read> flat: array<u32>;
@group(0) @binding(1) var<storage, read> hdr: Header;

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> @builtin(position) vec4<f32> {
	return vec4<f32>(f32(vid), f32(arrayLength(&flat)), 0.0, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(f32(arrayLength(&hdr.items)), 0.0, 0.0, 1.0);
}
`
	prog, err := wgsl.CompilePipeline(src)
	if err != nil {
		t.Fatalf("wgsl.CompilePipeline: %v", err)
	}

	var compileCalls int
	orig := mslCompilePipeline
	mslCompilePipeline = func(p *shaderir.Program) (msl.PipelineSource, error) {
		compileCalls++
		return orig(p)
	}
	t.Cleanup(func() { mslCompilePipeline = orig })

	cold, err := compileMetalPipeline(&driver.GPUPipelineDesc{
		Vertex:   driver.GPUShaderStage{IR: prog.IR, EntryPoint: "vs_main"},
		Fragment: driver.GPUShaderStage{IR: prog.IR, EntryPoint: "fs_main"},
	})
	if err != nil {
		t.Fatalf("cold compileMetalPipeline: %v", err)
	}
	if compileCalls != 1 {
		t.Fatalf("cold compileCalls = %d, want 1", compileCalls)
	}
	if cold.vertexBufferSizes.slot != 10 || len(cold.vertexBufferSizes.bindings) != 2 {
		t.Fatalf("cold vertexBufferSizes = %+v, want slot 10 with 2 bindings", cold.vertexBufferSizes)
	}
	if cold.fragmentBufferSizes.slot != 10 || len(cold.fragmentBufferSizes.bindings) != 2 {
		t.Fatalf("cold fragmentBufferSizes = %+v, want slot 10 with 2 bindings", cold.fragmentBufferSizes)
	}

	toArtifactSlots := func(in []gpuBindingSlot) []driver.GPUPipelineBindingSlot {
		out := make([]driver.GPUPipelineBindingSlot, len(in))
		for i, s := range in {
			out[i] = driver.GPUPipelineBindingSlot{Group: s.Group, Binding: s.Binding, Kind: uint8(s.Kind), Slot: s.Slot}
		}
		return out
	}

	// Warm hit with buffer-size metadata must bypass msl.CompilePipeline and preserve the table.
	compileCalls = 0
	warm, err := compileMetalPipeline(&driver.GPUPipelineDesc{
		Vertex:   driver.GPUShaderStage{IR: prog.IR, EntryPoint: "vs_main"},
		Fragment: driver.GPUShaderStage{IR: prog.IR, EntryPoint: "fs_main"},
		CachedArtifacts: &driver.GPUPipelineArtifacts{
			MSLSource:             cold.vertexSource,
			MSLVertexEntry:        cold.vertexEntry,
			MSLFragmentEntry:      cold.fragmentEntry,
			MSLSlots:              toArtifactSlots(cold.slots),
			MSLBufferSizesSlot:    cold.vertexBufferSizes.slot,
			MSLBufferSizeBindings: toArtifactSlots(cold.vertexBufferSizes.bindings),
		},
	})
	if err != nil {
		t.Fatalf("warm compileMetalPipeline: %v", err)
	}
	if compileCalls != 0 {
		t.Fatalf("warm compileCalls = %d, want 0", compileCalls)
	}
	if warm.vertexBufferSizes.slot != 10 || !slices.Equal(warm.vertexBufferSizes.bindings, cold.vertexBufferSizes.bindings) ||
		warm.fragmentBufferSizes.slot != 10 || !slices.Equal(warm.fragmentBufferSizes.bindings, cold.fragmentBufferSizes.bindings) {
		t.Fatalf("warm buffer sizes mismatch:\n got  vs=%+v fs=%+v\n want vs=%+v fs=%+v",
			warm.vertexBufferSizes, warm.fragmentBufferSizes, cold.vertexBufferSizes, cold.fragmentBufferSizes)
	}

	// Stale artifact referencing __nsgo_buffer_sizes without MSLBufferSizeBindings falls back to recompiling.
	compileCalls = 0
	if _, err := compileMetalPipeline(&driver.GPUPipelineDesc{
		Vertex:   driver.GPUShaderStage{IR: prog.IR, EntryPoint: "vs_main"},
		Fragment: driver.GPUShaderStage{IR: prog.IR, EntryPoint: "fs_main"},
		CachedArtifacts: &driver.GPUPipelineArtifacts{
			MSLSource:        cold.vertexSource,
			MSLVertexEntry:   cold.vertexEntry,
			MSLFragmentEntry: cold.fragmentEntry,
			MSLSlots:         toArtifactSlots(cold.slots),
		},
	}); err != nil {
		t.Fatalf("stale fallback compileMetalPipeline: %v", err)
	}
	if compileCalls != 1 {
		t.Fatalf("stale fallback compileCalls = %d, want 1", compileCalls)
	}

	// Verify bindGroups emits exact effective byte lengths with offsets, subrange Size, and dynamic offsets.
	const (
		bufFlat  driver.GPUID = 1
		bufHdr   driver.GPUID = 2
		layoutID driver.GPUID = 10
		groupID  driver.GPUID = 20
	)
	type sizeCall struct {
		stage driver.GPUShaderStageFlags
		slot  uint
		sizes []uint32
	}
	var calls []sizeCall
	r := &gpuRender{
		buffers: map[driver.GPUID]objc.ID{
			bufFlat: 0x101,
			bufHdr:  0x102,
		},
		bufferSizes: map[driver.GPUID]uint64{
			bufFlat: 512,
			bufHdr:  400,
		},
		layouts:      map[driver.GPUID]*gpuBindGroupLayout{},
		groups:       map[driver.GPUID]*gpuBindGroup{},
		bindRecorder: func(gpuBindOp) {},
		bindSizesRecorder: func(stage driver.GPUShaderStageFlags, slot uint, sizes []uint32) {
			calls = append(calls, sizeCall{stage: stage, slot: slot, sizes: sizes})
		},
	}
	r.layouts[layoutID] = newBindGroupLayout(&driver.GPUBindGroupLayoutDesc{
		Entries: []driver.GPUBindGroupLayoutEntry{
			{Binding: 0, Visibility: driver.GPUStageVertex | driver.GPUStageFragment, Type: driver.GPUBindingStorageRead, HasDynamicOffset: true},
			{Binding: 1, Visibility: driver.GPUStageVertex | driver.GPUStageFragment, Type: driver.GPUBindingStorageRead},
		},
	})
	r.groups[groupID] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout: layoutID,
		Entries: []driver.GPUBindGroupEntry{
			// Buffer 512 bytes, static offset 32, explicit subrange size 128.
			{Binding: 0, Buffer: bufFlat, Offset: 32, Size: 128},
			// Buffer 400 bytes, static offset 16, Size 0 -> remaining 384 bytes.
			{Binding: 1, Buffer: bufHdr, Offset: 16, Size: 0},
		},
	})

	p := &gpuPipeline{
		fragment:            0x999,
		slots:               warm.slots,
		vertexBufferSizes:   warm.vertexBufferSizes,
		fragmentBufferSizes: warm.fragmentBufferSizes,
	}
	p.indexSlots()

	var ps passState
	ps.pipeline = p
	if err := r.command(&ps, driver.GPUCommand{Kind: driver.GPUCmdSetBindGroup, Slot: 0, ID: groupID, DynamicOffsets: []uint32{64}}); err != nil {
		t.Fatal(err)
	}
	r.bindGroups(&ps)
	if len(calls) != 2 {
		t.Fatalf("buffer size bind calls = %+v, want 2 (vertex + fragment)", calls)
	}
	wantSizes := []uint32{128, 384}
	for _, c := range calls {
		if c.slot != 10 || !slices.Equal(c.sizes, wantSizes) {
			t.Fatalf("size bind call = %+v, want slot=10 sizes=%v", c, wantSizes)
		}
	}

	// Dynamic offset near end of buffer clamps remaining byte length to bufLen - (offset + dyn).
	calls = calls[:0]
	if err := r.command(&ps, driver.GPUCommand{Kind: driver.GPUCmdSetBindGroup, Slot: 0, ID: groupID, DynamicOffsets: []uint32{448}}); err != nil {
		t.Fatal(err)
	}
	r.bindGroups(&ps)
	// bufFlat: 512 - (32 + 448) = 32 (< Size 128) -> clamped to 32.
	wantClamped := []uint32{32, 384}
	for _, c := range calls {
		if c.slot != 10 || !slices.Equal(c.sizes, wantClamped) {
			t.Fatalf("clamped size bind call = %+v, want slot=10 sizes=%v", c, wantClamped)
		}
	}
}

func TestMetalCompileOptionsAndLibraryCachePreciseMath(t *testing.T) {
	if opts := gpuMetalCompileOptions(false); opts != 0 {
		opts.Send(selRelease)
		t.Fatalf("gpuMetalCompileOptions(false) = %v, want 0", opts)
	}
	opts := gpuMetalCompileOptions(true)
	if opts == 0 {
		t.Fatal("gpuMetalCompileOptions(true) = 0, want non-nil MTLCompileOptions")
	}
	defer opts.Send(selRelease)
	if objc.Send[bool](opts, sel("respondsToSelector:"), sel("mathMode")) {
		if got := objc.Send[int](opts, sel("mathMode")); got != mtlMathModeSafe {
			t.Fatalf("MTLCompileOptions.mathMode = %d, want MTLMathModeSafe (%d)", got, mtlMathModeSafe)
		}
		if objc.Send[bool](opts, sel("respondsToSelector:"), sel("mathFloatingPointFunctions")) {
			if got := objc.Send[int](opts, sel("mathFloatingPointFunctions")); got != mtlMathFloatingPointFunctionsPrecise {
				t.Fatalf("MTLCompileOptions.mathFloatingPointFunctions = %d, want MTLMathFloatingPointFunctionsPrecise (%d)", got, mtlMathFloatingPointFunctionsPrecise)
			}
		}
	} else if objc.Send[bool](opts, sel("respondsToSelector:"), sel("fastMathEnabled")) {
		if got := objc.Send[bool](opts, sel("fastMathEnabled")); got {
			t.Fatalf("MTLCompileOptions.fastMathEnabled = true, want false")
		}
	}

	dev, devGen := retainMetalDevice()
	if dev == 0 {
		t.Skip("no Metal device available")
	}
	defer dev.Send(selRelease)
	const src = `
#include <metal_stdlib>
using namespace metal;
kernel void noop(device uint* out [[buffer(0)]]) {
	out[0] = 1u;
}
`
	fastLib, err := gpuGetMetalLibrary(dev, devGen, src, false)
	if err != nil {
		t.Fatalf("gpuGetMetalLibrary(precise=false): %v", err)
	}
	defer fastLib.Send(selRelease)

	preciseLib, err := gpuGetMetalLibrary(dev, devGen, src, true)
	if err != nil {
		t.Fatalf("gpuGetMetalLibrary(precise=true): %v", err)
	}
	defer preciseLib.Send(selRelease)

	if fastLib == preciseLib {
		t.Fatalf("mtlLibCache returned identical MTLLibrary for preciseMath=false and true")
	}

	preciseLib2, err := gpuGetMetalLibrary(dev, devGen, src, true)
	if err != nil {
		t.Fatalf("gpuGetMetalLibrary(precise=true) second call: %v", err)
	}
	defer preciseLib2.Send(selRelease)
	if preciseLib2 != preciseLib {
		t.Fatalf("mtlLibCache missed on repeated preciseMath=true lookup")
	}

	// Verify gpuMetalPreciseSource places the FP_CONTRACT pragma right after #include <metal_stdlib>.
	gotSrc := gpuMetalPreciseSource("#include <metal_stdlib>\nusing namespace metal;\n")
	if want := "#include <metal_stdlib>\n#pragma STDC FP_CONTRACT OFF\nusing namespace metal;\n"; gotSrc != want {
		t.Fatalf("gpuMetalPreciseSource = %q, want %q", gotSrc, want)
	}
}

// TestGPUBindGroupsAccelerationStructure verifies that render passes bind TLAS
// objects to vertex and/or fragment buffer indices according to visibility and
// pipeline stage slots, and mark each instanced BLAS resident via
// useResource:usage:stages: with matching MTLRenderStages.
func TestGPUBindGroupsAccelerationStructure(t *testing.T) {
	const (
		tlasID driver.GPUID = 1

		layoutFrag driver.GPUID = 10
		layoutVert driver.GPUID = 11
		layoutBoth driver.GPUID = 12

		groupFrag driver.GPUID = 20
		groupVert driver.GPUID = 21
		groupBoth driver.GPUID = 22
	)

	var ops []gpuBindOp
	r := &gpuRender{
		accels: map[driver.GPUID]*gpuAccel{
			tlasID: {object: 0x501, instanced: []objc.ID{0x601, 0x602}},
		},
		layouts:      map[driver.GPUID]*gpuBindGroupLayout{},
		groups:       map[driver.GPUID]*gpuBindGroup{},
		bindRecorder: func(op gpuBindOp) { ops = append(ops, op) },
	}
	r.layouts[layoutFrag] = newBindGroupLayout(&driver.GPUBindGroupLayoutDesc{
		Entries: []driver.GPUBindGroupLayoutEntry{
			{Binding: 0, Visibility: driver.GPUStageFragment, Type: driver.GPUBindingAccelerationStructure},
		},
	})
	r.layouts[layoutVert] = newBindGroupLayout(&driver.GPUBindGroupLayoutDesc{
		Entries: []driver.GPUBindGroupLayoutEntry{
			{Binding: 0, Visibility: driver.GPUStageVertex, Type: driver.GPUBindingAccelerationStructure},
		},
	})
	r.layouts[layoutBoth] = newBindGroupLayout(&driver.GPUBindGroupLayoutDesc{
		Entries: []driver.GPUBindGroupLayoutEntry{
			{Binding: 0, Visibility: driver.GPUStageVertex | driver.GPUStageFragment, Type: driver.GPUBindingAccelerationStructure},
		},
	})
	r.groups[groupFrag] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout:  layoutFrag,
		Entries: []driver.GPUBindGroupEntry{{Binding: 0, AccelerationStructure: tlasID}},
	})
	r.groups[groupVert] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout:  layoutVert,
		Entries: []driver.GPUBindGroupEntry{{Binding: 0, AccelerationStructure: tlasID}},
	})
	r.groups[groupBoth] = r.newBindGroup(&driver.GPUBindGroupDesc{
		Layout:  layoutBoth,
		Entries: []driver.GPUBindGroupEntry{{Binding: 0, AccelerationStructure: tlasID}},
	})

	sharedPipe := &gpuPipeline{
		fragment: 0x999,
		slots: []gpuBindingSlot{
			{Group: 0, Binding: 0, Kind: shaderir.BindingAccelerationStructure, Slot: 8, Stage: driver.GPUStageVertex | driver.GPUStageFragment},
		},
	}
	sharedPipe.indexSlots()

	sepPipe := &gpuPipeline{
		fragment: 0x999,
		slots: []gpuBindingSlot{
			{Group: 0, Binding: 0, Kind: shaderir.BindingAccelerationStructure, Slot: 8, Stage: driver.GPUStageVertex},
			{Group: 0, Binding: 0, Kind: shaderir.BindingAccelerationStructure, Slot: 9, Stage: driver.GPUStageFragment},
		},
	}
	sepPipe.indexSlots()

	depthOnlyPipe := &gpuPipeline{
		fragment: 0,
		slots: []gpuBindingSlot{
			{Group: 0, Binding: 0, Kind: shaderir.BindingAccelerationStructure, Slot: 8, Stage: driver.GPUStageVertex},
		},
	}
	depthOnlyPipe.indexSlots()

	run := func(name string, pipe *gpuPipeline, groupID driver.GPUID, want []gpuBindOp) {
		t.Helper()
		ops = ops[:0]
		ps := passState{pipeline: pipe}
		if err := r.command(&ps, driver.GPUCommand{Kind: driver.GPUCmdSetBindGroup, Slot: 0, ID: groupID}); err != nil {
			t.Fatalf("%s: SetBindGroup: %v", name, err)
		}
		r.bindGroups(&ps)
		if !slices.Equal(ops, want) {
			t.Fatalf("%s:\n got  %+v\n want %+v", name, ops, want)
		}
	}

	run("fragment-only", sharedPipe, groupFrag, []gpuBindOp{
		{kind: gpuBindFragmentAccel, obj: 0x501, slot: 8},
		{kind: gpuBindUseResource, obj: 0x601, stages: mtlRenderStageFragment},
		{kind: gpuBindUseResource, obj: 0x602, stages: mtlRenderStageFragment},
	})
	run("vertex-only", sharedPipe, groupVert, []gpuBindOp{
		{kind: gpuBindVertexAccel, obj: 0x501, slot: 8},
		{kind: gpuBindUseResource, obj: 0x601, stages: mtlRenderStageVertex},
		{kind: gpuBindUseResource, obj: 0x602, stages: mtlRenderStageVertex},
	})
	run("both-stages-shared", sharedPipe, groupBoth, []gpuBindOp{
		{kind: gpuBindVertexAccel, obj: 0x501, slot: 8},
		{kind: gpuBindFragmentAccel, obj: 0x501, slot: 8},
		{kind: gpuBindUseResource, obj: 0x601, stages: mtlRenderStageVertex | mtlRenderStageFragment},
		{kind: gpuBindUseResource, obj: 0x602, stages: mtlRenderStageVertex | mtlRenderStageFragment},
	})
	run("separate-modules", sepPipe, groupBoth, []gpuBindOp{
		{kind: gpuBindVertexAccel, obj: 0x501, slot: 8},
		{kind: gpuBindUseResource, obj: 0x601, stages: mtlRenderStageVertex},
		{kind: gpuBindUseResource, obj: 0x602, stages: mtlRenderStageVertex},
		{kind: gpuBindFragmentAccel, obj: 0x501, slot: 9},
		{kind: gpuBindUseResource, obj: 0x601, stages: mtlRenderStageFragment},
		{kind: gpuBindUseResource, obj: 0x602, stages: mtlRenderStageFragment},
	})
	run("depth-only-vertex", depthOnlyPipe, groupBoth, []gpuBindOp{
		{kind: gpuBindVertexAccel, obj: 0x501, slot: 8},
		{kind: gpuBindUseResource, obj: 0x601, stages: mtlRenderStageVertex},
		{kind: gpuBindUseResource, obj: 0x602, stages: mtlRenderStageVertex},
	})
}
