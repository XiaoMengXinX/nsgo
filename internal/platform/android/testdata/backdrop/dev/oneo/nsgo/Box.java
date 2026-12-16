package dev.oneo.nsgo;

import android.graphics.Path;
import android.graphics.Rect;
import android.view.View;
import java.util.HashSet;
import java.util.Set;

final class Box {
    /** The views whose background the test makes opaque, bleeding or clipping. */
    static final Set<View> covering = new HashSet<>();
    static final Set<View> bleeding = new HashSet<>();
    static final Set<View> clipping = new HashSet<>();

    static void reset() {
        covering.clear();
        bleeding.clear();
        clipping.clear();
    }

    static boolean covers(View view) { return covering.contains(view); }

    static boolean bleeds(View view) { return bleeding.contains(view); }

    static boolean clips(View view) { return clipping.contains(view); }

    Path shape(Rect b, Path path) { return path; }
}
