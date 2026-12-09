//go:build js && wasm

// Package miniprogram is NSGo's mini program backend, for WeChat, QQ, Alipay and Douyin alike: the engine and the app run in WebAssembly in the mini program's logic layer, each batch becomes operations its runtime applies to a tree of plain objects and hands the render layer with setData, and one recursive component draws each view at its frame. Text is measured on an offscreen canvas and broken into lines here (text.go), canvases are drawn on a canvas node of their own on WeChat and on an offscreen canvas shown as a picture elsewhere, and taps, touches, scrolls and edits come back as events (mount.go, touch.go).
//
// The runtime (cmd/nsgo/miniprogram) starts the module with Go's
// wasm_exec.js in a global object of its own, nsgoMP being the bridge:
// what it calls in Go, Go sets on it, and what Go calls it provides,
// the platform's APIs (api) among them, as WeChat's whichever platform it
// is.
package miniprogram

import (
	"encoding/base64"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
	"github.com/nsgo-dev/nsgo/internal/platform/canvas2d"
	"github.com/nsgo-dev/nsgo/internal/platform/canvasmesh"
)

// Options configure the app.
type Options struct {
	// Name and Version identify the running app in update replies.
	Name, Version string
	// Development and UpdateChannel retain explicitly disabled build policy.
	Development   bool
	UpdateChannel string
	// ID names the app's entries in the mini program's storage.
	ID string
	// Fonts are the app's bundled font file paths under resources/.
	Fonts []string
	// Appearance is the appearance the app starts in.
	Appearance driver.Appearance
	// AuthoredFontSizes uses the app's own font sizes as the baseline instead of scaling text by a platform's TypeScale (nsgo.UseAuthoredFontSizes).
	AuthoredFontSizes bool
}

// surface is the app's page: the engine's platform.
type surface struct {
	mu sync.Mutex
	// later are bridge calls made with mu held whose host may answer synchronously by calling back into Go, which takes mu: unlock makes them once mu is released.
	later  []func()
	bridge js.Value
	// api is the platform's APIs, with WeChat's names and options.
	api     js.Value
	m       *mounter
	text    *TextEngine
	engine  *engine.Engine
	env     driver.Environment
	started time.Time
	// canvas is the offscreen canvas drawings are drawn on, one at a time, and images what they draw, bounded by count and byte budget.
	canvas js.Value
	images canvasImageCache[*canvasImage]
	// meshCanvas is a second offscreen canvas, where meshes' textures are read and their rasters composited.
	meshCanvas js.Value
	// stretchCanvas is where a canvas drawn below the pixel ratio is
	// stretched to it pixel by pixel (Drawing.Upscale nearest).
	stretchCanvas js.Value
	// shade, set in a mini game with canvas shaders, draws drawing's shaded op on ctx through WebGL (minigame_gl.go). It names no canvas2d type, so a game that draws no canvas leaves that package out.
	shade       func(ctx js.Value, drawing *driver.Drawing, op *driver.DrawOp) bool
	pixelImages bool
	// canvasNodes is set where each canvas view mounts a canvas node its component hands the runtime, which canvases draw on (WeChat); elsewhere they are shown as pictures.
	canvasNodes bool
	pixelFrames []canvasPixelFrame
	pixelCount  int
	// tinted are the tinted copies of pictures the screen painter drew (screen_js.go).
	tinted map[tintKey]js.Value
	// files are images of bytes written for <image> to load, by key.
	files map[string]string
	// assetPath, when set, is the package path of an asset: path's file; nil reads them all from resources/. A mini game's resources may be in its subpackages too.
	assetPath func(p string) string
	// assetReady, when set, reports whether an asset: path can be loaded now, loading nothing: a failed image waits no longer for its backoff once the subpackage holding it has loaded.
	assetReady func(p string) bool
	// assetNeed, when set, reports whether an asset: path can be loaded now, and otherwise loads what holds it and calls done once it has, with the error that kept it from loading (a mini game's subpackages, minigame_assets.go).
	assetNeed func(p string, done func(error)) bool
	// sharedShown is set as the screen painter draws the open data context's shared canvas (package miniprogram's RankingImage), which changes on its own, so a mini game paints its screen again on the next frame.
	sharedShown bool
	// onImageLoad, when set, is called as an image finishes loading: a mini game paints its screen again.
	onImageLoad func()
	// appearance is the one the app forces, AppearanceSystem for none.
	appearance    driver.Appearance
	updates       *miniUpdater
	updateUnsub   js.Value
	updateChanged js.Func
	updateClose   js.Func
}

