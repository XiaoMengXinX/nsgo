package gpu

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func accelPackFloat32s(vals ...float32) []byte {
	out := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v))
	}
	return out
}

func accelPackUint16s(vals ...uint16) []byte {
	out := make([]byte, len(vals)*2)
	for i, v := range vals {
		binary.LittleEndian.PutUint16(out[i*2:], v)
	}
	return out
}

func TestAccelCapabilitiesAndLimits(t *testing.T) {
	var nilDev *Device
	if nilDev.SupportsRayQuery() || nilDev.SupportsHardwareRayQuery() {
		t.Fatal("nil device should report SupportsRayQuery and SupportsHardwareRayQuery false")
	}

	sr := NewSoftwareRenderer(8, 8, FormatUndefined)
	dev := sr.Device()
	if !dev.Features().RayQuery || !dev.SupportsRayQuery() {
		t.Fatal("software device should report Features.RayQuery and SupportsRayQuery true")
	}
	if dev.Features().RayQueryHardware || dev.SupportsHardwareRayQuery() {
		t.Fatal("software device should report Features.RayQueryHardware and SupportsHardwareRayQuery false")
	}
	lim := dev.Limits()
	if lim.MaxBLASGeometries == 0 || lim.MaxBLASTriangles == 0 || lim.MaxTLASInstances == 0 {
		t.Fatalf("software device acceleration limits should be non-zero, got %+v", lim)
	}

	// DefaultGPULimits leaves acceleration limits zero for backends without RayQuery.
	defLim := limitsFromDriver(driver.DefaultGPULimits())
	if defLim.MaxBLASGeometries != 0 || defLim.MaxBLASTriangles != 0 || defLim.MaxTLASInstances != 0 {
		t.Fatalf("default limits without RayQuery should have zero AS limits, got %+v", defLim)
	}

	// Hardware ray-query flag implies RayQuery.
	if f := featuresFromDriver(driver.GPUFeatures{RayQuery: true, RayQueryHardware: true}); !f.RayQuery || !f.RayQueryHardware {
		t.Fatalf("featuresFromDriver with RayQuery+RayQueryHardware = %+v, want both true", f)
	}
	if f := featuresFromDriver(driver.GPUFeatures{RayQueryHardware: true}); f.RayQuery || f.RayQueryHardware {
		t.Fatalf("featuresFromDriver with RayQueryHardware alone = %+v, want both false", f)
	}
	hwSim := NewSoftwareRendererWithFeatures(8, 8, FormatUndefined, Features{RayQuery: true, RayQueryHardware: true}).Device()
	if !hwSim.SupportsRayQuery() || !hwSim.SupportsHardwareRayQuery() {
		t.Fatal("device with RayQuery and RayQueryHardware should report SupportsHardwareRayQuery true")
	}
	inconsistent := NewSoftwareRendererWithFeatures(8, 8, FormatUndefined, Features{RayQueryHardware: true}).Device()
	if inconsistent.SupportsRayQuery() || inconsistent.SupportsHardwareRayQuery() {
		t.Fatal("device without RayQuery should report SupportsHardwareRayQuery false even if RayQueryHardware is set")
	}

	// Feature-disabled device reports false and rejects acceleration structure ops with ErrUnsupported.
	srNoRT := NewSoftwareRendererWithFeatures(8, 8, FormatUndefined, Features{Compute: true, StorageBuffers: true})
	noRT := srNoRT.Device()
	if noRT.Features().RayQuery || noRT.SupportsRayQuery() || noRT.Features().RayQueryHardware || noRT.SupportsHardwareRayQuery() {
		t.Fatal("device without RayQuery feature should report RayQuery and RayQueryHardware false")
	}
	vb, err := noRT.CreateBuffer(nil, BufferDesc{Usage: UsageVertex, Data: accelPackFloat32s(0, 0, 0, 1, 0, 0, 0, 1, 0)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	if _, err := noRT.CreateBLAS(nil, BLASDesc{
		Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3}},
	}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("CreateBLAS without RayQuery = %v, want ErrUnsupported", err)
	}
	if _, err := noRT.CreateTLAS(nil, TLASDesc{MaxInstances: 1}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("CreateTLAS without RayQuery = %v, want ErrUnsupported", err)
	}
	if _, err := noRT.CreateBindGroupLayout(nil, []BindGroupLayoutEntry{
		{Binding: 0, Visibility: StageCompute, Type: BindingAccelerationStructure},
	}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("CreateBindGroupLayout(BindingAccelerationStructure) without RayQuery = %v, want ErrUnsupported", err)
	}
	if _, err := noRT.CreateBindGroupLayout(nil, []BindGroupLayoutEntry{
		{Binding: 0, Visibility: StageVertex | StageFragment, Type: BindingAccelerationStructure},
	}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("CreateBindGroupLayout(BindingAccelerationStructure, render stages) without RayQuery = %v, want ErrUnsupported", err)
	}
	enc := noRT.BeginEncoder()
	if err := enc.BuildBLAS(nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("BuildBLAS without RayQuery = %v, want ErrUnsupported", err)
	}
	if err := enc.BuildTLAS(nil, nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("BuildTLAS without RayQuery = %v, want ErrUnsupported", err)
	}
}

