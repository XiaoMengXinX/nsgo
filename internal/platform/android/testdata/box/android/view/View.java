package android.view;

import android.graphics.Paint;
import android.graphics.RenderEffect;
import android.graphics.drawable.Drawable;

public class View {
    public static final int LAYER_TYPE_NONE = 0;
    public static final int LAYER_TYPE_HARDWARE = 2;

    public float translationX, translationY, alpha = 1f;
    public int renderEffectCalls, translationYCalls, alphaCalls;
    public Drawable background;
    public int layerType = LAYER_TYPE_NONE;
    public boolean clipToOutline;
    public Boolean forcedOverlapping;

    public Drawable getBackground() { return background; }
    public boolean getClipToOutline() { return clipToOutline; }
    public int getWidth() { return 0; }
    public int getHeight() { return 0; }
    public float getAlpha() { return alpha; }
    public void setAlpha(float alpha) { this.alpha = alpha; alphaCalls++; }
    public void setElevation(float elevation) {}
    public void setOutlineAmbientShadowColor(int color) {}
    public void setOutlineSpotShadowColor(int color) {}
    public void setTranslationX(float x) { this.translationX = x; }
    public void setTranslationY(float y) { this.translationY = y; translationYCalls++; }
    public void setScaleX(float x) {}
    public void setScaleY(float y) {}
    public void setRotation(float r) {}
    public void setRotationX(float r) {}
    public void setRotationY(float r) {}
    public void setCameraDistance(float d) {}
    public void setPivotX(float x) {}
    public void setPivotY(float y) {}
    public boolean isPivotSet() { return false; }
    public void resetPivot() {}
    public void setRenderEffect(RenderEffect effect) { renderEffectCalls++; }
    public int getLayerType() { return layerType; }
    public void setLayerType(int layerType, Paint paint) {}
    public boolean hasOverlappingRendering() { return true; }
    public boolean getHasOverlappingRendering() { return forcedOverlapping != null ? forcedOverlapping : hasOverlappingRendering(); }
    public void forceHasOverlappingRendering(boolean overlapping) { forcedOverlapping = overlapping; }
}