// measurer measures text on the runtime's offscreen canvas.
type measurer struct{ bridge js.Value }

func (m measurer) Width(font, text string) float64 {
	return m.bridge.Call("measure", font, text, "").Float()
}

func (m measurer) WidthLang(font, text, language string) float64 {
	return m.bridge.Call("measure", font, text, language).Float()
}

func (m measurer) Metrics(font, language string) (ascent, descent, xHeight, capHeight float64, ok bool) {
	fn := m.bridge.Get("measureMetrics")
	if fn.Type() != js.TypeFunction {
		return 0, 0, 0, 0, false
	}
	res := m.bridge.Call("measureMetrics", font, language)
	if res.Type() != js.TypeObject || res.IsNull() || res.Length() < 4 {
		return 0, 0, 0, 0, false
	}
	return res.Index(0).Float(), res.Index(1).Float(), res.Index(2).Float(), res.Index(3).Float(), true
}

// Prepare implements engine.Platform.
func (s *surface) Prepare(t *driver.AttributedText) driver.PreparedText { return s.text.Prepare(t) }

// MountsAtOnce implements engine.SharedMounter: Mount applies a batch
// before it returns, as the engine shares the logic layer's one thread.
func (s *surface) MountsAtOnce() {}

// Mount implements engine.Platform.
func (s *surface) Mount(b *driver.MountBatch) {
	s.mu.Lock()
	defer s.unlock()
	driver.Apply(b, s.m.mount)
}

// afterUnlock has unlock make fn, a bridge call made with mu held whose host may call back into Go synchronously, once mu is released: a callback that takes mu would otherwise wait on the caller, which waits on the callback.
func (s *surface) afterUnlock(fn func()) { s.later = append(s.later, fn) }

// unlock releases mu, then makes the bridge calls afterUnlock queued while it was held, in order.
func (s *surface) unlock() {
	later := s.later
	s.later = nil
	s.mu.Unlock()
	for _, fn := range later {
		fn()
	}
}

// RequestFrame implements engine.Platform.
func (s *surface) RequestFrame()             { s.m.requestFrame() }
func (s *surface) SubmitGPU(driver.GPUFrame) {}

func (s *surface) submit(ops []byte) { s.bridge.Call("submit", string(ops)) }

func (s *surface) dispatch(ev driver.Event) { s.engine.Dispatch(ev) }

func (s *surface) tick() { s.bridge.Call("tick") }

// device is what the runtime reports about the page and the device.
func (s *surface) device() js.Value { return s.bridge.Call("device") }

func (s *surface) size() driver.Size {
	d := s.device()
	return driver.Size{Width: driver.Points(d.Get("width").Float()), Height: driver.Points(d.Get("height").Float())}
}

// environment reads the environment from the runtime's device.
func (s *surface) environment() driver.Environment {
	d := s.device()
	num := func(name string) driver.Points { return driver.Points(d.Get(name).Float()) }
	var model string
	if m := d.Get("deviceModel"); m.Type() == js.TypeString {
		model = m.String()
	}
	// The host omits network while it cannot say, which keeps the fallback.
	var network *driver.Network
	if n := d.Get("network"); n.Type() == js.TypeObject {
		network = &driver.Network{Online: n.Get("online").Truthy(), Expensive: n.Get("expensive").Truthy()}
	}
	env := s.env
	env.MiniProgramSignIn = s.bridge.Get("canSignIn").Truthy()
	// The host APIs package miniprogram reaches, as the runtime's host.js finds them.
	env.MiniProgramAPIs = 0
	if h := s.bridge.Get("host"); h.Type() == js.TypeObject && h.Get("apis").Type() == js.TypeNumber {
		env.MiniProgramAPIs = driver.MiniProgramAPI(h.Get("apis").Int())
	}
	var pointer string
	if p := d.Get("pointer"); p.Type() == js.TypeString {
		pointer = p.String()
	}
	// A mini game's runtime reports the host's capsule as {x, y, width, height}; a mini program's, and a host without one, leave it out.
	var menu driver.Bounds
	if m := d.Get("menuButton"); m.Type() == js.TypeObject {
		menu = driver.Bounds{
			Origin: driver.Point{X: driver.Points(m.Get("x").Float()), Y: driver.Points(m.Get("y").Float())},
			Size:   driver.Size{Width: driver.Points(m.Get("width").Float()), Height: driver.Points(m.Get("height").Float())},
		}
	}
	return buildEnvironment(env, deviceInfo{
		Pointer:      pointer,
		SafeArea:     driver.Edges{Top: num("safeTop"), Right: num("safeRight"), Bottom: num("safeBottom"), Left: num("safeLeft")},
		MenuButton:   menu,
		Dark:         d.Get("dark").Truthy(),
		PixelRatio:   float32(d.Get("pixelRatio").Float()),
		FontScale:    float32(d.Get("fontScale").Float()),
		Language:     d.Get("language").String(),
		OS:           d.Get("os").String(),
		OSVersion:    d.Get("osVersion").String(),
		Tablet:       d.Get("tablet").Truthy(),
		HasCameraAPI: s.api.Get("chooseMedia").Type() == js.TypeFunction,
		CanSpeak:     s.bridge.Get("canSpeak").Truthy(),
		DeviceModel:  model,
		SecureRandom: s.bridge.Get("secureRandom").Truthy(),
		Audio:        d.Get("audio").Truthy(),
		WebAudio:     d.Get("webAudio").Truthy(),
		Network:      network,
	})
}

