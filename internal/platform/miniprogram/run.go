//go:build js && wasm && !nsgominigame

package miniprogram

import (
	"syscall/js"
	"time"

	"github.com/nsgo-dev/nsgo/internal/engine"
)

// Run runs app in the mini program's page. Call it from main; it does
// not return.
func Run(app engine.App, opts Options) {
	g := js.Global()
	bridge := g.Get("nsgoMP")
	s := &surface{bridge: bridge, api: bridge.Get("api"), started: time.Now(),
		files:       map[string]string{},
		pixelImages: bridge.Get("pixelImages").Truthy(),
		canvasNodes: bridge.Get("canvasNodes").Truthy()}
	s.images.onEvict = func(im *canvasImage) { im.release() }
	s.text = NewTextEngine(measurer{s.bridge})
	s.m = newMounter(s)
	s.m.frame = func() { s.engine.Frame() }
	s.appearance = opts.Appearance
	s.env = s.environment()
	s.m.reduce = s.env.ReduceMotion
	size := s.size()
	s.m.viewport = size
	id := opts.ID
	if id == "" {
		id = "default"
	}
	updater := s.initUpdates(opts)
	s.engine = engine.Start(s, app, engine.Options{
		Size: size, Environment: s.env, Appearance: opts.Appearance, AuthoredFontSizes: opts.AuthoredFontSizes,
		Updater:   updater,
		Storage:   engine.NewStorage(&storage{api: s.api, prefix: "nsgo:" + id + ":"}),
		Secrets:   s.secretsStore(),
		ReadAsset: newAssetReader(s.api, packageResourceRoots...).read,
	})
	s.registerFonts(opts.Fonts)
	s.registerAutomation()
	s.bridge.Set("event", js.FuncOf(func(_ js.Value, args []js.Value) any {
		s.event(args)
		return nil
	}))
	s.bridge.Call("ready")
	select {}
}
