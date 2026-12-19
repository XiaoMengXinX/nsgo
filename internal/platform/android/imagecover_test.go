package android

import (
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// Exercise the runtime decoder on a JVM. Capture the options it sends to BitmapFactory and the original dimensions it sends back to the app, and check when a view gives up its reduced Cover bitmap.
func TestImageCoverDecode(t *testing.T) {
	testhost.RequireSource(t)
	source, err := os.ReadFile("java/dev/oneo/nsgo/ImageNode.java")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(source), "static Bitmap decode(")
	method, _, found := strings.Cut(rest, "\n    }\n")
	if !ok || !found {
		t.Fatal("missing ImageNode.decode")
	}
	_, rest, ok = strings.Cut(string(source), "static boolean restores(")
	restores, _, found := strings.Cut(rest, "\n    }\n")
	if !ok || !found {
		t.Fatal("missing ImageNode.restores")
	}
	runJava(t, "CoverCheck", `package dev.oneo.nsgo;
import java.io.IOException;
class CoverCheck {
    static class DisplayMetrics { static final int DENSITY_DEFAULT = 160; }
    static class BitmapFactory {
        static class Options {
            boolean inJustDecodeBounds;
            int outWidth, outHeight, inSampleSize, inDensity, inTargetDensity;
        }
    }
    static class Bitmap {
        int density;
        boolean prepared;
        void setDensity(int d) { density = d; }
        void prepareToDraw() { prepared = true; }
    }
    static class Decoded { int width, height; boolean reduced; }
    static class Encoded {
        BitmapFactory.Options options;
        Bitmap decode(BitmapFactory.Options o) {
            if (o.inJustDecodeBounds) {
                o.outWidth = 720;
                o.outHeight = 1080;
                return null;
            }
            options = o;
            return new Bitmap();
        }
    }
    static Bitmap decode(`+method+`
    }
    static boolean restores(`+restores+`
    }
    static void check(int w, int h, boolean cover, int sample, int from, int to, int density) throws IOException {
        Encoded source = new Encoded();
        Decoded result = new Decoded();
        Bitmap bitmap = decode(source, 2, w, h, cover, result);
        BitmapFactory.Options o = source.options;
        if (result.width != 720 || result.height != 1080 || o.inSampleSize != sample
                || o.inDensity != from || o.inTargetDensity != to || bitmap.density != density
                || result.reduced != (to != 0) || bitmap.prepared != result.reduced)
            throw new AssertionError("target " + w + "x" + h + " cover=" + cover);
    }
    public static void main(String[] args) throws IOException {
        check(387, 580, true, 1, 720, 387, 172);
        check(200, 660, true, 1, 1080, 660, 196);
        check(120, 180, true, 4, 180, 120, 53);
        check(360, 540, true, 2, 0, 0, 160);
        check(800, 200, true, 1, 0, 0, 320);
        check(120, 180, false, 4, 0, 0, 80);
        check(Integer.MAX_VALUE, Integer.MAX_VALUE, true, 1, 0, 0, 320);
        if (restores(true, 387, 580, 387, 581) || restores(true, 387, 581, 387, 581)
                || !restores(true, 388, 581, 387, 581) || !restores(true, 387, 582, 387, 581)
                || !restores(false, 100, 100, 387, 581))
            throw new AssertionError("restores");
        System.out.println("ok");
    }
}`)
}
