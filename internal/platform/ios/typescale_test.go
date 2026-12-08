//go:build ios && nsgotest

package ios

import (
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestTypeScaleUsesAuthoredFontSizes(t *testing.T) {
	standard := newSurface(nil, Options{})
	authored := newSurface(nil, Options{AuthoredFontSizes: true})
	if got := standard.typeScale(driver.IdiomPhone); got != 17.0/13 {
		t.Errorf("default iPhone type scale = %v, want 17/13", got)
	}
	if got := authored.typeScale(driver.IdiomPhone); got != 1 {
		t.Errorf("authored iPhone type scale = %v, want 1", got)
	}
}
