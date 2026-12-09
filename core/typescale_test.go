package core

import "testing"

// A platform whose body text is larger than the components' draws text at its own body size, without telling the app that the user asked for larger text.
func TestTypeScaleDrawsTextAtThePlatformsBodySize(t *testing.T) {
	var scales []float32
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		cx.Effect(func() { scales = append(scales, cx.Env().FontScale()) })
		return Text{Content: "Aa", Style: Style{FontSize: 13}, TestID: "text"}
	})
	h.commit()
	h.tree.SetEnvironment(Environment{TypeScale: 17.0 / 13})
	h.commit()
	if got := h.find("text").text.text.Style.Font.Size; got != 17 {
		t.Fatalf("font size = %v, want the platform's 17", got)
	}
	h.tree.SetEnvironment(Environment{TypeScale: 17.0 / 13, FontScale: 2})
	h.commit()
	if got := h.find("text").text.text.Style.Font.Size; got != 34 {
		t.Fatalf("font size = %v, want 34: the user's size on the platform's", got)
	}
	if len(scales) != 2 || scales[0] != 1 || scales[1] != 2 {
		t.Fatalf("FontScale went %v, want 1 then 2: the platform's body size is no setting of the user's", scales)
	}
	h.tree.SetEnvironment(Environment{})
	h.commit()
	if got := h.find("text").text.text.Style.Font.Size; got != 13 {
		t.Fatalf("font size = %v, want 13 once the platform sets no type scale", got)
	}
}

func TestAuthoredFontSizesKeepsAppBaselineAndHonorsFontScale(t *testing.T) {
	var scales []float32
	root := testRoot(RootOptions{AuthoredFontSizes: true})
	tree := NewTree(root, ApproxTextEngine{})
	tree.Resize(Size{Width: 100, Height: 100}, Geometry{})
	tree.Mount(func(cx *Scope) Node {
		cx.Effect(func() { scales = append(scales, cx.Env().FontScale()) })
		return Text{Content: "Aa", Style: Style{FontSize: 13}, TestID: "text"}
	})
	h := &host{t: t, root: root, tree: tree}
	h.commit()
	h.tree.SetEnvironment(Environment{TypeScale: 17.0 / 13})
	h.commit()
	if got := h.find("text").text.text.Style.Font.Size; got != 13 {
		t.Fatalf("font size = %v, want authored 13", got)
	}
	h.tree.SetEnvironment(Environment{TypeScale: 17.0 / 13, FontScale: 2})
	h.commit()
	if got := h.find("text").text.text.Style.Font.Size; got != 26 {
		t.Fatalf("font size = %v, want 26 (authored 13 * FontScale 2)", got)
	}
	if len(scales) != 2 || scales[0] != 1 || scales[1] != 2 {
		t.Fatalf("FontScale went %v, want [1 2]", scales)
	}
}
