package dev.oneo.nsgo;

import android.graphics.BlendMode;
import android.graphics.ColorMatrix;
import android.graphics.ColorMatrixColorFilter;
import android.graphics.Paint;
import android.graphics.PorterDuff;
import android.graphics.PorterDuffColorFilter;
import android.graphics.RenderEffect;
import android.graphics.Shader;
import android.os.Build;
import android.view.View;

/**
 * The animatable part of what an ItemViewStyle draws, in pixels and ARGB:
 * what a transition moves from and to.
 */
final class Look {
    int background, borderColor, shadowColor;
    float radius, border, opacity = 1, shadowRadius;
    float translateX, translateY, scaleX = 1, scaleY = 1, rotation;
    /**
     * The style's own Scale, ScaleX and ScaleY, 0 when unset, which
     * scaleX and scaleY combine as core.Transform.Scales does: animated
     * scales combine with them again.
     */
    float rawScale, rawScaleX, rawScaleY;
    /**
     * Each side's border width and color (top, right, bottom, left), set
     * when they differ; otherwise every side is border and borderColor.
     */
    boolean sides;
    float[] borders = new float[4];
    int[] borderColors = new int[4];
    /** Each corner's radius (top left, top right, bottom right, bottom left), null when radius rounds them all. */
    float[] corners;
    boolean continuous;
    int borderStyle;
    Outline outline;
    Shadow[] shadows = {};
    Box.Gradient[] gradients = {};
    /** Turns out of the plane, the depth they are seen from and where they act, from the center. */
    float rotationX, rotationY, cameraDistance, originX, originY;
    boolean backfaceHidden;
    /** The depth the children's turns are seen from, 0 for none. */
    float childPerspective;
    /** A color matrix of the filters (4×5, offsets from 0 to 1), null for none, and their blur. */
    float[] colorMatrix;
    float blur;
    /** The filters' drop shadow, in pixels, null for none: drawn from Android 12. */
    Shadow dropShadow;
    /** The blend mode, as driver.BlendMode numbers them. */
    int blend;

    /** One box shadow, in pixels. */
    static final class Shadow {
        float dx, dy, blur, spread;
        int color;
        boolean inset;
    }

    /** An outline, in pixels. */
    static final class Outline {
        float width, offset;
        int color, style;
    }

    Look copy() {
        Look l = new Look();
        l.copyFrom(this);
        return l;
    }

    /** Copies every field of src into this look without allocating border arrays. */
    void copyFrom(Look src) {
        background = src.background;
        borderColor = src.borderColor;
        shadowColor = src.shadowColor;
        radius = src.radius;
        border = src.border;
        opacity = src.opacity;
        shadowRadius = src.shadowRadius;
        translateX = src.translateX;
        translateY = src.translateY;
        scaleX = src.scaleX;
        scaleY = src.scaleY;
        rotation = src.rotation;
        rawScale = src.rawScale;
        rawScaleX = src.rawScaleX;
        rawScaleY = src.rawScaleY;
        sides = src.sides;
        System.arraycopy(src.borders, 0, borders, 0, 4);
        System.arraycopy(src.borderColors, 0, borderColors, 0, 4);
        corners = src.corners;
        continuous = src.continuous;
        borderStyle = src.borderStyle;
        outline = src.outline;
        shadows = src.shadows;
        gradients = src.gradients;
        rotationX = src.rotationX;
        rotationY = src.rotationY;
        cameraDistance = src.cameraDistance;
        originX = src.originX;
        originY = src.originY;
        backfaceHidden = src.backfaceHidden;
        childPerspective = src.childPerspective;
        colorMatrix = src.colorMatrix;
        blur = src.blur;
        dropShadow = src.dropShadow;
        blend = src.blend;
    }

    /** Whether this look and o draw the same Box background, border, shadows, gradients and outline. */
    boolean sameBox(Look o) {
        if (o == this) return true;
        if (o == null || background != o.background || borderColor != o.borderColor
                || radius != o.radius || border != o.border || sides != o.sides
                || continuous != o.continuous || borderStyle != o.borderStyle) {
            return false;
        }
        if (sides) {
            for (int i = 0; i < 4; i++) {
                if (borders[i] != o.borders[i] || borderColors[i] != o.borderColors[i]) return false;
            }
        }
        if (corners != o.corners && !java.util.Arrays.equals(corners, o.corners)) return false;
        if (outline != o.outline) {
            if (outline == null || o.outline == null
                    || outline.width != o.outline.width || outline.offset != o.outline.offset
                    || outline.color != o.outline.color || outline.style != o.outline.style) {
                return false;
            }
        }
        if (shadows != o.shadows && (shadows.length != 0 || o.shadows.length != 0)) return false;
        if (gradients != o.gradients && (gradients.length != 0 || o.gradients.length != 0)) return false;
        return true;
    }

