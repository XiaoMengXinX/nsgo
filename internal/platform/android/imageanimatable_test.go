package android

import (
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// Run ImageNode's animatable on the JVM: only GIFs and WebPs whose VP8X
// header sets the animation bit go through ImageDecoder, so a static WebP,
// simple or extended, is decoded once by BitmapFactory.
func TestImageAnimatableSniffsWebP(t *testing.T) {
	testhost.RequireSource(t)
	source, err := os.ReadFile("java/dev/oneo/nsgo/ImageNode.java")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(source), "private static boolean animatable(byte[] data) {")
	body, _, found := strings.Cut(rest, "\n    }\n")
	if !ok || !found {
		t.Fatal("missing ImageNode.animatable")
	}
	runJava(t, "AnimatableCheck", `package dev.oneo.nsgo;
class AnimatableCheck {
    static boolean animatable(byte[] data) {`+body+`
    }
    static byte[] webp(String chunk, int flags) {
        byte[] b = new byte[30];
        byte[] riff = "RIFF".getBytes(), webp = "WEBP".getBytes(), c = chunk.getBytes();
        System.arraycopy(riff, 0, b, 0, 4);
        System.arraycopy(webp, 0, b, 8, 4);
        System.arraycopy(c, 0, b, 12, 4);
        b[20] = (byte) flags;
        return b;
    }
    static void check(boolean got, boolean want, String what) {
        if (got != want) throw new AssertionError(what + ": got " + got + ", want " + want);
    }
    public static void main(String[] args) {
        check(animatable("GIF89a".getBytes()), true, "GIF");
        check(animatable(webp("VP8X", 0x02)), true, "animated WebP");
        check(animatable(webp("VP8X", 0x12)), true, "animated WebP with alpha");
        check(animatable(webp("VP8X", 0x10)), false, "extended static WebP");
        check(animatable(webp("VP8 ", 0x02)), false, "simple lossy WebP");
        check(animatable(webp("VP8L", 0x02)), false, "lossless WebP");
        check(animatable(java.util.Arrays.copyOf(webp("VP8X", 0x02), 20)), false, "truncated header");
        check(animatable(new byte[0]), false, "empty");
        System.out.println("ok");
    }
}`)
}