// changed sends the environment and size again: the window resized, the
// theme or the keyboard changed.
func (s *surface) changed() {
	env := s.environment()
	if !env.Equal(s.env) {
		s.env = env
		s.m.reduce = env.ReduceMotion
		s.m.apple = env.AppleKeyboard
		s.engine.SetEnvironment(env)
	}
	size := s.size()
	s.m.viewport = size
	s.engine.Resize(size, driver.Geometry{})
}

// event handles what the runtime reports: its name, the view's ID, then
// what the event carries.
func (s *surface) event(args []js.Value) {
	s.mu.Lock()
	defer s.unlock()
	name := args[0].String()
	arg := func(i int) js.Value {
		if i < len(args) {
			return args[i]
		}
		return js.Undefined()
	}
	id := driver.NodeID(arg(1).Int())
	pt := func(i int) driver.Point {
		return driver.Point{X: driver.Points(arg(i).Float()), Y: driver.Points(arg(i + 1).Float())}
	}
	m := s.m
	switch name {
	case "tap":
		m.press(id, driver.EventPress, pt(2))
	case "longpress":
		m.press(id, driver.EventLongPress, pt(2))
	case "pressin":
		m.press(id, driver.EventPressDown, pt(2))
	case "pressout":
		m.press(id, driver.EventPressUp, pt(2))
	case "touch":
		phase := []driver.GesturePhase{driver.GestureBegan, driver.GestureChanged, driver.GestureEnded,
			driver.GestureCancelled}[arg(3).Int()]
		m.touch(id, arg(2).Int(), phase, fingers(arg(4)), fingers(arg(5)),
			time.Duration(arg(6).Float()*float64(time.Millisecond)))
	case "scroll":
		m.scrolled(id, pt(2))
	case "dragstart":
		m.scrollPhase(id, driver.EventScrollDragStart)
	case "dragend":
		m.scrollPhase(id, driver.EventScrollDragEnd)
	case "scrollend":
		m.scrollPhase(id, driver.EventScrollEnd)
	case "refresh":
		if v := m.view(id); v != nil {
			m.send(v, driver.Event{Kind: driver.EventRefresh})
		}
	case "input":
		m.edited(id, arg(2).String())
	case "confirm":
		m.field(id, driver.EventSubmitEditing, arg(2).String())
	case "focus":
		m.field(id, driver.EventFocus, "")
	case "blur":
		m.field(id, driver.EventBlur, "")
	case "keyboard":
		h := driver.Points(arg(2).Float())
		d := time.Duration(arg(3).Float() * float64(time.Second))
		if s.env.KeyboardHeight != h || s.env.KeyboardDuration != d {
			s.env.KeyboardHeight = h
			s.env.KeyboardDuration = d
			s.engine.SetEnvironment(s.env)
		}
	case "cvnode":
		m.canvasNodeReady(id)
	case "imgload":
		m.imageLoaded(id, driver.Points(arg(2).Float()), driver.Points(arg(3).Float()))
	case "imgerror":
		if v := m.view(id); v != nil {
			m.send(v, driver.Event{Kind: driver.EventError, Text: arg(2).String()})
			m.send(v, driver.Event{Kind: driver.EventLoadEnd})
		}
	case "selhandle":
		phase := []driver.GesturePhase{driver.GestureBegan, driver.GestureChanged, driver.GestureEnded,
			driver.GestureCancelled}[arg(3).Int()]
		m.selectionHandle(id, arg(2).Int(), phase, pt(4))
	case "vdmeta":
		m.videoLoaded(id, arg(2).Float(), arg(3).Float(), arg(4).Float())
	case "vdplay":
		m.videoPlay(id)
	case "vdpause":
		m.videoPause(id)
	case "vdend":
		m.videoEnded(id)
	case "vdtime":
		m.videoTimeUpdate(id, arg(2).Float(), arg(3).Float())
	case "vdwait":
		m.videoWaiting(id)
	case "vderror":
		m.videoError(id, arg(2).String())
	case "back":
		m.backPressed()
	case "frame":
		m.tick(time.Since(s.started))
	case "device":
		s.changed()
	case "lifecycle":
		s.env.Lifecycle = driver.LifecycleActive
		if !arg(2).Truthy() {
			s.env.Lifecycle = driver.LifecycleBackground
		}
		s.engine.SetEnvironment(s.env)
	case "alert":
		s.m.answerAlert(uint32(arg(2).Int()), arg(3).Int())
	}
}

