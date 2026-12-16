package gpu_test

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/internal/driver"
)

// layerWGSL draws a texture on a quad placed by an affine transform, times a tint that carries its alpha, as a compositor of cached layers does.
const layerWGSL = `
struct Layer {
	xform: vec4<f32>,
	offset: vec4<f32>,
	tint: vec4<f32>,
}

@group(0) @binding(0) var<uniform> layer: Layer;
@group(0) @binding(1) var tex: texture_2d<f32>;
@group(0) @binding(2) var samp: sampler;

struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@location(0) corner: vec2<f32>) -> VertexOut {
	var out: VertexOut;
	let p = vec2<f32>(layer.xform.x * corner.x + layer.xform.z * corner.y, layer.xform.y * corner.x + layer.xform.w * corner.y) + layer.offset.xy;
	out.pos = vec4<f32>(p, 0.0, 1.0);
	out.uv = corner;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return textureSample(tex, samp, in.uv) * layer.tint;
}
`

// compositor draws textured layers into an offscreen target with premultiplied source-over blending.
type compositor struct {
	dev    *gpu.Device
	target *gpu.RenderTarget
	layout *gpu.BindGroupLayout
	pipe   *gpu.Pipeline
	samp   *gpu.Sampler
	quad   *gpu.Buffer
}

func newCompositor(t testing.TB, dev *gpu.Device, width, height int) *compositor {
	t.Helper()
	c := &compositor{dev: dev}
	var err error
	if c.target, err = dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Width: uint32(width), Height: uint32(height), ColorFormat: gpu.FormatRGBA8Unorm}); err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	if c.layout, err = dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
		{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
	}); err != nil {
		t.Fatalf("CreateBindGroupLayout: %v", err)
	}
	mod := gpu.MustCompileWGSL(layerWGSL)
	if c.pipe, err = dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:  []*gpu.BindGroupLayout{c.layout},
		VertexBuffers: []gpu.VertexBufferLayout{{
			Stride:     2 * 4,
			Attributes: []gpu.VertexAttribute{{Location: 0, Format: gpu.VertexFloat32x2}},
		}},
		Targets: []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, Blend: gpu.BlendPremultipliedAlpha()}},
	}); err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	if c.samp, err = dev.CreateSampler(nil, gpu.SamplerDesc{MinFilter: gpu.FilterLinear, MagFilter: gpu.FilterLinear}); err != nil {
		t.Fatalf("CreateSampler: %v", err)
	}
	if c.quad, err = dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: packFloat32s(0, 0, 1, 0, 1, 1, 0, 0, 1, 1, 0, 1)}); err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	return c
}

// compositeLayer is a texture placed in clip space: its unit square maps to (x0, y0)-(x1, y1), tinted by alpha.
type compositeLayer struct {
	tex            *gpu.Texture
	x0, y0, x1, y1 float32
	alpha          float32
}

func (c *compositor) bind(t testing.TB, l compositeLayer) *gpu.BindGroup {
	t.Helper()
	a := l.alpha
	uniforms, err := c.dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform, Data: packFloat32s(
		l.x1-l.x0, 0, 0, l.y1-l.y0,
		l.x0, l.y0, 0, 0,
		a, a, a, a,
	)})
	if err != nil {
		t.Fatalf("CreateBuffer uniforms: %v", err)
	}
	g, err := c.dev.CreateBindGroup(nil, c.layout, []gpu.BindGroupEntry{{Binding: 0, Buffer: uniforms}, {Binding: 1, Texture: l.tex}, {Binding: 2, Sampler: c.samp}})
	if err != nil {
		t.Fatalf("CreateBindGroup: %v", err)
	}
	return g
}

