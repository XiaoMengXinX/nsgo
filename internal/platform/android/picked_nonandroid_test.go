//go:build !android || !nsgotest

package android

import "testing"

func pickLargeImages(t *testing.T) { t.Skip("requires the Android test host") }
