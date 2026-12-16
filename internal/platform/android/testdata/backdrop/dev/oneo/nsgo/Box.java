package dev.oneo.nsgo;

import android.graphics.Path;
import android.graphics.Rect;
import android.view.View;
import java.util.HashSet;
import java.util.Set;

final class Box {
    /** The views whose background the test makes opaque. */
    static final Set<View> covering = new HashSet<>();

    static boolean covers(View view) { return covering.contains(view); }

    Path shape(Rect b, Path path) { return path; }
}