func (c *compositor) draw(groups []*gpu.BindGroup) {
	enc := c.dev.BeginEncoder()
	p := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{Texture: c.target.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	p.SetPipeline(c.pipe)
	p.SetVertexBuffer(0, c.quad, 0)
	for _, g := range groups {
		p.SetBindGroup(0, g)
		p.Draw(6, 0)
	}
	p.End()
	c.dev.Submit(enc.Finish())
}

func solidTexture(t testing.TB, dev *gpu.Device, size int, c color.RGBA) *gpu.Texture {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	tex, err := dev.CreateTextureFromImage(nil, core.ImageSource{Pixels: img}, gpu.TextureDesc{Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst})
	if err != nil {
		t.Fatalf("CreateTextureFromImage: %v", err)
	}
	return tex
}

// compositeScene draws an opaque red layer over the left half and a blue one at half alpha over the right three quarters of a 64 by 48 target, and reads it back, waiting with wait.
func compositeScene(t testing.TB, dev *gpu.Device, wait func()) []byte {
	t.Helper()
	c := newCompositor(t, dev, 64, 48)
	red := solidTexture(t, dev, 8, color.RGBA{255, 0, 0, 255})
	blue := solidTexture(t, dev, 8, color.RGBA{0, 0, 255, 255})
	c.draw([]*gpu.BindGroup{
		c.bind(t, compositeLayer{tex: red, x0: -1, y0: -1, x1: 0, y1: 1, alpha: 1}),
		c.bind(t, compositeLayer{tex: blue, x0: -0.5, y0: -1, x1: 1, y1: 1, alpha: 0.5}),
	})
	var (
		pixels []byte
		err    error
	)
	dev.ReadTexture(c.target.Color, gpu.TextureRegion{}, func(rgba []byte, e error) { pixels, err = rgba, e })
	wait()
	if err != nil {
		t.Fatalf("ReadTexture: %v", err)
	}
	if len(pixels) != 64*48*4 {
		t.Fatalf("ReadTexture read %d bytes, want %d", len(pixels), 64*48*4)
	}
	return pixels
}

func newHardwareRenderer(t testing.TB, width, height int) *gpu.HardwareRenderer {
	t.Helper()
	r, err := gpu.NewHardwareRenderer(width, height, gpu.FormatUndefined)
	if errors.Is(err, gpu.ErrUnsupported) {
		t.Skipf("no hardware GPU: %v", err)
	}
	if err != nil {
		t.Fatalf("NewHardwareRenderer: %v", err)
	}
	t.Cleanup(r.Close)
	return r
}

func TestHardwareRendererCompositesOffscreenLikeSoftware(t *testing.T) {
	r := newHardwareRenderer(t, 16, 16)
	got := compositeScene(t, r.Device(), r.WaitIdle)
	if err := r.LastError(); err != nil {
		t.Fatalf("LastError: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	want := compositeScene(t, sr.Device(), func() {})

	at := func(px []byte, x, y int) color.RGBA {
		i := (y*64 + x) * 4
		return color.RGBA{px[i], px[i+1], px[i+2], px[i+3]}
	}
	near := func(a, b color.RGBA) bool {
		d := func(x, y uint8) bool { return x-y <= 2 || y-x <= 2 }
		return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
	}
	for _, p := range []struct {
		x, y int
		want color.RGBA
	}{
		{4, 24, color.RGBA{255, 0, 0, 255}},    // red alone
		{24, 24, color.RGBA{128, 0, 128, 255}}, // blue at half alpha over red
		{56, 24, color.RGBA{0, 0, 128, 128}},   // blue at half alpha over nothing
	} {
		if g := at(got, p.x, p.y); !near(g, p.want) {
			t.Errorf("hardware pixel (%d, %d) = %v, want %v", p.x, p.y, g, p.want)
		}
		if s := at(want, p.x, p.y); !near(s, p.want) {
			t.Errorf("software pixel (%d, %d) = %v, want %v", p.x, p.y, s, p.want)
		}
	}
}

func TestHardwareRendererSurfaceImage(t *testing.T) {
	r := newHardwareRenderer(t, 8, 4)
	dev := r.Device()
	if w, h := dev.SurfaceSize(); w != 8 || h != 4 {
		t.Fatalf("SurfaceSize = %dx%d, want 8x4", w, h)
	}
	if adapter := dev.Capabilities().Adapter; adapter.Description == "" || dev.Adapter() != adapter {
		t.Errorf("hardware renderer Adapter = %+v (dev=%+v), want non-empty Description", adapter, dev.Adapter())
	}
	if api := dev.Adapter().API; !hardwareAPIMatches(api) {
		t.Errorf("hardware renderer Adapter.API = %q, want %q", api, hardwareAPI())
	}
	enc := dev.BeginEncoder()
	p := enc.BeginRenderPass(gpu.RenderPassDesc{})
	p.ClearColor(core.RGB(0x336699))
	p.End()
	dev.Submit(enc.Finish())
	img, err := r.Image()
	if err != nil {
		t.Fatalf("Image: %v", err)
	}
	if got := img.RGBAAt(5, 2); got != (color.RGBA{0x33, 0x66, 0x99, 0xff}) {
		t.Errorf("surface pixel = %v, want {51 102 153 255}", got)
	}
}

func TestHardwareRendererPerGoroutine(t *testing.T) {
	newHardwareRenderer(t, 1, 1) // skips without a hardware GPU
	var wg sync.WaitGroup
	results := make([][]byte, 3)
	for i := range results {
		wg.Go(func() {
			r, err := gpu.NewHardwareRenderer(16, 16, gpu.FormatUndefined)
			if err != nil {
				t.Errorf("NewHardwareRenderer: %v", err)
				return
			}
			defer r.Close()
			results[i] = compositeScene(t, r.Device(), r.WaitIdle)
		})
	}
	wg.Wait()
	for i := 1; i < len(results); i++ {
		if string(results[i]) != string(results[0]) {
			t.Errorf("renderer %d drew differently from renderer 0", i)
		}
	}
}

func TestHardwareRendererClose(t *testing.T) {
	r := newHardwareRenderer(t, 4, 4)
	dev := r.Device()
	tex := solidTexture(t, dev, 4, color.RGBA{1, 2, 3, 4})
	var got []byte
	dev.ReadTexture(tex, gpu.TextureRegion{}, func(rgba []byte, err error) { got = rgba })
	r.Close()
	if len(got) != 4*4*4 || got[0] != 1 || got[1] != 2 || got[2] != 3 || got[3] != 4 {
		t.Errorf("readback pending at Close = %v, want the texture's pixels", got[:min(len(got), 4)])
	}
	r.Close()
	if !dev.IsLost() {
		t.Error("the device of a closed renderer is not lost")
	}
	var err error
	dev.ReadTexture(tex, gpu.TextureRegion{}, func(_ []byte, e error) { err = e })
	if !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("ReadTexture after Close = %v, want ErrDeviceLost", err)
	}
}

func TestNewHardwareRendererRejectsBadSizes(t *testing.T) {
	if _, err := gpu.NewHardwareRenderer(0, 4, gpu.FormatUndefined); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Errorf("NewHardwareRenderer(0, 4) = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := gpu.NewHardwareRenderer(4, 4, gpu.FormatRGBA8Unorm); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Errorf("NewHardwareRenderer with a color depth format = %v, want ErrInvalidDescriptor", err)
	}
}

// BenchmarkHardwareRendererComposite composites 30 layers of 1440 by 1440 pixels into a 1080 by 1512 frame and reads it back, a video frame of cached layers.
func BenchmarkHardwareRendererComposite(b *testing.B) {
	const width, height = 1080, 1512
	r := newHardwareRenderer(b, width, height)
	dev := r.Device()
	c := newCompositor(b, dev, width, height)
	var groups []*gpu.BindGroup
	for i := range 30 {
		tex := solidTexture(b, dev, 1440, color.RGBA{uint8(i * 8), 64, 128, 255})
		f := float32(i) / 30
		groups = append(groups, c.bind(b, compositeLayer{tex: tex, x0: -1 + f, y0: -1, x1: 0.5 + f, y1: 1 - f, alpha: 0.5}))
	}
	r.WaitIdle()
	var pixels []byte
	for b.Loop() {
		c.draw(groups)
		dev.ReadTexture(c.target.Color, gpu.TextureRegion{}, func(rgba []byte, err error) { pixels = rgba })
		r.WaitIdle()
	}
	if len(pixels) != width*height*4 {
		b.Fatalf("read %d bytes, want %d", len(pixels), width*height*4)
	}
	if err := r.LastError(); err != nil {
		b.Fatal(err)
	}
}

func checkCopyOrderOnDevice(t *testing.T, dev *gpu.Device, wait func()) {
	t.Helper()
	const size = 8
	c := newCompositor(t, dev, size, size)

	readPixel := func(tex *gpu.Texture, x, y int) color.RGBA {
		t.Helper()
		var (
			px  []byte
			err error
		)
		dev.ReadTexture(tex, gpu.TextureRegion{}, func(rgba []byte, e error) { px, err = rgba, e })
		wait()
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		if len(px) < ((y*size)+x+1)*4 {
			t.Fatalf("ReadTexture returned %d bytes", len(px))
		}
		i := (y*size + x) * 4
		return color.RGBA{px[i], px[i+1], px[i+2], px[i+3]}
	}
	assertNear := func(name string, got, want color.RGBA) {
		t.Helper()
		near := func(a, b uint8) bool { return a-b <= 2 || b-a <= 2 }
		if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) || !near(got.A, want.A) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	newTex := func(usage gpu.TextureUsage) *gpu.Texture {
		t.Helper()
		tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Width:  size,
			Height: size,
			Format: gpu.FormatRGBA8Unorm,
			Usage:  usage,
		})
		if err != nil {
			t.Fatalf("CreateTexture: %v", err)
		}
		return tex
	}
	layerData := func(r, g, b, a float32) []byte {
		return packFloat32s(
			2, 0, 0, 2,
			-1, -1, 0, 0,
			r, g, b, a,
		)
	}
	bindTexWithBuf := func(tex *gpu.Texture, buf *gpu.Buffer) *gpu.BindGroup {
		t.Helper()
		bg, err := dev.CreateBindGroup(nil, c.layout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: buf},
			{Binding: 1, Texture: tex},
			{Binding: 2, Sampler: c.samp},
		})
		if err != nil {
			t.Fatalf("CreateBindGroup: %v", err)
		}
		return bg
	}
	halfRedUniform, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform, Data: layerData(0.5, 1, 1, 1)})
	if err != nil {
		t.Fatalf("CreateBuffer halfRedUniform: %v", err)
	}
	identityUniform, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform, Data: layerData(1, 1, 1, 1)})
	if err != nil {
		t.Fatalf("CreateBuffer identityUniform: %v", err)
	}

	// 1. Single Encoder: Pass 1 (with small scissor) -> CopyTextureToTexture -> Pass 2 (samples snapshot) -> trailing CopyTextureToTexture.
	t.Run("EncoderPassCopyPassFinalCopy", func(t *testing.T) {
		colorTex := newTex(gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled)
		snapshotTex := newTex(gpu.TextureCopyDst | gpu.TextureSampled)
		outTex := newTex(gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled)
		finalCopyTex := newTex(gpu.TextureCopyDst | gpu.TextureSampled)
		bgSnap := bindTexWithBuf(snapshotTex, halfRedUniform)

		enc := dev.BeginEncoder()
		p1 := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    colorTex,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0xff0000),
			}},
		})
		// Leave a small scissor active at the end of Pass 1 to ensure CopyTextureToTexture is never scissor-clipped.
		p1.SetScissor(0, 0, 2, 2)
		p1.End()

		enc.CopyTextureToTexture(gpu.TextureCopy{Texture: colorTex}, gpu.TextureCopy{Texture: snapshotTex}, size, size, 1)

		p2 := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture: outTex,
				LoadOp:  gpu.LoadClear,
				StoreOp: gpu.StoreStore,
			}},
		})
		p2.SetPipeline(c.pipe)
		p2.SetVertexBuffer(0, c.quad, 0)
		p2.SetBindGroup(0, bgSnap)
		p2.Draw(6, 0)
		p2.End()

		enc.CopyTextureToTexture(gpu.TextureCopy{Texture: outTex}, gpu.TextureCopy{Texture: finalCopyTex}, size, size, 1)
		dev.Submit(enc.Finish())

		assertNear("snapshotTex(5,5)", readPixel(snapshotTex, 5, 5), color.RGBA{255, 0, 0, 255})
		assertNear("outTex(5,5)", readPixel(outTex, 5, 5), color.RGBA{128, 0, 0, 255})
		assertNear("finalCopyTex(5,5)", readPixel(finalCopyTex, 5, 5), color.RGBA{128, 0, 0, 255})
	})

	// 2. Single Frame: Pass 1 -> Frame.CopyTextureToTexture -> Pass 2 -> trailing Frame.CopyTextureToTexture.
	t.Run("FramePassCopyPassFinalCopy", func(t *testing.T) {
		colorTex := newTex(gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled)
		snapshotTex := newTex(gpu.TextureCopyDst | gpu.TextureSampled)
		outTex := newTex(gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled)
		finalCopyTex := newTex(gpu.TextureCopyDst | gpu.TextureSampled)
		bgSnap := bindTexWithBuf(snapshotTex, halfRedUniform)

		f := dev.BeginFrame(time.Now())
		p1 := f.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    colorTex,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0xff0000),
			}},
		})
		p1.End()
		f.CopyTextureToTexture(gpu.TextureCopy{Texture: colorTex}, gpu.TextureCopy{Texture: snapshotTex}, size, size, 1)

		p2 := f.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture: outTex,
				LoadOp:  gpu.LoadClear,
				StoreOp: gpu.StoreStore,
			}},
		})
		p2.SetPipeline(c.pipe)
		p2.SetVertexBuffer(0, c.quad, 0)
		p2.SetBindGroup(0, bgSnap)
		p2.Draw(6, 0)
		p2.End()
		f.CopyTextureToTexture(gpu.TextureCopy{Texture: outTex}, gpu.TextureCopy{Texture: finalCopyTex}, size, size, 1)
		dev.EndFrame(f)

		assertNear("frame snapshotTex", readPixel(snapshotTex, 4, 4), color.RGBA{255, 0, 0, 255})
		assertNear("frame outTex", readPixel(outTex, 4, 4), color.RGBA{128, 0, 0, 255})
		assertNear("frame finalCopyTex", readPixel(finalCopyTex, 4, 4), color.RGBA{128, 0, 0, 255})
	})

	// 3. Buffer copies before, between, and after passes (CopyBufferToTexture + CopyBufferToBuffer).
	t.Run("BufferCopiesBeforeBetweenAfterPasses", func(t *testing.T) {
		whitePixels := make([]byte, size*size*4)
		for i := range whitePixels {
			whitePixels[i] = 255
		}
		whiteBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageCopySrc, Data: whitePixels})
		if err != nil {
			t.Fatalf("CreateBuffer whiteBuf: %v", err)
		}
		whiteTex := newTex(gpu.TextureCopyDst | gpu.TextureSampled)
		greenData := layerData(0, 1, 0, 1)
		blueData := layerData(0, 0, 1, 1)
		greenSrc, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform | gpu.UsageCopySrc, Data: greenData})
		if err != nil {
			t.Fatalf("CreateBuffer greenSrc: %v", err)
		}
		blueSrc, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform | gpu.UsageCopySrc, Data: blueData})
		if err != nil {
			t.Fatalf("CreateBuffer blueSrc: %v", err)
		}
		dynUniform, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform | gpu.UsageCopyDst | gpu.UsageCopySrc, Size: uint64(len(greenData))})
		if err != nil {
			t.Fatalf("CreateBuffer dynUniform: %v", err)
		}
		trailingUniform, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform | gpu.UsageCopyDst, Size: uint64(len(greenData))})
		if err != nil {
			t.Fatalf("CreateBuffer trailingUniform: %v", err)
		}
		outA := newTex(gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled)
		outB := newTex(gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled)
		outC := newTex(gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled)
		bgDyn := bindTexWithBuf(whiteTex, dynUniform)
		bgTrailing := bindTexWithBuf(whiteTex, trailingUniform)

		enc := dev.BeginEncoder()
		enc.CopyBufferToTexture(gpu.BufferCopy{Buffer: whiteBuf, Layout: gpu.DataLayout{BytesPerRow: size * 4, RowsPerImage: size}}, gpu.TextureCopy{Texture: whiteTex}, size, size, 1)
		enc.CopyBufferToBuffer(greenSrc, 0, dynUniform, 0, uint64(len(greenData)))

		p0 := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: outA, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		})
		p0.SetPipeline(c.pipe)
		p0.SetVertexBuffer(0, c.quad, 0)
		p0.SetBindGroup(0, bgDyn)
		p0.Draw(6, 0)
		p0.End()

		enc.CopyBufferToBuffer(blueSrc, 0, dynUniform, 0, uint64(len(blueData)))

		p1 := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: outB, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		})
		p1.SetPipeline(c.pipe)
		p1.SetVertexBuffer(0, c.quad, 0)
		p1.SetBindGroup(0, bgDyn)
		p1.Draw(6, 0)
		p1.End()

		enc.CopyBufferToBuffer(dynUniform, 0, trailingUniform, 0, uint64(len(blueData)))
		dev.Submit(enc.Finish())

		// Verify trailingUniform received blueData after Pass 1 by drawing with it in a subsequent pass.
		enc2 := dev.BeginEncoder()
		p2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: outC, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		})
		p2.SetPipeline(c.pipe)
		p2.SetVertexBuffer(0, c.quad, 0)
		p2.SetBindGroup(0, bgTrailing)
		p2.Draw(6, 0)
		p2.End()
		dev.Submit(enc2.Finish())

		assertNear("outA (leading green copy)", readPixel(outA, 4, 4), color.RGBA{0, 255, 0, 255})
		assertNear("outB (between-pass blue copy)", readPixel(outB, 4, 4), color.RGBA{0, 0, 255, 255})
		assertNear("outC (trailing blue copy)", readPixel(outC, 4, 4), color.RGBA{0, 0, 255, 255})
	})

	// 4. Multi-CommandBuffer Submit: PassIndex offsets cleanly across command buffers.
	t.Run("MultiCommandBufferSubmit", func(t *testing.T) {
		texA := newTex(gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled)
		texB := newTex(gpu.TextureCopyDst | gpu.TextureCopySrc | gpu.TextureSampled)
		texC := newTex(gpu.TextureCopyDst | gpu.TextureSampled)
		texD := newTex(gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled)
		texE := newTex(gpu.TextureCopyDst | gpu.TextureSampled)
		bgC := bindTexWithBuf(texC, identityUniform)

		enc1 := dev.BeginEncoder()
		p0 := enc1.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    texA,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x00ffff),
			}},
		})
		p0.End()
		enc1.CopyTextureToTexture(gpu.TextureCopy{Texture: texA}, gpu.TextureCopy{Texture: texB}, size, size, 1)
		cb1 := enc1.Finish()

		enc2 := dev.BeginEncoder()
		enc2.CopyTextureToTexture(gpu.TextureCopy{Texture: texB}, gpu.TextureCopy{Texture: texC}, size, size, 1)
		p1 := enc2.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: texD, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		})
		p1.SetPipeline(c.pipe)
		p1.SetVertexBuffer(0, c.quad, 0)
		p1.SetBindGroup(0, bgC)
		p1.Draw(6, 0)
		p1.End()
		enc2.CopyTextureToTexture(gpu.TextureCopy{Texture: texD}, gpu.TextureCopy{Texture: texE}, size, size, 1)
		cb2 := enc2.Finish()

		dev.Submit(cb1, cb2)
		assertNear("multi-cb texE", readPixel(texE, 4, 4), color.RGBA{0, 255, 255, 255})
	})
}

