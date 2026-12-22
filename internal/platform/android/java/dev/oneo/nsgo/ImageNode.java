package dev.oneo.nsgo;

import android.content.Context;
import android.content.res.AssetManager;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.ImageDecoder;
import android.graphics.ColorFilter;
import android.graphics.Matrix;
import android.graphics.PorterDuff;
import android.graphics.PorterDuffColorFilter;
import android.graphics.RenderEffect;
import android.graphics.Shader;
import android.graphics.drawable.AnimatedImageDrawable;
import android.graphics.drawable.BitmapDrawable;
import android.graphics.drawable.Drawable;
import android.os.Build;
import android.util.DisplayMetrics;
import android.widget.FrameLayout;
import android.widget.ImageView;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.Arrays;
import java.util.concurrent.ExecutorService;
import java.util.function.Consumer;

/**
 * An image node: its placeholder under its source, each an ImageView
 * whose matrix fits its drawable by the resize mode and position, as
 * core.ResizeMode.Fit does. Go numbers each change of its sources as a
 * request, and the node shows only the bitmaps of its current one. The
 * source fades in over the placeholder. Animated GIF and WebP play with
 * AnimatedImageDrawable, each node its own copy.
 */
class ImageNode extends FrameLayout {
    /** A touch going down where the clip path cuts the view away reaches neither it nor its children. */
    @Override
    public boolean dispatchTouchEvent(android.view.MotionEvent e) {
        if (e.getActionMasked() == android.view.MotionEvent.ACTION_DOWN && Box.cutsOut(this, e.getX(), e.getY())) return false;
        return super.dispatchTouchEvent(e);
    }

    private static final int DEFAULT_FADE = 300;

    private final ImageView placeholder, source;
    private FrameVisibility animated;
    /** The request whose bitmaps the node shows. */
    volatile int request;
    boolean nearest;
    boolean still;
    /** Whether the request's source is shown, which the placeholder then stays under. */
    private boolean loaded;
    private Bitmap pixels;
    private int fade = DEFAULT_FADE;
    private int mode = Protocol.RESIZE_COVER;
    private Consumer<Bitmap> restoreSample;
    /** The position on each axis: a fraction of the free space plus pixels. */
    private float xFraction = 0.5f, x, yFraction = 0.5f, y;
    /**
     * Before Android 12: the blur radius in pixels, and each view's sharp
     * bitmap with the scale and radius its blurred copy was made at.
     */
    private float blur;
    private final Sharp placeholderSharp = new Sharp(), sourceSharp = new Sharp();

    private static final class Sharp {
        Drawable image;
        float scale, radius;
        boolean held;

        // Resume only playback that was deferred or stopped off screen. A finite animation that finished on screen stays finished.
        void visible(boolean visible) {
            if (!(image instanceof AnimatedImageDrawable)) return;
            AnimatedImageDrawable drawable = (AnimatedImageDrawable) image;
            if (visible && held) {
                held = false;
                drawable.start();
            } else if (!visible && drawable.isRunning()) {
                held = true;
                drawable.stop();
            }
        }
    }

    ImageNode(Context context) {
        super(context);
        placeholder = image(context);
        source = image(context);
    }