// fingers reads the runtime's fingers: [id, pageX, pageY] each.
func fingers(list js.Value) []finger {
	if list.Type() != js.TypeObject {
		return nil
	}
	out := make([]finger, list.Length())
	for i := range out {
		f := list.Index(i)
		out[i] = finger{id: f.Index(0).Int(), page: driver.Point{X: driver.Points(f.Index(1).Float()), Y: driver.Points(f.Index(2).Float())}}
	}
	return out
}

// canvasPainters are the surface's two ways of drawing a canvas: as a picture (paintDrawing) and on its canvas node (drawOnNode).
type canvasPainters struct {
	picture func(*surface, driver.NodeID, *driver.Drawing, []driver.DrawOp, driver.Size, float64, bool) string
	node    func(*surface, js.Value, driver.NodeID, *driver.Drawing, []driver.DrawOp, driver.Size, float64, bool) bool
}

// canvasPainter holds the painters once core constructs a Canvas or Icon, so mini programs that never draw a canvas drop internal/platform/canvas2d.
var canvasPainter atomic.Pointer[canvasPainters]

func (*surface) EnableCanvas() {
	if canvasPainter.Load() != nil {
		return
	}
	canvasPainter.Store(&canvasPainters{picture: (*surface).paintDrawing, node: (*surface).drawOnNode})
}

// paint draws ops on the offscreen canvas and returns the picture as a
// data URL, "" while an image they draw loads.
func (s *surface) paint(id driver.NodeID, d *driver.Drawing, ops []driver.DrawOp, size driver.Size, scale float64, smooth bool) string {
	if fn := canvasPainter.Load(); fn != nil {
		return fn.picture(s, id, d, ops, size, scale, smooth)
	}
	return ""
}

func (s *surface) supportsCanvasNodes() bool { return s.canvasNodes }

// drawCanvas draws ops on view id's canvas node, which its component handed the runtime, and reports whether it drew them all: false while the node has not arrived or an image they draw loads.
func (s *surface) drawCanvas(id driver.NodeID, d *driver.Drawing, ops []driver.DrawOp, size driver.Size, scale float64, smooth bool) bool {
	fn := canvasPainter.Load()
	if fn == nil {
		return true
	}
	node := s.bridge.Call("canvasNode", int(id))
	if !node.Truthy() {
		return false
	}
	return fn.node(s, node, id, d, ops, size, scale, smooth)
}

// pixelRatio is the device's pixels per point.
func (s *surface) pixelRatio() float64 {
	if r := float64(s.env.PixelRatio); r > 0 {
		return r
	}
	return 2
}

// paintDrawing draws ops at the pixel ratio times scale, which <image>
// stretches to the canvas's box smoothly; drawn below the pixel ratio to
// their nearest, they are stretched to it on a second canvas first.
func (s *surface) paintDrawing(id driver.NodeID, d *driver.Drawing, ops []driver.DrawOp, size driver.Size, scale float64, smooth bool) string {
	full := s.pixelRatio()
	w, h := float64(size.Width), float64(size.Height)
	c, waiting := s.playOffscreen(id, d, ops, w, h, full*scale)
	if waiting {
		return ""
	}
	if !smooth && scale < 1 {
		c = s.stretch(c, int(w*full+0.999), int(h*full+0.999))
	}
	return c.Call("toDataURL", "image/png").String()
}

