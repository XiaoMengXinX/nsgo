package android

import (
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// Run the permission handoff with a host whose Settings result and
// package-manager permission can change independently.
func TestPackageInstallAfterSettings(t *testing.T) {
	testhost.RequireSource(t)
	source, err := os.ReadFile("java/dev/oneo/nsgo/Services.java")
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := strings.Cut(string(source), "static final class PackageInstall {")
	body, _, end := strings.Cut(body, "private static String installPackage(")
	if !ok || !end {
		t.Fatal("missing PackageInstall in Services.java")
	}
	runJava(t, "InstallCheck", `package dev.oneo.nsgo;
import java.util.ArrayList;
class InstallCheck {
    static class Context {
        boolean allowed;
        Context getPackageManager() { return this; }
        boolean canRequestPackageInstalls() { return allowed; }
    }
    static class Activity extends Context {
        int opened;
        void startActivityForResult(Object intent, int request) { opened++; }
    }
    static class NsgoActivity extends Activity {}
    static final int INSTALL_REQUEST = 1;
    static final String INSTALL_PERMISSION = "install";
    static boolean asksFor(Context c, String p) { return true; }
    static Object installSettingsIntent(Context c) { return new Object(); }
    static final ArrayList<String> installs = new ArrayList<>();
    static String installPackage(Context c, String path, String name) {
        installs.add(path);
        return "";
    }
    static final class PackageInstall {`+body+`
    public static void main(String[] args) {
        NsgoActivity a = new NsgoActivity();
        PackageInstall request = new PackageInstall();
        ArrayList<String> replies = new ArrayList<>();
        request.start(a, "update.apk", "update.apk", replies::add);
        if (a.opened != 1 || !installs.isEmpty() || !replies.isEmpty())
            throw new AssertionError("answered before Settings returned");
        request.settingsReturned();
        if (!installs.isEmpty() || !replies.equals(java.util.List.of("INSTALL_PERMISSION_DENIED")))
            throw new AssertionError("denial: " + replies);
        request.start(a, "update.apk", "update.apk", replies::add);
        a.allowed = true;
        request.settingsReturned();
        request.settingsReturned();
        if (!installs.equals(java.util.List.of("update.apk")) || replies.size() != 2 || !replies.get(1).isEmpty())
            throw new AssertionError("grant: " + replies + " " + installs);
        request.start(a, "next.apk", "next.apk", replies::add);
        if (a.opened != 2 || installs.size() != 2 || replies.size() != 3)
            throw new AssertionError("already allowed");
        System.out.println("ok");
    }
}`)
}
