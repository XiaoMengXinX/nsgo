package android.graphics;

public class RenderEffect {
    public final float blurX, blurY;

    public RenderEffect() {
        this(0f, 0f);
    }

    private RenderEffect(float blurX, float blurY) {
        this.blurX = blurX;
        this.blurY = blurY;
    }

    public static RenderEffect createBlurEffect(float rx, float ry, Shader.TileMode mode) {
        return new RenderEffect(rx, ry);
    }

    public static RenderEffect createColorFilterEffect(ColorMatrixColorFilter filter) {
        return new RenderEffect();
    }

    public static RenderEffect createColorFilterEffect(ColorMatrixColorFilter filter, RenderEffect input) {
        return input == null ? new RenderEffect() : new RenderEffect(input.blurX, input.blurY);
    }
}