    /** Whether this look and o apply the same RenderEffect / hardware-layer filter and blend mode. */
    boolean sameEffects(Look o) {
        if (o == this) return true;
        if (o == null || blur != o.blur || blend != o.blend) return false;
        if (colorMatrix != o.colorMatrix && !java.util.Arrays.equals(colorMatrix, o.colorMatrix)) return false;
        if (dropShadow != o.dropShadow) {
            if (dropShadow == null || o.dropShadow == null
                    || dropShadow.dx != o.dropShadow.dx || dropShadow.dy != o.dropShadow.dy
                    || dropShadow.blur != o.dropShadow.blur || dropShadow.spread != o.dropShadow.spread
                    || dropShadow.color != o.dropShadow.color || dropShadow.inset != o.dropShadow.inset) {
                return false;
            }
        }
        return true;
    }

    /**
     * The look t of the way from a to b for the properties in mask (all
     * when 0), and b's for the rest. Corner radius moves with the border.
     */
    static Look mix(Look a, Look b, float t, int mask) {
        Look l = b.copy();
        if (has(mask, Protocol.TRANSITION_OPACITY)) l.opacity = Math.max(0, Math.min(1, mix(a.opacity, b.opacity, t)));
        if (has(mask, Protocol.TRANSITION_BACKGROUND)) l.background = mix(a.background, b.background, t);
        if (has(mask, Protocol.TRANSITION_BORDER)) {
            l.borderColor = mix(a.borderColor, b.borderColor, t);
            l.border = Math.max(0, mix(a.border, b.border, t));
            l.radius = Math.max(0, mix(a.radius, b.radius, t));
            // A look with one border moves as one with it on every side.
            l.sides = a.sides || b.sides;
            for (int i = 0; i < 4; i++) {
                l.borders[i] = Math.max(0, mix(a.side(i), b.side(i), t));
                l.borderColors[i] = mix(a.sideColor(i), b.sideColor(i), t);
            }
        }
        if (has(mask, Protocol.TRANSITION_SHADOW)) {
            l.shadowColor = mix(a.shadowColor, b.shadowColor, t);
            l.shadowRadius = Math.max(0, mix(a.shadowRadius, b.shadowRadius, t));
        }
        if (has(mask, Protocol.TRANSITION_TRANSFORM)) {
            l.translateX = mix(a.translateX, b.translateX, t);
            l.translateY = mix(a.translateY, b.translateY, t);
            l.scaleX = mix(a.scaleX, b.scaleX, t);
            l.scaleY = mix(a.scaleY, b.scaleY, t);
            l.rotation = mix(a.rotation, b.rotation, t);
        }
        return l;
    }

    /**
     * Draws the look on view through its background. View transforms
     * scale, then rotate, then translate around the center, as core's do,
     * and touches follow them. Only properties that changed since the last
     * apply on bg are written, so transform-only frames avoid invalidating
     * the background drawable or resetting RenderEffects.
     */
    void apply(View view, Box bg) {
        if (!bg.sameLook(this)) {
            bg.decorate(this);
            // A view fading with an overlapping render is drawn through a
            // layer of its bounds, which cuts off the shadows and outline it
            // draws outside them: fade each of its draws instead.
            boolean flat = bg.drawsOutside();
            if (flat != bg.flattened) {
                bg.flattened = flat;
                view.forceHasOverlappingRendering(!flat && view.hasOverlappingRendering());
            }
        }
        Look prev = bg.applied();
        boolean away = backfaceHidden && Math.cos(Math.toRadians(rotationX)) * Math.cos(Math.toRadians(rotationY)) < 0;
        float alpha = away ? 0 : opacity;
        if (prev == null || alpha != bg.appliedAlpha()) view.setAlpha(alpha);
        boolean shadowed = (shadowColor >>> 24) != 0 && shadowRadius > 0;
        float elevation = shadowed ? shadowRadius : 0;
        if (prev == null || elevation != bg.appliedElevation()) view.setElevation(elevation);
        if (shadowed && (prev == null || !bg.appliedShadowed() || shadowColor != prev.shadowColor)) {
            view.setOutlineAmbientShadowColor(shadowColor);
            view.setOutlineSpotShadowColor(shadowColor);
        }
        if (prev == null || translateX != prev.translateX) view.setTranslationX(translateX);
        if (prev == null || translateY != prev.translateY) view.setTranslationY(translateY);
        if (prev == null || scaleX != prev.scaleX) view.setScaleX(scaleX);
        if (prev == null || scaleY != prev.scaleY) view.setScaleY(scaleY);
        if (prev == null || rotation != prev.rotation) view.setRotation(rotation);
        if (prev == null || rotationX != prev.rotationX) view.setRotationX(rotationX);
        if (prev == null || rotationY != prev.rotationY) view.setRotationY(rotationY);
        if (cameraDistance > 0 && (prev == null || cameraDistance != prev.cameraDistance)) {
            view.setCameraDistance(cameraDistance);
        }
        if (originX != 0 || originY != 0) {
            view.setPivotX(view.getWidth() / 2f + originX);
            view.setPivotY(view.getHeight() / 2f + originY);
        } else if (view.isPivotSet()) {
            view.resetPivot();
        }
        if (prev == null || !sameEffects(prev)) effects(view);
        bg.recordApplied(this, alpha, elevation, shadowed);
    }