func TestSoftwareRendererCopyOrderWithPasses(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	checkCopyOrderOnDevice(t, sr.Device(), func() {})
}

func TestHardwareRendererCopyOrderWithPasses(t *testing.T) {
	r := newHardwareRenderer(t, 16, 16)
	checkCopyOrderOnDevice(t, r.Device(), r.WaitIdle)
	if err := r.LastError(); err != nil {
		t.Fatalf("LastError: %v", err)
	}
}

func TestHardwareRendererPassTimings(t *testing.T) {
	r := newHardwareRenderer(t, 256, 256)
	dev := r.Device()
	if !dev.Capabilities().TimestampQueries || !dev.SupportsTimestampQueries() {
		t.Skip("hardware GPU device does not support timestamp queries")
	}

	const timingWGSL = `
@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> @builtin(position) vec4<f32> {
	let x = f32((vid & 1u) * 4u) - 1.0;
	let y = f32(((vid >> 1u) & 1u) * 4u) - 1.0;
	return vec4<f32>(x, y, 0.0, 1.0);
}

@fragment
fn fs_main(@builtin(position) pos: vec4<f32>) -> @location(0) vec4<f32> {
	var acc = pos.xy * 0.001;
	for (var i = 0; i < 64; i = i + 1) {
		acc = vec2<f32>(sin(acc.x + 0.1), cos(acc.y + 0.2));
	}
	return vec4<f32>(acc.x * 0.5 + 0.5, acc.y * 0.5 + 0.5, 0.25, 1.0);
}
`
	mod := gpu.MustCompileWGSL(timingWGSL)
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:    "timing-pipe",
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		// Blending prevents tile-based GPUs (TBDR HSR) from culling overdrawn fullscreen triangles.
		Targets: []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, Blend: gpu.BlendAdditive()}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	q, err := dev.CreateTimestampQuery(nil, "heavy-pass")
	if err != nil {
		t.Fatalf("CreateTimestampQuery: %v", err)
	}

	// Warm up shader compilation / first draw on an untimed frame.
	warmEnc := dev.BeginEncoder()
	wp := warmEnc.BeginRenderPass(gpu.RenderPassDesc{})
	wp.SetPipeline(pipe)
	wp.Draw(3, 0)
	wp.End()
	dev.Submit(warmEnc.Finish())
	r.WaitIdle()

	// Submit a frame with a light pass, an untimed pass, and a heavy pass.
	enc := dev.BeginEncoder()
	p0 := enc.BeginRenderPass(gpu.RenderPassDesc{TimingLabel: "light-pass"})
	p0.SetPipeline(pipe)
	p0.Draw(3, 0)
	p0.End()

	p1 := enc.BeginRenderPass(gpu.RenderPassDesc{})
	p1.End()

	p2 := enc.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: q})
	p2.SetPipeline(pipe)
	for range 200 {
		p2.Draw(3, 0)
	}
	p2.End()

	dev.Submit(enc.Finish())
	r.WaitIdle()
	if err := r.LastError(); err != nil {
		t.Fatalf("LastError: %v", err)
	}

	timings := r.PassTimings()
	if len(timings) != 2 {
		t.Fatalf("PassTimings len = %d (%+v), want 2", len(timings), timings)
	}
	if timings[0].Label != "light-pass" || timings[0].PassIndex != 0 {
		t.Errorf("timings[0] = %+v, want light-pass at PassIndex 0", timings[0])
	}
	if timings[1].Label != "heavy-pass" || timings[1].PassIndex != 2 {
		t.Errorf("timings[1] = %+v, want heavy-pass at PassIndex 2", timings[1])
	}
	if timings[0].Duration <= 0 {
		t.Errorf("light-pass duration = %v, want > 0", timings[0].Duration)
	}
	if timings[1].Duration <= timings[0].Duration {
		t.Errorf("heavy-pass duration (%v) did not exceed light-pass duration (%v)", timings[1].Duration, timings[0].Duration)
	}
	qTimings := q.Timings()
	if len(qTimings) != 1 || qTimings[0] != timings[1] || q.LastDuration() != timings[1].Duration {
		t.Errorf("TimestampQuery timings = %+v (last=%v), want [%+v]", qTimings, q.LastDuration(), timings[1])
	}
}