// playOffscreen plays ops, of a canvas of w by h points, on the offscreen canvas at ratio pixels per point and returns it, with whether an image they draw loads.
func (s *surface) playOffscreen(id driver.NodeID, d *driver.Drawing, ops []driver.DrawOp, w, h, ratio float64) (js.Value, bool) {
	if !s.canvas.Truthy() {
		s.canvas = s.api.Call("createOffscreenCanvas", map[string]any{"type": "2d", "width": 1, "height": 1})
	}
	c := s.canvas
	// Setting the size clears the canvas and resets its context.
	c.Set("width", int(w*ratio+0.999))
	c.Set("height", int(h*ratio+0.999))
	ctx := c.Call("getContext", "2d")
	ctx.Call("scale", ratio, ratio)
	waiting := false
	p := s.player(ctx, id, d, ratio, math.Hypot(w, h), &waiting)
	for i := range ops {
		p.Play(&ops[i])
	}
	s.images.endPass()
	return c, waiting
}

// drawOnNode draws ops on canvas node, whose backing store it keeps at the pixel ratio times scale over size points; the render layer stretches it to the view's box smoothly. Drawn below the pixel ratio to their nearest, they are played on the offscreen canvas and stretched onto the node at the pixel ratio pixel by pixel. It reports whether it drew them all, false while an image they draw loads, whose load draws them again.
func (s *surface) drawOnNode(node js.Value, id driver.NodeID, d *driver.Drawing, ops []driver.DrawOp, size driver.Size, scale float64, smooth bool) bool {
	full := s.pixelRatio()
	w, h := float64(size.Width), float64(size.Height)
	ratio := full * scale
	nearest := !smooth && scale < 1
	shown := ratio
	if nearest {
		shown = full
	}
	pw, ph := int(w*shown+0.999), int(h*shown+0.999)
	ctx := node.Call("getContext", "2d")
	if node.Get("width").Int() != pw || node.Get("height").Int() != ph {
		// Setting the size clears the canvas and resets its context.
		node.Set("width", pw)
		node.Set("height", ph)
	} else {
		ctx.Call("setTransform", 1, 0, 0, 1, 0, 0)
		ctx.Call("clearRect", 0, 0, pw, ph)
	}
	if nearest {
		c, waiting := s.playOffscreen(id, d, ops, w, h, ratio)
		ctx.Call("save")
		ctx.Set("imageSmoothingEnabled", false)
		ctx.Call("drawImage", c, 0, 0, pw, ph)
		ctx.Call("restore")
		return !waiting
	}
	// The play is bracketed by a save and its restores, so the context is back to its defaults for the next.
	ctx.Call("save")
	ctx.Call("setTransform", ratio, 0, 0, ratio, 0, 0)
	waiting := false
	p := s.player(ctx, id, d, ratio, math.Hypot(w, h), &waiting)
	for i := range ops {
		p.Play(&ops[i])
	}
	for range p.Depth() + 1 {
		ctx.Call("restore")
	}
	s.images.endPass()
	return !waiting
}

// player returns a player of d into ctx, at ratio pixels per point over a diagonal of size points, loading the images it draws for view id; it sets waiting while one loads.
func (s *surface) player(ctx js.Value, id driver.NodeID, d *driver.Drawing, ratio, size float64, waiting *bool) *canvas2d.Player {
	p := canvas2d.NewPlayer(ctx, ratio, size)
	p.Drawing = d
	p.Font = canvasFont
	p.NewCanvas = func(width, height int) js.Value {
		return s.api.Call("createOffscreenCanvas", map[string]any{"type": "2d", "width": width, "height": height})
	}
	if mkImg, ok := mpCanvasImages.Get(); ok {
		p.Image = mkImg(s, id, waiting)
	}
	p.MeshCanvas = s.scratchMeshCanvas
	if s.shade != nil {
		p.Shade = func(op *driver.DrawOp) bool { return s.shade(p.Ctx, p.Drawing, op) }
	}
	if mkTex, ok := mpCanvasTextures.Get(); ok {
		p.Texture = mkTex(s, id, waiting)
	}
	return p
}