    private ImageView image(Context context) {
        ImageView view = new ImageView(context);
        // The node itself is what assistive technology reads.
        view.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_NO);
        view.setScaleType(ImageView.ScaleType.MATRIX);
        addView(view, new LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT));
        return view;
    }

    /**
     * Applies an ItemImage: the resize mode, the blur radius in pixels and
     * the fade in milliseconds, 0 for the default. A new request clears the
     * node until its bitmaps arrive.
     */
    void configure(int request, int mode, float blur, int fadeMillis, boolean nearest, boolean still) {
        boolean refit = mode != this.mode || blur != this.blur;
        boolean samplingChanged = this.nearest != nearest;
        this.nearest = nearest;
        this.still = still;
        this.mode = mode;
        fade = fadeMillis > 0 ? fadeMillis : DEFAULT_FADE;
        // Blurring a view needs API 31; before it fit blurs the bitmaps.
        if (Build.VERSION.SDK_INT >= 31 && blur != this.blur) {
            RenderEffect effect = blur > 0 ? RenderEffect.createBlurEffect(blur, blur, Shader.TileMode.CLAMP) : null;
            placeholder.setRenderEffect(effect);
            source.setRenderEffect(effect);
        }
        this.blur = blur;
        if (refit) {
            fit(placeholder);
            fit(source);
        }
        if (samplingChanged) {
            setSampling(placeholderSharp.image);
            setSampling(sourceSharp.image);
            setSampling(placeholder.getDrawable());
            setSampling(source.getDrawable());
        }
        if (request == this.request) {
            if (refit) restoreIfNeeded();
            return;
        }
        restoreSample = null;
        this.request = request;
        loaded = false;
        pixels = null;
        source.animate().cancel();
        show(placeholder, null);
        show(source, null);
    }

    /** Sets the position: each axis a fraction of the free space plus pixels. */
    void position(float xFraction, float x, float yFraction, float y) {
        if (this.xFraction == xFraction && this.x == x && this.yFraction == yFraction && this.y == y) return;
        this.xFraction = xFraction;
        this.x = x;
        this.yFraction = yFraction;
        this.y = y;
        fit(placeholder);
        fit(source);
    }

    @Override
    protected void onSizeChanged(int w, int h, int oldw, int oldh) {
        super.onSizeChanged(w, h, oldw, oldh);
        restoreIfNeeded();
        fit(placeholder);
        fit(source);
    }

    /**
     * Fits view's drawable in the node as core.ResizeMode.Fit does: scaled
     * by the mode (Center keeps the natural size, ScaleDown shrinks only a
     * larger one), then placed at the position; it may reach outside the
     * node, which clips it. The drawable's intrinsic size is its natural
     * size in pixels.
     */
    private void fit(ImageView view) {
        Drawable d = view.getDrawable();
        int w = getWidth(), h = getHeight();
        if (d == null || w == 0 || h == 0) return;
        float nw = d.getIntrinsicWidth(), nh = d.getIntrinsicHeight();
        if (mode == Protocol.RESIZE_STRETCH || nw <= 0 || nh <= 0) {
            view.setScaleType(ImageView.ScaleType.FIT_XY);
            if (nw > 0 && nh > 0) blurOld(view, (w / nw + h / nh) / 2);
            return;
        }
        float contain = Math.min(w / nw, h / nh);
        float s;
        switch (mode) {
            case Protocol.RESIZE_CONTAIN: s = contain; break;
            case Protocol.RESIZE_CENTER: s = 1; break;
            case Protocol.RESIZE_SCALE_DOWN: s = Math.min(contain, 1); break;
            default: s = Math.max(w / nw, h / nh);
        }
        float freeX = w - nw * s, freeY = h - nh * s;
        Matrix m = new Matrix();
        m.setScale(s, s);
        m.postTranslate(xFraction * freeX + x, yFraction * freeY + y);
        view.setScaleType(ImageView.ScaleType.MATRIX);
        view.setImageMatrix(m);
        blurOld(view, s);
    }

    /**
     * Before Android 12, shows view's bitmap blurred as RenderEffect would
     * blur it drawn at scale: shrunk to that scale first, which costs less
     * and loses only what the blur hides, and drawn at the sharp one's size.
     */
    private void blurOld(ImageView view, float scale) {
        if (Build.VERSION.SDK_INT >= 31) return;
        Sharp sharp = view == placeholder ? placeholderSharp : sourceSharp;
        if (!(sharp.image instanceof BitmapDrawable)) return;
        if (blur <= 0) {
            if (view.getDrawable() != sharp.image) view.setImageDrawable(sharp.image);
            sharp.radius = 0;
            return;
        }
        if (sharp.radius == blur && sharp.scale == scale) return;
        sharp.radius = blur;
        sharp.scale = scale;
        BitmapDrawable image = (BitmapDrawable) sharp.image;
        Bitmap bitmap = image.getBitmap();
        int bw = bitmap.getWidth(), bh = bitmap.getHeight();
        int iw = image.getIntrinsicWidth(), ih = image.getIntrinsicHeight();
        // The pixels a bitmap pixel covers on screen: the drawable's
        // intrinsic size may differ from the bitmap's by their densities.
        float drawn = scale * iw / Math.max(bw, 1);
        float shrink = Math.min(drawn, 1);
        Bitmap small = shrink < 1
                ? Bitmap.createScaledBitmap(bitmap, Math.max(1, Math.round(bw * shrink)), Math.max(1, Math.round(bh * shrink)), true)
                : bitmap;
        Bitmap blurred = Blur.blurred(small, Blur.stackRadius(blur * shrink / drawn));
        BitmapDrawable drawable = new BitmapDrawable(getResources(), blurred) {
            @Override
            public int getIntrinsicWidth() {
                return iw;
            }

            @Override
            public int getIntrinsicHeight() {
                return ih;
            }
        };
        if (nearest) setSampling(drawable);
        view.setImageDrawable(drawable);
    }

    private void setSampling(Drawable image) {
        if (image instanceof BitmapDrawable || image instanceof AnimatedImageDrawable) {
            image.setFilterBitmap(!nearest);
            image.invalidateSelf();
        }
    }

    /** Recolors the opaque pixels with argb, or keeps their colors for 0. */
    void setTint(int argb) {
        ColorFilter filter = argb == 0 ? null : new PorterDuffColorFilter(argb, PorterDuff.Mode.SRC_IN);
        placeholder.setColorFilter(filter);
        source.setColorFilter(filter);
    }

    void showPlaceholder(Drawable image) {
        if (!loaded) show(placeholder, image);
    }

    // A file or asset can be read again without retaining encoded bytes in the view.
    boolean reduceCover(Encoded data) {
        return mode == Protocol.RESIZE_COVER && data.bytes == null;
    }

    /** Fades the source in, dropping the placeholder once it covers it. */
    void showSource(Decoded image, Encoded data, float scale, ExecutorService decoder) {
        loaded = true;
        show(source, image.drawable);
        if (image.reduced) {
            restoreSample = bitmap -> restore(bitmap, data, scale, decoder);
            restoreIfNeeded();
        }
        source.setAlpha(0f);
        source.animate().alpha(1f).setDuration(fade).withEndAction(() -> show(placeholder, null));
    }

    // Restore the usual power-of-two sample once, even during an animated resize.
    private void restoreIfNeeded() {
        if (restoreSample == null) return;
        Bitmap bitmap = ((BitmapDrawable) sourceSharp.image).getBitmap();
        if (!restores(mode == Protocol.RESIZE_COVER, getWidth(), getHeight(), bitmap.getWidth(), bitmap.getHeight())) return;
        Consumer<Bitmap> restore = restoreSample;
        restoreSample = null;
        restore.accept(bitmap);
    }

    // A reduced bitmap serves only a Cover view no larger than it in layout pixels; transforms that magnify the view are not counted.
    static boolean restores(boolean cover, int width, int height, int bitmapWidth, int bitmapHeight) {
        return !cover || width > bitmapWidth || height > bitmapHeight;
    }

    private void restore(Bitmap bitmap, Encoded data, float scale, ExecutorService decoder) {
        if (decoder.isShutdown()) return;
        int current = request;
        int w = Math.max(getWidth(), bitmap.getWidth()), h = Math.max(getHeight(), bitmap.getHeight());
        decoder.execute(() -> {
            if (request != current) return;
            Decoded image = decodeDrawable(getContext(), data, scale, w, h, true, false);
            // The file may have left the cache. Keep the old image until its replacement is ready.
            if (image != null) post(() -> {
                if (request == current) show(source, image.drawable);
            });
        });
    }

    /** Replaces the pixels in place, with no decoder, fade or load events. */
    void showPixels(PixelFrame frame) {
        Bitmap bitmap = frame.copyInto(pixels);
        if (bitmap == null) return;
        if (pixels != bitmap) {
            pixels = bitmap;
            loaded = true;
            source.setAlpha(1f);
            show(source, new BitmapDrawable(getResources(), pixels));
        } else {
            if (Build.VERSION.SDK_INT < 31 && blur > 0) {
                sourceSharp.radius = 0;
                fit(source);
            }
            source.invalidate();
        }
    }

    /** Shows image in view, fitted, playing it when it is animated and stopping what it showed. */
    private void show(ImageView view, Drawable image) {
        Drawable old = view.getDrawable();
        if (old instanceof AnimatedImageDrawable && old != image) ((AnimatedImageDrawable) old).stop();
        Sharp sharp = view == placeholder ? placeholderSharp : sourceSharp;
        sharp.image = image;
        sharp.radius = 0;
        sharp.held = image instanceof AnimatedImageDrawable;
        if (nearest) setSampling(image);
        view.setImageDrawable(image);
        fit(view);
        if (image instanceof AnimatedImageDrawable) {
            if (animated == null) animated = new FrameVisibility(this, visible -> {
                sourceSharp.visible(visible);
                placeholderSharp.visible(visible);
            });
            animated.watch();
            sharp.visible(animated.inWindow());
        } else if (animated != null && !(source.getDrawable() instanceof AnimatedImageDrawable)
                && !(placeholder.getDrawable() instanceof AnimatedImageDrawable)) {
            animated.stop();
        }
    }

    /** A decoded image: a drawable and its size in pixels. */
    static final class Decoded {
        Drawable drawable;
        int width, height;
        boolean reduced;
    }

    /**
     * An image's encoded bytes, or the local file or APK asset Java reads
     * them from, which IMAGE and CANVAS_IMAGE name in their place so the
     * bytes never cross the pipe (Protocol.IMAGE_FROM_FILE, IMAGE_FROM_ASSET).
     */
    static final class Encoded {
        /** The bytes, or null for a file or an asset. */
        final byte[] bytes;
        private final String name;
        private final AssetManager assets;

        private Encoded(byte[] bytes, String name, AssetManager assets) {
            this.bytes = bytes;
            this.name = name;
            this.assets = assets;
        }

        /** What a message's payload is by from, its IMAGE_FROM_* bits. */
        static Encoded of(Context context, int from, byte[] data) {
            if (from == Protocol.IMAGE_FROM_FILE) return new Encoded(null, new String(data, StandardCharsets.UTF_8), null);
            if (from == Protocol.IMAGE_FROM_ASSET) return new Encoded(null, new String(data, StandardCharsets.UTF_8), context.getAssets());
            return new Encoded(data, null, null);
        }

        private InputStream open() throws IOException {
            return assets != null ? assets.open(name) : new FileInputStream(name);
        }

        /** Up to n leading bytes, all of them for bytes. */
        byte[] head(int n) throws IOException {
            if (bytes != null) return bytes;
            try (InputStream in = open()) {
                byte[] head = new byte[n];
                int read = 0;
                for (int k; read < n && (k = in.read(head, read, n - read)) >= 0; ) read += k;
                return Arrays.copyOf(head, read);
            }
        }

        ImageDecoder.Source source() {
            if (bytes != null) return ImageDecoder.createSource(ByteBuffer.wrap(bytes));
            if (assets != null) return ImageDecoder.createSource(assets, name);
            return ImageDecoder.createSource(new File(name));
        }

        /** Decodes with BitmapFactory: null, filling options' bounds when it asks only for them, or when it is no image. */
        Bitmap decode(BitmapFactory.Options options) throws IOException {
            if (bytes != null) return BitmapFactory.decodeByteArray(bytes, 0, bytes.length, options);
            if (assets == null) return BitmapFactory.decodeFile(name, options);
            try (InputStream in = assets.open(name)) {
                return BitmapFactory.decodeStream(in, null, options);
            }
        }
    }

    /**
     * Decodes an image off the UI thread as decode does, using ImageDecoder
     * for GIF and WebP when still is false so animated ones come as an
     * AnimatedImageDrawable, sampled down while they stay at least width by
     * height pixels. When still is true, only frame 0 is decoded as a static
     * BitmapDrawable. Null when data is no image or cannot be read.
     */
    static Decoded decodeDrawable(Context context, Encoded data, float scale, int width, int height, boolean still, boolean cover) {
        Decoded d = new Decoded();
        try {
            if (!still && animatable(data.head(21))) {
                try {
                    Drawable drawable = decodeAnimated(context, data,
                            (decoder, info, src) -> {
                                d.width = info.getSize().getWidth();
                                d.height = info.getSize().getHeight();
                                int sample = 1;
                                while (d.width / (sample * 2) >= Math.max(width, 1)
                                        && d.height / (sample * 2) >= Math.max(height, 1)) {
                                    sample *= 2;
                                }
                                decoder.setTargetSampleSize(sample);
                            });
                    if (drawable instanceof AnimatedImageDrawable) {
                        d.drawable = drawable;
                        return d;
                    }
                } catch (Exception e) {
                    // Leave it to BitmapFactory.
                }
            }
            Bitmap bitmap = decode(data, scale, width, height, cover, d);
            if (bitmap == null) return null;
            d.drawable = new BitmapDrawable(context.getResources(), bitmap);
            return d;
        } catch (IOException e) {
            return null;
        }
    }

    /**
     * Decodes with ImageDecoder. Before Android 11 the thread that decodes
     * an AnimatedImageDrawable's later frames is not attached to the VM, and
     * reading Java bytes there aborts the process, so it reads them from a
     * file, which the drawable keeps open once deleted.
     */
    private static Drawable decodeAnimated(Context context, Encoded data, ImageDecoder.OnHeaderDecodedListener listener) throws IOException {
        if (data.bytes == null || Build.VERSION.SDK_INT >= 30) return ImageDecoder.decodeDrawable(data.source(), listener);
        File file = File.createTempFile("nsgo-image", null, context.getCacheDir());
        try {
            Files.write(file.toPath(), data.bytes);
            return ImageDecoder.decodeDrawable(ImageDecoder.createSource(file), listener);
        } finally {
            file.delete();
        }
    }

    /** Whether data is a GIF or a WebP whose VP8X header sets the animation bit, which may be animated. */
    private static boolean animatable(byte[] data) {
        boolean gif = data.length >= 6 && data[0] == 'G' && data[1] == 'I' && data[2] == 'F' && data[3] == '8';
        boolean webp = data.length >= 21 && data[0] == 'R' && data[1] == 'I' && data[2] == 'F' && data[3] == 'F'
                && data[8] == 'W' && data[9] == 'E' && data[10] == 'B' && data[11] == 'P'
                && data[12] == 'V' && data[13] == 'P' && data[14] == '8' && data[15] == 'X'
                && (data[20] & 0x02) != 0;
        return gif || webp;
    }

    /**
     * Decodes an image off the UI thread, sampled down while it stays at
     * least width by height pixels, and reports the original pixel size.
     * Its density makes a point of the drawable scale of its pixels, as
     * "@2x" files declare. Null when data is no image.
     */
    static Bitmap decode(Encoded data, float scale, int width, int height, boolean cover, Decoded result) throws IOException {
        BitmapFactory.Options options = new BitmapFactory.Options();
        options.inJustDecodeBounds = true;
        data.decode(options);
        if (options.outWidth <= 0 || options.outHeight <= 0) return null;
        result.width = options.outWidth;
        result.height = options.outHeight;
        int sample = 1;
        while (options.outWidth / (sample * 2) >= Math.max(width, 1)
                && options.outHeight / (sample * 2) >= Math.max(height, 1)) {
            sample *= 2;
        }
        options.inJustDecodeBounds = false;
        options.inSampleSize = sample;
        // Let the decoder finish the fractional reduction between power-of-two samples.
        int w = result.width / sample, h = result.height / sample;
        if (cover && width < w && height < h) {
            result.reduced = true;
            boolean fitWidth = (long) width * h >= (long) height * w;
            options.inDensity = fitWidth ? w : h;
            options.inTargetDensity = fitWidth ? width : height;
            scale *= (float) options.inTargetDensity / options.inDensity;
        }
        Bitmap bitmap = data.decode(options);
        if (bitmap != null) {
            bitmap.setDensity(Math.max(1, Math.round(DisplayMetrics.DENSITY_DEFAULT * scale / sample)));
            if (result.reduced) bitmap.prepareToDraw();
        }
        return bitmap;
    }
}