func hardwareAPIMatches(api gpu.GraphicsAPI) bool {
	switch runtime.GOOS {
	case "darwin", "ios":
		return api == gpu.APIMetal
	case "windows":
		return api == gpu.APIVulkan || api == gpu.APIOpenGL || api == gpu.APIDirect3D11
	case "linux":
		return api == gpu.APIVulkan || api == gpu.APIOpenGL || api == gpu.APIOpenGLES
	case "android":
		return api == gpu.APIVulkan
	}
	return false
}

// hardwareAPI is the primary graphics API the host's hardware renderer runs on.
func hardwareAPI() gpu.GraphicsAPI {
	switch runtime.GOOS {
	case "darwin", "ios":
		return gpu.APIMetal
	case "windows":
		return gpu.APIOpenGL
	case "linux":
		return gpu.APIOpenGL
	}
	return ""
}

func TestSoftwareRendererAdapterAPI(t *testing.T) {
	r := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	defer r.Close()
	if api := r.Device().Adapter().API; api != gpu.APISoftware {
		t.Errorf("software renderer Adapter.API = %q, want %q", api, gpu.APISoftware)
	}
}

// TestHardwareRendererFirstFromGoroutine verifies that creating the process's
// first hardware renderer from a background goroutine while other goroutines
// keep the scheduler busy never crashes across many fresh processes (regression
// for #3918: Metal timestamp probe popping an autorelease pool after migrating
// OS threads).
func TestHardwareRendererFirstFromGoroutine(t *testing.T) {
	const childEnv = "NSGO_TEST_FIRST_HW_RENDERER_CHILD"
	if os.Getenv(childEnv) == "1" {
		procs := max(runtime.GOMAXPROCS(0), 4)
		runtime.GOMAXPROCS(procs)

		var stop atomic.Bool
		var started sync.WaitGroup
		var busyWG sync.WaitGroup
		numBusy := procs * 4
		started.Add(numBusy)
		for i := range numBusy {
			id := i
			busyWG.Go(func() {
				started.Done()
				for !stop.Load() {
					switch id % 4 {
					case 0:
						runtime.GC()
					case 1:
						runtime.LockOSThread()
						runtime.Gosched()
						runtime.UnlockOSThread()
					case 2:
						_ = make([]byte, 4096)
						runtime.Gosched()
					default:
						runtime.Gosched()
					}
				}
			})
		}
		started.Wait()
		time.Sleep(time.Millisecond)

		// Create the first hardware renderer from a fresh goroutine while the
		// scheduler is saturated so any unlocked syscall/purego sequence is
		// likely to migrate OS threads.
		errCh := make(chan error, 1)
		go func() {
			r, err := gpu.NewHardwareRenderer(64, 64, gpu.FormatUndefined)
			if err != nil {
				errCh <- err
				return
			}
			r.Close()
			errCh <- nil
		}()

		err := <-errCh
		stop.Store(true)
		busyWG.Wait()
		if errors.Is(err, gpu.ErrUnsupported) {
			t.Skipf("no hardware GPU: %v", err)
		}
		if err != nil {
			t.Fatalf("NewHardwareRenderer: %v", err)
		}
		return
	}

	if runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("subprocess test unsupported on this target")
	}
	// Skip cleanly if this host has no hardware GPU at all.
	newHardwareRenderer(t, 4, 4)

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	const totalProcesses = 40
	const maxParallel = 4
	sem := make(chan struct{}, maxParallel)
	var wg sync.WaitGroup
	var failed atomic.Int32
	for i := range totalProcesses {
		sem <- struct{}{}
		idx := i
		wg.Go(func() {
			defer func() { <-sem }()
			if failed.Load() > 0 {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestHardwareRendererFirstFromGoroutine$")
			cmd.Env = append(os.Environ(), childEnv+"=1")
			out, err := cmd.CombinedOutput()
			if err != nil {
				if failed.Add(1) == 1 {
					t.Errorf("child process %d failed: %v\n%s", idx, err, string(out))
				}
			}
		})
	}
	wg.Wait()
}