    /**
     * Gives the view its filters and blend mode: RenderEffects from
     * Android 12, else a layer whose paint takes the color matrix and the
     * blend mode, without the blur.
     */
    private void effects(View view) {
        ColorMatrixColorFilter filter = null;
        if (colorMatrix != null) {
            float[] m = colorMatrix.clone();
            // Android's offsets are from 0 to 255.
            for (int i = 4; i < 20; i += 5) m[i] *= 255;
            filter = new ColorMatrixColorFilter(new ColorMatrix(m));
        }
        if (Build.VERSION.SDK_INT >= 31) {
            RenderEffect effect = null;
            if (filter != null) effect = RenderEffect.createColorFilterEffect(filter);
            if (blur > 0) {
                RenderEffect b = RenderEffect.createBlurEffect(blur, blur, Shader.TileMode.DECAL);
                effect = effect == null ? b : RenderEffect.createChainEffect(b, effect);
            }
            if (dropShadow != null && (dropShadow.color >>> 24) != 0) effect = dropShadow(effect, dropShadow);
            view.setRenderEffect(effect);
            filter = null;
        }
        if (filter == null && blend == 0) {
            if (view.getLayerType() != View.LAYER_TYPE_NONE) view.setLayerType(View.LAYER_TYPE_NONE, null);
            return;
        }
        Paint paint = new Paint();
        paint.setColorFilter(filter);
        if (blend != 0 && Build.VERSION.SDK_INT >= 29) paint.setBlendMode(BLENDS[Math.min(blend, BLENDS.length - 1)]);
        view.setLayerType(View.LAYER_TYPE_HARDWARE, paint);
    }

    /**
     * The view's drawing through effect, then under it its shadow s: what
     * it draws in s's color, blurred as a box shadow's blur, offset.
     */
    private static RenderEffect dropShadow(RenderEffect effect, Shadow s) {
        RenderEffect drawn = effect != null ? effect : RenderEffect.createOffsetEffect(0, 0);
        RenderEffect shadow = RenderEffect.createColorFilterEffect(
                new PorterDuffColorFilter(s.color, PorterDuff.Mode.SRC_IN), drawn);
        // A box shadow's blur is twice its sigma; RenderEffect's radius
        // has a sigma of 0.577 radius + 0.5.
        float radius = Math.max(0, (s.blur / 2 - 0.5f) / 0.57735f);
        if (radius > 0) shadow = RenderEffect.createBlurEffect(radius, radius, shadow, Shader.TileMode.DECAL);
        shadow = RenderEffect.createOffsetEffect(s.dx, s.dy, shadow);
        return RenderEffect.createBlendModeEffect(shadow, drawn, BlendMode.SRC_OVER);
    }

    /** Android's blend modes in driver.BlendMode's order, normal first. */
    private static final BlendMode[] BLENDS = Build.VERSION.SDK_INT >= 29 ? new BlendMode[] {
        BlendMode.SRC_OVER, BlendMode.MULTIPLY, BlendMode.SCREEN, BlendMode.OVERLAY, BlendMode.DARKEN,
        BlendMode.LIGHTEN, BlendMode.COLOR_DODGE, BlendMode.COLOR_BURN, BlendMode.HARD_LIGHT, BlendMode.SOFT_LIGHT,
        BlendMode.DIFFERENCE, BlendMode.EXCLUSION, BlendMode.HUE, BlendMode.SATURATION, BlendMode.COLOR,
        BlendMode.LUMINOSITY, BlendMode.PLUS,
    } : null;

    /** Sets scaleX and scaleY from the raw scales, as core.Transform.Scales. */
    void combineScales() {
        float[] xy = scales(rawScale, rawScaleX, rawScaleY);
        scaleX = xy[0];
        scaleY = xy[1];
    }

    private static float[] scales(float s, float sx, float sy) {
        float x = 1, y = 1;
        if (s != 0) x = y = s;
        if (sx != 0) x = sx;
        if (sy != 0) y = sy;
        return new float[] {x, y};
    }

    /**
     * The look with an animator's bound values in place of its own, as
     * core.AnimatedValues.Apply: points become pixels at density.
     */
    Look animated(Animator.Values v, float density) {
        Look l = new Look();
        animatedInto(l, v, density);
        return l;
    }

