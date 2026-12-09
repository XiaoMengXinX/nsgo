package nsgo

import "testing"

func TestUseAuthoredFontSizesOption(t *testing.T) {
	var defaults options
	if defaults.platform.AuthoredFontSizes {
		t.Fatal("default AuthoredFontSizes = true, want false")
	}
	var got options
	UseAuthoredFontSizes()(&got)
	if !got.platform.AuthoredFontSizes {
		t.Fatal("UseAuthoredFontSizes did not set platform.AuthoredFontSizes")
	}
}