// failingHeadless reports what Metal does with a pipeline whose shader does not compile: the compile error when the pipeline is made, then a missing pipeline for each pass that sets it.
type failingHeadless struct{ emit func(*driver.GPUEvent) }

func (h *failingHeadless) NewGPUHeadless(cfg driver.GPUViewConfig, width, height int, emit func(*driver.GPUEvent)) (driver.GPUHeadless, error) {
	h.emit = emit
	return h, nil
}

func (h *failingHeadless) Ready() *driver.GPUEvent {
	return &driver.GPUEvent{Kind: driver.GPUEventDeviceReady, Generation: 1, Width: 4, Height: 4, SurfaceFormat: driver.GPUFormatRGBA8Unorm}
}

func (h *failingHeadless) Submit(frame driver.GPUFrame) {
	for _, op := range frame.Ops {
		if op.Kind == driver.GPUOpCreatePipeline {
			h.emit(&driver.GPUEvent{Kind: driver.GPUEventError, ErrorCode: driver.GPUErrorShaderCompile, Message: fmt.Sprintf("Metal could not compile pipeline %d: use of undeclared identifier 'F2'", op.ID)})
		}
	}
	for _, p := range frame.Passes {
		for _, c := range p.Commands {
			if c.Kind == driver.GPUCmdSetPipeline {
				h.emit(&driver.GPUEvent{Kind: driver.GPUEventError, ErrorCode: driver.GPUErrorInvalidDescriptor, Message: fmt.Sprintf("a render pass sets pipeline %d, which does not exist", c.ID)})
			}
		}
	}
	if frame.OnComplete != nil {
		frame.OnComplete()
	}
}