func TestAccelValidationErrors(t *testing.T) {
	sr := NewSoftwareRenderer(8, 8, FormatUndefined)
	dev := sr.Device()
	other := NewSoftwareRenderer(8, 8, FormatUndefined).Device()

	triData := accelPackFloat32s(0, 0, 0, 1, 0, 0, 0, 1, 0)
	vb, err := dev.CreateBuffer(nil, BufferDesc{Usage: UsageVertex | UsageCopyDst, Data: triData})
	if err != nil {
		t.Fatalf("CreateBuffer vb: %v", err)
	}
	ub, err := dev.CreateBuffer(nil, BufferDesc{Usage: UsageUniform, Data: triData})
	if err != nil {
		t.Fatalf("CreateBuffer ub: %v", err)
	}
	ib, err := dev.CreateBuffer(nil, BufferDesc{Usage: UsageIndex, Data: accelPackUint16s(0, 1, 2)})
	if err != nil {
		t.Fatalf("CreateBuffer ib: %v", err)
	}
	otherVB, err := other.CreateBuffer(nil, BufferDesc{Usage: UsageVertex, Data: triData})
	if err != nil {
		t.Fatalf("CreateBuffer otherVB: %v", err)
	}

	// BLAS creation validation cases.
	badBLAS := []struct {
		name string
		desc BLASDesc
	}{
		{"empty geometries", BLASDesc{}},
		{"mutually exclusive flags", BLASDesc{Flags: AccelBuildPreferFastTrace | AccelBuildPreferFastBuild, Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3}}}},
		{"unknown build flag", BLASDesc{Flags: AccelBuildFlags(1 << 20), Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3}}}},
		{"unknown geom flag", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3, Flags: AccelGeometryFlags(1 << 20)}}}},
		{"nil vertex buffer", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexCount: 3}}}},
		{"other device vertex buffer", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: otherVB, VertexCount: 3}}}},
		{"invalid vertex buffer usage", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: ub, VertexCount: 3}}}},
		{"unsupported vertex format", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexFormat: VertexUint32, VertexCount: 3}}}},
		{"stride smaller than format", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexFormat: VertexFloat32x3, VertexStride: 8, VertexCount: 3}}}},
		{"stride misaligned", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexFormat: VertexFloat32x3, VertexStride: 14, VertexCount: 3}}}},
		{"zero vertex count", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 0}}}},
		{"non-indexed count not multiple of 3", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 2}}}},
		{"vertex offset misaligned", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexOffset: 2, VertexCount: 3}}}},
		{"vertex range exceeds buffer", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexOffset: 12, VertexCount: 3}}}},
		{"index count without index buffer", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3, IndexCount: 3}}}},
		{"invalid index buffer usage", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3, IndexBuffer: ub, IndexFormat: IndexUint16, IndexCount: 3}}}},
		{"index count not multiple of 3", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3, IndexBuffer: ib, IndexFormat: IndexUint16, IndexCount: 2}}}},
		{"index offset misaligned", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3, IndexBuffer: ib, IndexFormat: IndexUint16, IndexOffset: 1, IndexCount: 3}}}},
		{"index range exceeds buffer", BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3, IndexBuffer: ib, IndexFormat: IndexUint16, IndexOffset: 2, IndexCount: 3}}}},
	}
	for _, tc := range badBLAS {
		if _, err := dev.CreateBLAS(nil, tc.desc); !errors.Is(err, ErrInvalidDescriptor) {
			t.Errorf("CreateBLAS(%s) = %v, want ErrInvalidDescriptor", tc.name, err)
		}
	}

	// Limit checks on BLAS & TLAS.
	origMaxGeoms := dev.limits.MaxBLASGeometries
	dev.limits.MaxBLASGeometries = 1
	if _, err := dev.CreateBLAS(nil, BLASDesc{Geometries: []BLASTriangleGeometry{
		{VertexBuffer: vb, VertexCount: 3},
		{VertexBuffer: vb, VertexCount: 3},
	}}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("CreateBLAS over MaxBLASGeometries = %v, want ErrInvalidDescriptor", err)
	}
	dev.limits.MaxBLASGeometries = origMaxGeoms

	origMaxTris := dev.limits.MaxBLASTriangles
	dev.limits.MaxBLASTriangles = 1
	if _, err := dev.CreateBLAS(nil, BLASDesc{Geometries: []BLASTriangleGeometry{
		{VertexBuffer: vb, VertexCount: 3},
		{VertexBuffer: vb, VertexCount: 3},
	}}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("CreateBLAS over MaxBLASTriangles = %v, want ErrInvalidDescriptor", err)
	}
	dev.limits.MaxBLASTriangles = origMaxTris

	if _, err := dev.CreateTLAS(nil, TLASDesc{Flags: AccelBuildPreferFastTrace | AccelBuildPreferFastBuild, MaxInstances: 1}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("CreateTLAS mutually exclusive flags = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := dev.CreateTLAS(nil, TLASDesc{MaxInstances: dev.limits.MaxTLASInstances + 1}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("CreateTLAS over MaxTLASInstances = %v, want ErrInvalidDescriptor", err)
	}

	// Refit without AllowUpdate fails synchronously on Encoder.
	staticBLAS, err := dev.CreateBLAS(nil, BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3}}})
	if err != nil {
		t.Fatalf("CreateBLAS static: %v", err)
	}
	staticTLAS, err := dev.CreateTLAS(nil, TLASDesc{MaxInstances: 1})
	if err != nil {
		t.Fatalf("CreateTLAS static: %v", err)
	}
	enc := dev.BeginEncoder()
	if err := enc.RefitBLAS(staticBLAS); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("RefitBLAS without AllowUpdate = %v, want ErrInvalidDescriptor", err)
	}
	if err := enc.RefitTLAS(staticTLAS, nil); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("RefitTLAS without AllowUpdate = %v, want ErrInvalidDescriptor", err)
	}

	// TLAS instance validation: destroyed BLAS, CustomIndex > 24-bit, conflicting opacity flags, NaN transform, over MaxInstances.
	deadBLAS, err := dev.CreateBLAS(nil, BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3}}})
	if err != nil {
		t.Fatalf("CreateBLAS dead: %v", err)
	}
	_ = deadBLAS.Close()
	if deadBLAS.Valid() {
		t.Fatal("closed BLAS should not report Valid()")
	}
	if err := enc.BuildBLAS(deadBLAS); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("BuildBLAS on closed BLAS = %v, want ErrInvalidDescriptor", err)
	}
	if err := enc.BuildTLAS(staticTLAS, []TLASInstance{{BLAS: deadBLAS, Transform: IdentityTransform(), Mask: 0xFF}}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("BuildTLAS with destroyed BLAS = %v, want ErrInvalidDescriptor", err)
	}
	if err := enc.BuildTLAS(staticTLAS, []TLASInstance{{BLAS: staticBLAS, Transform: IdentityTransform(), CustomIndex: 0x01000000, Mask: 0xFF}}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("BuildTLAS with 25-bit CustomIndex = %v, want ErrInvalidDescriptor", err)
	}
	if err := enc.BuildTLAS(staticTLAS, []TLASInstance{{BLAS: staticBLAS, Transform: IdentityTransform(), Mask: 0xFF, Flags: AccelInstanceForceOpaque | AccelInstanceForceNonOpaque}}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("BuildTLAS with conflicting opacity flags = %v, want ErrInvalidDescriptor", err)
	}
	nanMat := IdentityTransform()
	nanMat[0][3] = float32(math.NaN())
	if err := enc.BuildTLAS(staticTLAS, []TLASInstance{{BLAS: staticBLAS, Transform: nanMat, Mask: 0xFF}}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("BuildTLAS with NaN transform = %v, want ErrInvalidDescriptor", err)
	}
	if err := enc.BuildTLAS(staticTLAS, []TLASInstance{
		{BLAS: staticBLAS, Transform: IdentityTransform(), Mask: 0xFF},
		{BLAS: staticBLAS, Transform: IdentityTransform(), Mask: 0xFF},
	}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("BuildTLAS over MaxInstances = %v, want ErrInvalidDescriptor", err)
	}

	// Closed vertex buffer after BLAS creation fails BuildBLAS.
	tempVB, err := dev.CreateBuffer(nil, BufferDesc{Usage: UsageVertex, Data: triData})
	if err != nil {
		t.Fatalf("CreateBuffer tempVB: %v", err)
	}
	tempBLAS, err := dev.CreateBLAS(nil, BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: tempVB, VertexCount: 3}}})
	if err != nil {
		t.Fatalf("CreateBLAS tempBLAS: %v", err)
	}
	_ = tempVB.Close()
	if err := enc.BuildBLAS(tempBLAS); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("BuildBLAS after closing vertex buffer = %v, want ErrInvalidDescriptor", err)
	}

	// BindGroupLayout & BindGroup validation for BindingAccelerationStructure.
	if _, err := dev.CreateBindGroupLayout(nil, []BindGroupLayoutEntry{
		{Binding: 0, Visibility: StageCompute, Type: BindingAccelerationStructure, HasDynamicOffset: true},
	}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("BindGroupLayout(BindingAccelerationStructure, HasDynamicOffset) = %v, want ErrInvalidDescriptor", err)
	}
	bgl, err := dev.CreateBindGroupLayout(nil, []BindGroupLayoutEntry{
		{Binding: 0, Visibility: StageCompute, Type: BindingAccelerationStructure},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayout(BindingAccelerationStructure): %v", err)
	}
	if _, err := dev.CreateBindGroupLayout(nil, []BindGroupLayoutEntry{
		{Binding: 0, Visibility: StageVertex | StageFragment, Type: BindingAccelerationStructure},
	}); err != nil {
		t.Fatalf("CreateBindGroupLayout(BindingAccelerationStructure, render stages): %v", err)
	}
	if _, err := dev.CreateBindGroup(nil, bgl, []BindGroupEntry{{Binding: 0}}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("CreateBindGroup with nil TLAS = %v, want ErrInvalidDescriptor", err)
	}
	deadTLAS, err := dev.CreateTLAS(nil, TLASDesc{MaxInstances: 1})
	if err != nil {
		t.Fatalf("CreateTLAS dead: %v", err)
	}
	_ = deadTLAS.Close()
	if _, err := dev.CreateBindGroup(nil, bgl, []BindGroupEntry{{Binding: 0, TLAS: deadTLAS}}); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("CreateBindGroup with closed TLAS = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := dev.CreateBindGroup(nil, bgl, []BindGroupEntry{{Binding: 0, TLAS: staticTLAS}}); err != nil {
		t.Errorf("CreateBindGroup with live TLAS failed: %v", err)
	}

	// Finished encoder and nil frame reject BuildBLAS/BuildTLAS cleanly.
	_ = enc.Finish()
	if err := enc.BuildBLAS(staticBLAS); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("BuildBLAS on finished encoder = %v, want ErrInvalidDescriptor", err)
	}
	var nilFrame *Frame
	if err := nilFrame.BuildBLAS(staticBLAS); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("nil Frame.BuildBLAS = %v, want ErrInvalidDescriptor", err)
	}
	if err := nilFrame.RefitBLAS(staticBLAS); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("nil Frame.RefitBLAS = %v, want ErrInvalidDescriptor", err)
	}
	if err := nilFrame.BuildTLAS(staticTLAS, nil); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("nil Frame.BuildTLAS = %v, want ErrInvalidDescriptor", err)
	}
	if err := nilFrame.RefitTLAS(staticTLAS, nil); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("nil Frame.RefitTLAS = %v, want ErrInvalidDescriptor", err)
	}
}

