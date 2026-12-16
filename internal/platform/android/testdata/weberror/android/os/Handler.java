package android.os;

import java.util.ArrayList;
import java.util.List;

public class Handler {
    public static boolean defer;
    public static final List<Runnable> queued = new ArrayList<>();

    public Handler(Looper looper) {}

    public boolean post(Runnable r) {
        if (defer) {
            queued.add(r);
            return true;
        }
        r.run();
        return true;
    }

    public static void flush() {
        List<Runnable> pending = new ArrayList<>(queued);
        queued.clear();
        for (Runnable r : pending) {
            r.run();
        }
    }
}