    /** Writes this look with v applied into l, reusing l without allocating. */
    void animatedInto(Look l, Animator.Values v, float density) {
        l.copyFrom(this);
        if (v.has(Animator.PROP_OPACITY)) l.opacity = v.opacity;
        if (v.has(Animator.PROP_TRANSLATE_X)) l.translateX = v.translateX * density;
        if (v.has(Animator.PROP_TRANSLATE_Y)) l.translateY = v.translateY * density;
        boolean s = v.has(Animator.PROP_SCALE), sx = v.has(Animator.PROP_SCALE_X), sy = v.has(Animator.PROP_SCALE_Y);
        if (s || sx || sy) {
            float sc = s ? v.scale : rawScale;
            float scx = sx ? v.scaleX : rawScaleX;
            float scy = sy ? v.scaleY : rawScaleY;
            float x = 1, y = 1;
            if (sc != 0) x = y = sc;
            if (scx != 0) x = scx;
            if (scy != 0) y = scy;
            l.scaleX = x;
            l.scaleY = y;
        }
        if (v.has(Animator.PROP_ROTATE)) l.rotation = v.rotate;
        if (v.has(Animator.PROP_BACKGROUND)) l.background = Text.argb(v.background);
        if (v.has(Animator.PROP_BORDER_COLOR)) {
            l.borderColor = Text.argb(v.borderColor);
            if (l.sides) java.util.Arrays.fill(l.borderColors, l.borderColor);
        }
        if (v.has(Animator.PROP_SHADOW_COLOR)) l.shadowColor = Text.argb(v.shadowColor);
        if (v.has(Animator.PROP_SHADOW_RADIUS)) l.shadowRadius = v.shadowRadius * density;
        if (v.has(Animator.PROP_SHADOW_OPACITY)) {
            int a = Math.round(((l.shadowColor >>> 24) & 0xff) * Math.max(0, Math.min(1, v.shadowOpacity)));
            l.shadowColor = (l.shadowColor & 0x00ffffff) | (a << 24);
        }
        if (v.has(Animator.PROP_ROTATE_X)) l.rotationX = v.rotateX;
        if (v.has(Animator.PROP_ROTATE_Y)) l.rotationY = v.rotateY;
    }

    /** Side i's border width and color, whether or not the sides differ. */
    float side(int i) {
        return sides ? borders[i] : border;
    }

    int sideColor(int i) {
        return sides ? borderColors[i] : borderColor;
    }

    /** Whether any corner is rounded, as driver.ViewStyle.Rounded. */
    boolean rounded() {
        if (corners != null) {
            return corners[0] > 0 || corners[1] > 0 || corners[2] > 0 || corners[3] > 0;
        }
        return radius > 0;
    }

    /** Whether a rounded box stops its fill under a uniform solid border, as driver.ViewStyle.Rim: visible fill and border with at least one opaque, no per-side borders, no dashes or dots, and no gradients. */
    boolean hasRim() {
        int bgAlpha = background >>> 24, borderAlpha = borderColor >>> 24;
        return rounded() && border > 0 && !sides && borderAlpha != 0 && bgAlpha != 0
                && (bgAlpha == 0xff || borderAlpha == 0xff)
                && borderStyle != Protocol.BORDER_DASHED && borderStyle != Protocol.BORDER_DOTTED
                && gradients.length == 0;
    }

    /** The border color composited over the background for a rim, as driver.ViewStyle.Rim. */
    int rimColor() {
        return over(borderColor, background);
    }

    /** How far the fill stops inside the outer edge under a rim, as driver.ViewStyle.Rim. */
    float rimInset() {
        return border * 3 / 4;
    }

    /** Composites ARGB color top over opaque ARGB color under, as driver.Color.Over. */
    static int over(int top, int under) {
        int a = top >>> 24;
        int r = (((top >>> 16) & 0xff) * a + ((under >>> 16) & 0xff) * (255 - a) + 127) / 255;
        int g = (((top >>> 8) & 0xff) * a + ((under >>> 8) & 0xff) * (255 - a) + 127) / 255;
        int b = ((top & 0xff) * a + (under & 0xff) * (255 - a) + 127) / 255;
        return 0xff000000 | (r << 16) | (g << 8) | b;
    }

    private static boolean has(int mask, int property) {
        return mask == 0 || (mask & property) != 0;
    }

    private static float mix(float a, float b, float t) {
        return a + (b - a) * t;
    }

    /** Mixes two ARGB colors channel by channel, clamped for curves that overshoot. */
    private static int mix(int a, int b, float t) {
        int c = 0;
        for (int shift = 0; shift < 32; shift += 8) {
            int x = (a >>> shift) & 0xff, y = (b >>> shift) & 0xff;
            c |= Math.max(0, Math.min(255, Math.round(x + (y - x) * t))) << shift;
        }
        return c;
    }
}