func (s *surface) canvasImageResolver(id driver.NodeID, waiting *bool) func(driver.ImageSource, bool) (js.Value, float64, bool) {
	return func(src driver.ImageSource, _ bool) (js.Value, float64, bool) {
		if src.Pixels != nil {
			canvas := s.canvasPixelFrame(src.Pixels)
			return canvas, 1, canvas.Truthy()
		}
		if src.Offscreen != nil {
			// Mini programs draw no offscreen drawings yet.
			return js.Undefined(), 1, false
		}
		im := s.canvasImage(src, id)
		if !im.loaded {
			*waiting = *waiting || !im.failed
			return js.Undefined(), 1, false
		}
		return im.img, float64(src.Density()), true
	}
}

func (s *surface) canvasTextureResolver(id driver.NodeID, waiting *bool) func(driver.ImageSource) canvasmesh.Texture {
	return func(src driver.ImageSource) canvasmesh.Texture {
		switch {
		case src.Pixels != nil:
			return canvasmesh.RGBA(src.Pixels, src.Size)
		case src.Offscreen != nil:
			return canvasmesh.Texture{}
		}
		im := s.canvasImage(src, id)
		if !im.loaded {
			*waiting = *waiting || !im.failed
			return canvasmesh.Texture{}
		}
		if !im.readTexture {
			im.texture = canvas2d.ReadTexture(s.scratchMeshCanvas(), im.img, float64(src.Density()))
			im.readTexture = true
			s.images.grow(src.Key(), int64(len(im.texture.Pix)))
		}
		return im.texture
	}
}

// stretch draws c over width × height pixels of stretchCanvas, each of
// its pixels filling those nearest it, and returns stretchCanvas.
func (s *surface) stretch(c js.Value, width, height int) js.Value {
	if !s.stretchCanvas.Truthy() {
		s.stretchCanvas = s.api.Call("createOffscreenCanvas", map[string]any{"type": "2d", "width": 1, "height": 1})
	}
	out := s.stretchCanvas
	out.Set("width", width)
	out.Set("height", height)
	ctx := out.Call("getContext", "2d")
	ctx.Set("imageSmoothingEnabled", false)
	ctx.Call("drawImage", c, 0, 0, width, height)
	return out
}

func (s *surface) supportsPixelImages() bool { return s.pixelImages }

func (s *surface) imagePixels(id driver.NodeID, pixels *image.RGBA, tint driver.Color) {
	if pixels == nil {
		s.bridge.Call("releasePixels", int(id))
		return
	}
	bytes := s.bridge.Call("pixelBuffer", int(id), len(pixels.Pix))
	js.CopyBytesToJS(bytes, pixels.Pix)
	if tint != 0 {
		s.bridge.Call("showPixels", int(id), pixels.Rect.Dx(), pixels.Rect.Dy(),
			[]any{int(byte(tint >> 24)), int(byte(tint >> 16)), int(byte(tint >> 8)), int(byte(tint))})
		return
	}
	s.bridge.Call("showPixels", int(id), pixels.Rect.Dx(), pixels.Rect.Dy(), nil)
}

func (s *surface) setClipboard(text string) {
	s.call("setClipboardData", map[string]any{"data": text}, nil)
}

type canvasPixelFrame struct {
	pixels *image.RGBA
	canvas js.Value
}

// canvasPixelFrame keeps the recent raw frames that canvases draw, bounded
// by count and area as on the web.
func (s *surface) canvasPixelFrame(pixels *image.RGBA) js.Value {
	for i, frame := range s.pixelFrames {
		if frame.pixels == pixels {
			copy(s.pixelFrames[i:], s.pixelFrames[i+1:])
			s.pixelFrames[len(s.pixelFrames)-1] = frame
			return frame.canvas
		}
	}
	w, h := pixels.Rect.Dx(), pixels.Rect.Dy()
	bytes := js.Global().Get("Uint8Array").New(len(pixels.Pix))
	js.CopyBytesToJS(bytes, pixels.Pix)
	canvas := s.bridge.Call("pixelCanvas", bytes, w, h)
	if !canvas.Truthy() {
		return canvas
	}
	for len(s.pixelFrames) > 0 && (len(s.pixelFrames) >= 8 || s.pixelCount+w*h > 1<<23) {
		s.pixelCount -= len(s.pixelFrames[0].pixels.Pix) / 4
		s.pixelFrames = slices.Delete(s.pixelFrames, 0, 1)
	}
	s.pixelCount += w * h
	s.pixelFrames = append(s.pixelFrames, canvasPixelFrame{pixels, canvas})
	return canvas
}