func TestAccelEndToEndBuildRefitAndTrace(t *testing.T) {
	sr := NewSoftwareRenderer(8, 8, FormatUndefined)
	dev := sr.Device()

	vb, err := dev.CreateBuffer(nil, BufferDesc{
		Label: "tri-vb",
		Usage: UsageVertex | UsageCopyDst,
		Data:  accelPackFloat32s(0, 0, 0, 2, 0, 0, 0, 2, 0),
	})
	if err != nil {
		t.Fatalf("CreateBuffer vb: %v", err)
	}
	ib, err := dev.CreateBuffer(nil, BufferDesc{
		Label: "tri-ib",
		Usage: UsageIndex,
		Data:  accelPackUint16s(0, 1, 2),
	})
	if err != nil {
		t.Fatalf("CreateBuffer ib: %v", err)
	}

	blas, err := dev.CreateBLAS(nil, BLASDesc{
		Label: "mesh-blas",
		Flags: AccelBuildAllowUpdate | AccelBuildPreferFastTrace,
		Geometries: []BLASTriangleGeometry{{
			VertexBuffer: vb,
			VertexFormat: VertexFloat32x3,
			VertexCount:  3,
			IndexBuffer:  ib,
			IndexFormat:  IndexUint16,
			IndexCount:   3,
			Flags:        AccelGeometryOpaque,
		}},
	})
	if err != nil {
		t.Fatalf("CreateBLAS: %v", err)
	}
	tlas, err := dev.CreateTLAS(nil, TLASDesc{
		Label:        "scene-tlas",
		Flags:        AccelBuildAllowUpdate,
		MaxInstances: 2,
	})
	if err != nil {
		t.Fatalf("CreateTLAS: %v", err)
	}
	if tlas.MaxInstances() != 2 || tlas.Flags() != AccelBuildAllowUpdate {
		t.Fatalf("unexpected TLAS metadata: max=%d flags=%v", tlas.MaxInstances(), tlas.Flags())
	}

	// Build via Frame convenience methods.
	frame := dev.BeginFrame(time.Now())
	if err := frame.BuildBLAS(blas); err != nil {
		t.Fatalf("frame.BuildBLAS: %v", err)
	}
	inst0 := TLASInstance{
		BLAS:        blas,
		Transform:   IdentityTransform(),
		CustomIndex: 11,
		Mask:        0x01,
	}
	inst1 := TLASInstance{
		BLAS: blas,
		Transform: [3][4]float32{
			{1, 0, 0, 0},
			{0, 1, 0, 0},
			{0, 0, 1, -3},
		},
		CustomIndex: 22,
		Mask:        0x02,
		Flags:       AccelInstanceForceNonOpaque,
	}
	if err := frame.BuildTLAS(tlas, []TLASInstance{inst0, inst1}); err != nil {
		t.Fatalf("frame.BuildTLAS: %v", err)
	}
	frame.End()
	if err := sr.LastError(); err != nil {
		t.Fatalf("LastError after build: %v", err)
	}
	if got := sr.ResourceLabel(blas.ID()); got != debugLabel("mesh-blas") {
		t.Fatalf("BLAS ResourceLabel = %q, want %q", got, debugLabel("mesh-blas"))
	}
	if got := sr.ResourceLabel(tlas.ID()); got != debugLabel("scene-tlas") {
		t.Fatalf("TLAS ResourceLabel = %q, want %q", got, debugLabel("scene-tlas"))
	}

	// Verify closest-hit hits inst0 (z=0, t=5).
	hit, ok := sr.soft.TraceRay(driver.GPUID(tlas.ID()), driver.GPURayDesc{
		CullMask: 0xFF, TMin: 0.01, TMax: 20,
		Origin: [3]float32{0.5, 0.5, 5}, Direction: [3]float32{0, 0, -1},
	}, nil)
	if !ok || hit.CustomIndex != 11 || !hit.FrontFace || !hit.Opaque || math.Abs(float64(hit.T-5)) > 1e-5 {
		t.Fatalf("initial trace = %+v (ok=%v), want custom 11 front opaque t=5", hit, ok)
	}

	// Mask 0x02 hits non-opaque inst1 (z=-3, t=8).
	hit, ok = sr.soft.TraceRay(driver.GPUID(tlas.ID()), driver.GPURayDesc{
		CullMask: 0x02, TMin: 0.01, TMax: 20,
		Origin: [3]float32{0.5, 0.5, 5}, Direction: [3]float32{0, 0, -1},
	}, nil)
	if !ok || hit.CustomIndex != 22 || hit.Opaque || math.Abs(float64(hit.T-8)) > 1e-5 {
		t.Fatalf("mask 0x02 trace = %+v (ok=%v), want custom 22 non-opaque t=8", hit, ok)
	}

	// Update vertices via WriteBuffer and translate inst0 via RefitBLAS + RefitTLAS.
	dev.WriteBuffer(vb, 0, accelPackFloat32s(4, 0, 0, 6, 0, 0, 4, 2, 0))
	inst0.Transform = [3][4]float32{
		{1, 0, 0, 0},
		{0, 1, 0, 3},
		{0, 0, 1, 0},
	}
	enc := dev.BeginEncoder()
	if err := enc.RefitBLAS(blas); err != nil {
		t.Fatalf("RefitBLAS: %v", err)
	}
	if err := enc.RefitTLAS(tlas, []TLASInstance{inst0, inst1}); err != nil {
		t.Fatalf("RefitTLAS: %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("LastError after refit: %v", err)
	}

	// Old location (0.5, 0.5) misses; new location (4.5, 3.5) hits inst0.
	if _, ok := sr.soft.TraceRay(driver.GPUID(tlas.ID()), driver.GPURayDesc{
		CullMask: 0x01, TMin: 0.01, TMax: 20,
		Origin: [3]float32{0.5, 0.5, 5}, Direction: [3]float32{0, 0, -1},
	}, nil); ok {
		t.Fatal("expected miss at old location after refit")
	}
	hit, ok = sr.soft.TraceRay(driver.GPUID(tlas.ID()), driver.GPURayDesc{
		CullMask: 0x01, TMin: 0.01, TMax: 20,
		Origin: [3]float32{4.5, 3.5, 5}, Direction: [3]float32{0, 0, -1},
	}, nil)
	if !ok || hit.CustomIndex != 11 {
		t.Fatalf("refitted trace = %+v (ok=%v), want custom 11", hit, ok)
	}

	// Device loss invalidates BLAS, TLAS, and any BindGroup referencing TLAS.
	bgl, err := dev.CreateBindGroupLayoutDesc(nil, BindGroupLayoutDesc{
		Retained: true,
		Entries:  []BindGroupLayoutEntry{{Binding: 0, Visibility: StageCompute, Type: BindingAccelerationStructure}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	bg, err := dev.CreateBindGroup(nil, bgl, []BindGroupEntry{{Binding: 0, TLAS: tlas}})
	if err != nil {
		t.Fatalf("CreateBindGroup: %v", err)
	}
	dev.invalidate(LostReset, "simulated reset")
	if blas.Valid() || tlas.Valid() || bg.Valid() {
		t.Fatalf("expected BLAS/TLAS/BG invalid after device loss: blas=%v tlas=%v bg=%v", blas.Valid(), tlas.Valid(), bg.Valid())
	}
	if _, err := dev.CreateBLAS(nil, BLASDesc{Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3}}}); !errors.Is(err, ErrDeviceLost) {
		t.Errorf("CreateBLAS on lost device = %v, want ErrDeviceLost", err)
	}
	if _, err := dev.CreateTLAS(nil, TLASDesc{MaxInstances: 1}); !errors.Is(err, ErrDeviceLost) {
		t.Errorf("CreateTLAS on lost device = %v, want ErrDeviceLost", err)
	}
}

func TestAccelMultiCommandBufferOrdering(t *testing.T) {
	sr := NewSoftwareRenderer(8, 8, FormatUndefined)
	dev := sr.Device()

	vb, err := dev.CreateBuffer(nil, BufferDesc{Size: 36, Usage: UsageVertex | UsageCopyDst})
	if err != nil {
		t.Fatalf("CreateBuffer vb: %v", err)
	}
	stage1, err := dev.CreateBuffer(nil, BufferDesc{
		Usage: UsageCopySrc,
		Data:  accelPackFloat32s(0, 0, 0, 1, 0, 0, 0, 1, 0),
	})
	if err != nil {
		t.Fatalf("CreateBuffer stage1: %v", err)
	}
	stage2, err := dev.CreateBuffer(nil, BufferDesc{
		Usage: UsageCopySrc,
		Data:  accelPackFloat32s(8, 0, 0, 9, 0, 0, 8, 1, 0),
	})
	if err != nil {
		t.Fatalf("CreateBuffer stage2: %v", err)
	}
	blas, err := dev.CreateBLAS(nil, BLASDesc{
		Flags:      AccelBuildAllowUpdate,
		Geometries: []BLASTriangleGeometry{{VertexBuffer: vb, VertexCount: 3, Flags: AccelGeometryOpaque}},
	})
	if err != nil {
		t.Fatalf("CreateBLAS: %v", err)
	}
	tlas, err := dev.CreateTLAS(nil, TLASDesc{Flags: AccelBuildAllowUpdate, MaxInstances: 1})
	if err != nil {
		t.Fatalf("CreateTLAS: %v", err)
	}

	// Command buffer 1 copies stage1 -> vb, builds BLAS + TLAS.
	enc1 := dev.BeginEncoder()
	enc1.CopyBufferToBuffer(stage1, 0, vb, 0, 36)
	if err := enc1.BuildBLAS(blas); err != nil {
		t.Fatalf("enc1.BuildBLAS: %v", err)
	}
	if err := enc1.BuildTLAS(tlas, []TLASInstance{{BLAS: blas, Transform: IdentityTransform(), Mask: 0xFF}}); err != nil {
		t.Fatalf("enc1.BuildTLAS: %v", err)
	}
	cb1 := enc1.Finish()

	// Command buffer 2 copies stage2 -> vb, refits BLAS + TLAS.
	enc2 := dev.BeginEncoder()
	enc2.CopyBufferToBuffer(stage2, 0, vb, 0, 36)
	if err := enc2.RefitBLAS(blas); err != nil {
		t.Fatalf("enc2.RefitBLAS: %v", err)
	}
	if err := enc2.RefitTLAS(tlas, []TLASInstance{{BLAS: blas, Transform: IdentityTransform(), CustomIndex: 9, Mask: 0xFF}}); err != nil {
		t.Fatalf("enc2.RefitTLAS: %v", err)
	}
	cb2 := enc2.Finish()

	dev.Submit(cb1, cb2)
	if err := sr.LastError(); err != nil {
		t.Fatalf("LastError after multi-CB submit: %v", err)
	}

	if _, ok := sr.soft.TraceRay(driver.GPUID(tlas.ID()), driver.GPURayDesc{
		CullMask: 0xFF, TMin: 0, TMax: 10, Origin: [3]float32{0.2, 0.2, 2}, Direction: [3]float32{0, 0, -1},
	}, nil); ok {
		t.Fatal("expected miss at stage1 position after cb2 refit")
	}
	hit, ok := sr.soft.TraceRay(driver.GPUID(tlas.ID()), driver.GPURayDesc{
		CullMask: 0xFF, TMin: 0, TMax: 10, Origin: [3]float32{8.2, 0.2, 2}, Direction: [3]float32{0, 0, -1},
	}, nil)
	if !ok || hit.CustomIndex != 9 {
		t.Fatalf("stage2 refit hit = %+v (ok=%v), want custom 9", hit, ok)
	}
}
