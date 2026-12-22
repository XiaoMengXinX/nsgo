//go:build android && nsgotest

package android

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// animatedBytes plays GIFs the app holds as bytes, each mounted anew several times, and sees both of their colors: before Android 11 the system ended the process when the thread that decodes a GIF's later frames read Java bytes.
func animatedBytes(t *testing.T) {
	red, blue := color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}
	g := &gif.GIF{LoopCount: 0}
	for i := range 8 {
		frame := image.NewPaletted(image.Rect(0, 0, 64, 64), color.Palette{red, blue})
		for p := range frame.Pix {
			frame.Pix[p] = uint8(i % 2)
		}
		g.Image, g.Delay = append(g.Image, frame), append(g.Delay, 5)
	}
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, g); err != nil {
		t.Fatal(err)
	}
	var scope *core.Scope
	var round *core.Signal[int]
	surface, err := testhost.Current().Open(func(cx *core.Scope) core.Node {
		scope, round = cx, core.NewSignal(cx, 0)
		return core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}, Children: []core.Node{
			core.Each(func() []int { return []int{round.Get()} }, func(n int) int { return n }, func(*core.Scope, func() int, func() int) core.Node {
				return core.Image{Source: core.ImageSource{Data: data.Bytes()}, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}}
			}),
		}}
	}, testhost.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := surface.(*testSurface)
	s.Sync()
	for n := range 3 {
		scope.Post(func() { round.Set(n) })
		seen := map[color.NRGBA]bool{}
		for deadline := time.Now().Add(10 * time.Second); len(seen) < 2; {
			data, err := s.Screenshot()
			if err != nil {
				t.Fatal(err)
			}
			shot, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			c := color.NRGBAModel.Convert(shot.At(shot.Bounds().Dx()/2, shot.Bounds().Dy()/2)).(color.NRGBA)
			if c == color.NRGBA(red) || c == color.NRGBA(blue) {
				seen[c] = true
			}
			if time.Now().After(deadline) {
				t.Fatalf("round %d showed %v of the GIF's two colors, last %v", n, seen, c)
			}
		}
	}
}