// canvasImage is an image canvases draw, cached within the surface's count and byte bounds, and the pixels meshes sample, read once a mesh first draws it.
type canvasImage struct {
	img            js.Value
	loaded, failed bool
	// err is why the image did not load: what came before the host's image failing, such as the subpackage holding it, or the host's error.
	err     error
	onload  js.Func
	onerror js.Func
	texture canvasmesh.Texture
	// readTexture is set once texture is read.
	readTexture bool
	// asset is the asset: path the image is of, "" for another source, and subpackage set when the subpackage holding it did not load.
	asset      string
	subpackage bool
	// failures counts the loads of its source that failed in a row, this one's once it fails, and retryAt is when a draw loads it again; retry paints the canvases in drawn and the screen again then.
	failures int
	retryAt  time.Time
	retry    *time.Timer
	drawn    map[driver.NodeID]bool
	// waiters are told once the load ends (ItemImageInfo).
	waiters []func(*canvasImage)
}

func (im *canvasImage) release() {
	if im == nil {
		return
	}
	if im.retry != nil {
		im.retry.Stop()
		im.retry = nil
	}
	if !im.onload.Value.IsUndefined() {
		im.onload.Release()
		im.onload = js.Func{}
	}
	if !im.onerror.Value.IsUndefined() {
		im.onerror.Release()
		im.onerror = js.Func{}
	}
	if im.img.Truthy() {
		im.img.Set("onload", js.Null())
		im.img.Set("onerror", js.Null())
		im.img.Set("src", "")
	}
	im.texture = canvasmesh.Texture{}
}

// imageRetryBase is how long after a first failed load an image is loaded again; each failure in a row doubles it, up to imageRetryMax.
var imageRetryBase = 2 * time.Second

const imageRetryMax = 2 * time.Minute

// imageRetryDelay is how long after its failures-th failed load in a row an image is loaded again.
func imageRetryDelay(failures int) time.Duration {
	d := imageRetryBase
	for i := 1; i < failures && d < imageRetryMax; i++ {
		d *= 2
	}
	return min(d, imageRetryMax)
}

// retryDue reports whether a draw loads failed image im again: its backoff has passed, or the subpackage that kept it from loading has loaded since.
func (s *surface) retryDue(im *canvasImage) bool {
	if !time.Now().Before(im.retryAt) {
		return true
	}
	return im.subpackage && s.assetReady != nil && s.assetReady(im.asset)
}

// scratchMeshCanvas returns the offscreen canvas meshes use, creating it the first time.
func (s *surface) scratchMeshCanvas() js.Value {
	if !s.meshCanvas.Truthy() {
		s.meshCanvas = s.api.Call("createOffscreenCanvas", map[string]any{"type": "2d", "width": 1, "height": 1})
	}
	return s.meshCanvas
}

// canvasImage returns src's image, loading it the first time, and again once a failed load's backoff has passed; the canvases waiting for it, and those that drew it failed, paint again once it loads or may load again. View id draws it; 0 is none.
func (s *surface) canvasImage(src driver.ImageSource, id driver.NodeID) *canvasImage {
	if s.images.onEvict == nil {
		s.images.onEvict = func(im *canvasImage) { im.release() }
	}
	key := src.Key()
	failures := 0
	if im, ok := s.images.get(key); ok {
		if !im.failed || !s.retryDue(im) {
			if im.failed && id != 0 {
				if im.drawn == nil {
					im.drawn = map[driver.NodeID]bool{}
				}
				im.drawn[id] = true
			}
			return im
		}
		failures = im.failures
	}
	if !s.canvas.Truthy() {
		s.canvas = s.api.Call("createOffscreenCanvas", map[string]any{"type": "2d", "width": 1, "height": 1})
	}
	im := &canvasImage{img: s.canvas.Call("createImage"), failures: failures}
	encodedBytes := int64(len(src.Data))
	// The image replaces a failed one, which addPending releases.
	s.images.addPending(key, im, encodedBytes)
	// done ends the load, with the host's error for a failed one; it takes mu, so it runs on a goroutine of its own, as a host may answer within a call made with mu held.
	done := func(ok bool, failure error) {
		if !im.onload.Value.IsUndefined() {
			im.onload.Release()
			im.onload = js.Func{}
		}
		if !im.onerror.Value.IsUndefined() {
			im.onerror.Release()
			im.onerror = js.Func{}
		}
		// The automation's goroutine reads the mounter under mu too (testsurface.go).
		s.mu.Lock()
		defer s.unlock()
		cur, exists := s.images.peek(key)
		if !exists || cur != im {
			return
		}
		im.loaded, im.failed = ok, !ok
		if ok {
			im.failures = 0
		} else {
			if im.err == nil {
				im.err = failure
			}
			im.failures++
			delay := imageRetryDelay(im.failures)
			im.retryAt = time.Now().Add(delay)
			im.retry = time.AfterFunc(delay, func() { s.retryImage(key, im) })
		}
		waiters := im.waiters
		im.waiters = nil
		for _, w := range waiters {
			w(im)
		}
		s.m.repaintWaiting()
		if s.onImageLoad != nil {
			s.onImageLoad()
		}
		bytes := encodedBytes
		if ok && bytes == 0 {
			w := int64(im.img.Get("width").Float())
			h := int64(im.img.Get("height").Float())
			if w > 0 && h > 0 {
				bytes = w * h * 4
			}
		}
		s.images.complete(key, bytes)
	}
	im.onload = js.FuncOf(func(js.Value, []js.Value) any { go done(true, nil); return nil })
	im.onerror = js.FuncOf(func(_ js.Value, args []js.Value) any {
		go done(false, hostError(first(args), "the image did not load"))
		return nil
	})
	im.img.Set("onload", im.onload)
	im.img.Set("onerror", im.onerror)
	if path, ok := strings.CutPrefix(src.URI, "asset:"); ok && len(src.Data) == 0 {
		im.asset = strings.TrimPrefix(path, "/")
	}
	if im.asset != "" && s.assetNeed != nil {
		ready := s.assetNeed(im.asset, func(err error) {
			s.mu.Lock()
			cur, exists := s.images.peek(key)
			current := exists && cur == im
			if current && err == nil {
				im.img.Set("src", s.imageURL(src))
			}
			if current && err != nil {
				im.err, im.subpackage = err, true
			}
			s.unlock()
			if current && err != nil {
				done(false, err)
			}
		})
		if !ready {
			return im
		}
	}
	im.img.Set("src", s.imageURL(src))
	return im
}