func (h *failingHeadless) Wait()    {}
func (h *failingHeadless) Release() {}

// TestHardwareRendererLastErrorKeepsTheCause checks that LastError still names a shader compile error after the draws with its pipeline report the pipeline missing (#4253).
func TestHardwareRendererLastErrorKeepsTheCause(t *testing.T) {
	saved := driver.GPUHeadlessHost
	driver.GPUHeadlessHost = &failingHeadless{}
	t.Cleanup(func() { driver.GPUHeadlessHost = saved })
	r, err := gpu.NewHardwareRenderer(4, 4, gpu.FormatUndefined)
	if err != nil {
		t.Fatalf("NewHardwareRenderer: %v", err)
	}
	defer r.Close()
	dev := r.Device()
	c := newCompositor(t, dev, 4, 4)
	layer := c.bind(t, compositeLayer{tex: solidTexture(t, dev, 4, color.RGBA{255, 0, 0, 255}), x0: -1, y0: -1, x1: 1, y1: 1, alpha: 1})
	for range 2 {
		c.draw([]*gpu.BindGroup{layer})
		r.WaitIdle()
	}
	err = r.LastError()
	if err == nil {
		t.Fatal("LastError = nil after a shader compile error")
	}
	for _, want := range []string{"use of undeclared identifier 'F2'", "which does not exist"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("LastError = %q, want it to name %q", err, want)
		}
	}
	if !errors.Is(err, gpu.ErrShaderCompile) || !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Errorf("LastError = %v, want ErrShaderCompile and ErrInvalidDescriptor", err)
	}
}