// retryImage paints again, once failed image im of key may load again, the canvases that drew it and a mini game's screen, whose next draw of it loads it again.
func (s *surface) retryImage(key string, im *canvasImage) {
	s.mu.Lock()
	defer s.unlock()
	if cur, ok := s.images.peek(key); !ok || cur != im || !im.failed {
		return
	}
	im.retry = nil
	s.m.repaintCanvases(im.drawn)
	if s.onImageLoad != nil {
		s.onImageLoad()
	}
}

// imageURL is where an <image> loads src: the package's resources for
// asset: paths, a file written in the user's data for bytes, and URLs as
// they are.
func (s *surface) imageURL(src driver.ImageSource) string {
	if len(src.Data) > 0 {
		key := src.Key()
		if path, ok := s.files[key]; ok {
			return path
		}
		ext := ".png"
		switch driver.SniffImage(src.Data) {
		case "image/jpeg":
			ext = ".jpg"
		case "image/gif":
			ext = ".gif"
		case "image/webp":
			ext = ".webp"
		case "image/svg+xml":
			ext = ".svg"
		}
		path := s.api.Get("env").Get("USER_DATA_PATH").String() + "/nsgo-image-" + strconv.Itoa(len(s.files)) + ext
		data := js.Global().Get("Uint8Array").New(len(src.Data))
		js.CopyBytesToJS(data, src.Data)
		s.api.Call("getFileSystemManager").Call("writeFileSync", path, data.Get("buffer"))
		s.files[key] = path
		return path
	}
	if path, ok := strings.CutPrefix(src.URI, "asset:"); ok {
		path = strings.TrimPrefix(path, "/")
		if s.assetPath != nil {
			return s.assetPath(path)
		}
		return "/resources/" + path
	}
	return src.URI
}

// imageMaskURL returns a CSS-usable URL for mask-image in mini-program WXSS:
// remote http(s) and data URIs pass through directly, while embedded bytes and
// packaged asset: files are encoded as base64 data URIs because mini-program
// WebViews cannot load local package or wxfile:// paths from CSS url().
func (s *surface) imageMaskURL(src driver.ImageSource) string {
	dataURI := func(data []byte) string {
		mime := driver.SniffImage(data)
		if mime == "" {
			mime = "image/png"
		}
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	if len(src.Data) > 0 {
		return dataURI(src.Data)
	}
	if p, ok := strings.CutPrefix(src.URI, "asset:"); ok {
		if data, ok := s.readResource(p); ok {
			return dataURI(data)
		}
		return "/resources/" + strings.TrimPrefix(p, "/")
	}
	return src.URI
}
