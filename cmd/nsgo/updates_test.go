package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/updates"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
)

// updatingProject loads an app whose nsgo.yaml adds yaml to updates with
// a key nsgo keygen would print, and returns its secret key.
func updatingProject(t *testing.T, yaml string) (*project, ed25519.PrivateKey) {
	t.Helper()
	dir := t.TempDir()
	key, err := updatekey.Generate()
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{
		"nsgo.yaml": "name: Hello\nid: dev.example.hello\nversion: 1.2.0\nbuild_number: 12\nrelease: {github: example/hello}\nupdates: {key: '" +
			updatekey.EncodePublic(key.Public().(ed25519.PublicKey)) + "'" + yaml + "}\n",
	})
	p, err := load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p, key
}

func TestUpdatesConfig(t *testing.T) {
	for _, c := range []struct {
		yaml, err string
	}{
		{"updates: {feed: https://example.com/hello}", "key holds no public key"},
		{"updates: {automatic: false}", "key holds no public key"},
		{"updates: {key: updates.pub}", "updates: key"},
		{"updates: {channel: brew}", "is not direct, store, steam or none"},
		{"updates: {interval: 30m, channel: store}", "at least an hour"},
		{"updates: {interval: daily, channel: store}", "at least an hour"},
		{"updates: {interval: 6h}", "key holds no public key"},
	} {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"nsgo.yaml": "name: app\nid: dev.example.app\n" + c.yaml + "\n"})
		if _, err := load(dir); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %v, want %q", c.yaml, err, c.err)
		}
	}
	p, _ := updatingProject(t, "")
	if got := p.appcastURL("macos_arm64"); got != "https://github.com/example/hello/releases/latest/download/appcast-macos_arm64.xml" {
		t.Errorf("appcast %s", got)
	}
	if got := p.appcastURL("ios"); got != "" {
		t.Errorf("iOS, which the App Store updates, reads appcast %s", got)
	}
	if got := p.downloadURL("hello-1.2.0-macos-arm64.dmg"); got != "https://github.com/example/hello/releases/download/v1.2.0/hello-1.2.0-macos-arm64.dmg" {
		t.Errorf("download %s", got)
	}
	if !p.updatesAutomatic() {
		t.Error("updates are not automatic by default")
	}
	p, _ = updatingProject(t, ", feed: 'https://example.com/hello', automatic: false")
	if got := p.appcastURL("windows_x64"); got != "https://example.com/hello/appcast-windows_x64.xml" {
		t.Errorf("appcast under a feed of its own %s", got)
	}
	if got := p.releasePage(); got != "" {
		t.Errorf("a feed of its own has the release page %s", got)
	}
	if p.updatesAutomatic() {
		t.Error("automatic: false checks on its own")
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"nsgo.yaml": "name: app\nid: dev.example.app\nupdates: {key: '" + updatekey.EncodePublic(make(ed25519.PublicKey, 32)) + "', feed: 'http://example.com'}\n"})
	if _, err := load(dir); err == nil || !strings.Contains(err.Error(), "not an https URL") {
		t.Errorf("an http feed: %v", err)
	}
}

func TestUpdateMirrorConfig(t *testing.T) {
	p, _ := updatingProject(t, ", mirrors: ['https://one.example/', 'https://two.example/']")
	if err := p.checkUpdateFeed("macos_arm64"); err != nil {
		t.Fatal(err)
	}
	flags := strings.Join(p.updateLdflags([]string{"GOOS=android", "GOARCH=arm64"}), " ")
	if !strings.Contains(flags, "updateMirrors=https://one.example/,https://two.example/") {
		t.Fatalf("build flags: %s", flags)
	}
	info, err := p.sparkleMirrorInfo()
	if err != nil {
		t.Fatal(err)
	}
	ats, err := p.InfoValue(info["NSAppTransportSecurity"])
	if err != nil || !strings.Contains(ats, "<key>127.0.0.1</key><dict><key>NSExceptionAllowsInsecureHTTPLoads</key><true/>") {
		t.Fatalf("loopback ATS exception = %s, %v", ats, err)
	}
	p.Updates.Mirrors = []string{"http://one.example/"}
	if err := p.checkUpdateFeed("macos_arm64"); err == nil {
		t.Fatal("unencrypted mirror accepted")
	}
}

// The channel the builds are handed out through decides what they carry
// and check.
func TestUpdateChannels(t *testing.T) {
	// A store's builds need no key: iOS asks the App Store, and the
	// others carry no updater and read no appcast.
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"nsgo.yaml": "name: app\nid: dev.example.app\nversion: 1.2.0\nupdates: {channel: store}\n"})
	p, err := load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !p.updatesOn() || p.updates() {
		t.Errorf("store: checks %v, updates itself %v", p.updatesOn(), p.updates())
	}
	ios := strings.Join(p.updateLdflags([]string{"GOOS=ios", "GOARCH=arm64"}), " ")
	if !strings.Contains(ios, "updateAutomatic=1") {
		t.Errorf("a store's iOS flags %s do not check the App Store", ios)
	}
	if flags := strings.Join(p.updateLdflags([]string{"GOOS=linux", "GOARCH=amd64"}), " "); strings.Contains(flags, "updateFeed") {
		t.Errorf("a store's Linux flags %s name an appcast", flags)
	}
	if p.sparklePlist("macos_arm64") != "" {
		t.Error("a store's macOS app carries Sparkle")
	}
	if err := p.checkUpdateFeed("windows_x64"); err != nil {
		t.Errorf("a store's build: %v", err)
	}
	// Stores review REQUEST_INSTALL_PACKAGES, which only the direct channel's installs need.
	const install = "android.permission.REQUEST_INSTALL_PACKAGES"
	if slices.Contains(p.androidPermissions(), install) {
		t.Errorf("a store's Android app asks for %v", p.androidPermissions())
	}
	// None, as from -channel none, checks nothing, a key or not.
	p, _ = updatingProject(t, "")
	if perms := p.androidPermissions(); !slices.Equal(perms, []string{install}) {
		t.Errorf("a direct Android app asks for %v, want the installer's permission", perms)
	}
	p.Updates.Channel = channelNone
	if p.updatesOn() || !strings.Contains(strings.Join(p.updateLdflags([]string{"GOOS=ios", "GOARCH=arm64"}), " "), "updateChannel=none") || p.sparklePlist("macos_arm64") != "" {
		t.Error("channel none checks for updates")
	}
	if slices.Contains(p.androidPermissions(), install) {
		t.Errorf("channel none's Android app asks for %v", p.androidPermissions())
	}
	// The direct channel signs its installers, so it needs the key.
	p.Updates.Channel, p.updatesPublic = channelDirect, nil
	if err := p.checkUpdateFeed("macos_arm64"); err == nil || !strings.Contains(err.Error(), "updates.key") {
		t.Errorf("the direct channel without a key: %v", err)
	}
	p.Updates.Channel = "brew"
	if err := p.checkUpdateFeed("macos_arm64"); err == nil {
		t.Error("-channel brew built")
	}
}

func TestUpdateBuildSettings(t *testing.T) {
	p, key := updatingProject(t, ", automatic: false")
	pub := updatekey.EncodePublic(key.Public().(ed25519.PublicKey))
	flags := strings.Join(p.updateLdflags([]string{"GOOS=windows", "GOARCH=amd64"}), " ")
	for _, want := range []string{"internal/backend.updateFeed=https://github.com/example/hello/releases/latest/download/appcast-windows_x64.xml'", "internal/backend.updateKey=" + pub} {
		if !strings.Contains(flags, want) {
			t.Errorf("ldflags %s lack %s", flags, want)
		}
	}
	if strings.Contains(flags, "updateAutomatic") {
		t.Errorf("automatic: false sets %s", flags)
	}
	if flags := strings.Join(p.updateLdflags([]string{"GOOS=ios", "GOARCH=arm64"}), " "); strings.Contains(flags, "updateFeed") {
		t.Errorf("iOS's flags %s name an appcast", flags)
	}
	plist := p.sparklePlist("macos_arm64")
	for _, want := range []string{"<key>SUFeedURL</key><string>https://github.com/example/hello/releases/latest/download/appcast-macos_arm64.xml</string>",
		"<key>SUPublicEDKey</key><string>" + pub + "</string>", "<key>SUEnableAutomaticChecks</key><false/>"} {
		if !strings.Contains(plist, want) {
			t.Errorf("Info.plist's %s lacks %s", plist, want)
		}
	}
	// Development builds never update.
	p.devClient = true
	if p.updateLdflags(nil) != nil || p.sparklePlist("macos_arm64") != "" {
		t.Error("a development build updates")
	}
}

func TestWriteAppcast(t *testing.T) {
	t.Setenv("NSGO_UPDATES_KEY", "")
	p, key := updatingProject(t, "")
	if err := p.cleanReleaseDir(); err != nil {
		t.Fatal(err)
	}
	setup := filepath.Join(t.TempDir(), "hello-1.2.0-windows-x64-setup.exe")
	writeFiles(t, filepath.Dir(setup), map[string]string{filepath.Base(setup): "installer"})
	// Without the secret key, Windows gets no appcast it would refuse.
	if err := p.releaseInstaller("windows_x64", setup); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.releaseDir(), "appcast-windows_x64.xml")); err == nil {
		t.Fatal("an appcast of an unsigned installer")
	}
	t.Setenv("NSGO_UPDATES_KEY", updatekey.EncodeSecret(key))
	if err := p.writeAppcast("windows_x64", filepath.Join(p.releaseDir(), filepath.Base(setup))); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(p.releaseDir(), "appcast-windows_x64.xml"))
	if err != nil {
		t.Fatal(err)
	}
	// The backends' reader takes it.
	item, err := updates.ParseAppcast(data)
	want := updates.Item{Version: "1.2.0", Build: "12", Link: "https://github.com/example/hello/releases/tag/v1.2.0", Download: "https://github.com/example/hello/releases/download/v1.2.0/hello-1.2.0-windows-x64-setup.exe", Size: int64(len("installer")), SHA256: "9c0d294c05fc1d88d698034609bb81c0c69196327594e4c69d2915c80fd9850c"}
	if err != nil || item.Version != want.Version || item.Build != want.Build || item.Link != want.Link || item.Download != want.Download || item.Size != want.Size || item.SHA256 != want.SHA256 || item.Signature == "" {
		t.Fatalf("ParseAppcast = %+v, %v; want %+v", item, err, want)
	}
	var feed struct {
		Enclosure struct {
			URL       string `xml:"url,attr"`
			Length    int    `xml:"length,attr"`
			OS        string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle os,attr"`
			Signature string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle edSignature,attr"`
			Arguments string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle installerArguments,attr"`
			SHA256    string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle sha256,attr"`
		} `xml:"channel>item>enclosure"`
	}
	if err := xml.Unmarshal(data, &feed); err != nil {
		t.Fatal(err)
	}
	e := feed.Enclosure
	if e.URL != "https://github.com/example/hello/releases/download/v1.2.0/hello-1.2.0-windows-x64-setup.exe" || e.Length != len("installer") ||
		e.OS != "windows" || e.Arguments != "/S /RELAUNCH" || e.SHA256 != "9c0d294c05fc1d88d698034609bb81c0c69196327594e4c69d2915c80fd9850c" {
		t.Errorf("enclosure %+v", e)
	}
	sig, err := base64.StdEncoding.DecodeString(e.Signature)
	if err != nil || !ed25519.Verify(key.Public().(ed25519.PublicKey), []byte("installer"), sig) {
		t.Errorf("the signature %q does not verify the installer", e.Signature)
	}
	if !slices.Contains(p.released, filepath.Join(p.releaseDir(), "appcast-windows_x64.xml")) {
		t.Errorf("released %v", p.released)
	}
	// Another key's secret is refused.
	other, _ := updatekey.Generate()
	t.Setenv("NSGO_UPDATES_KEY", updatekey.EncodeSecret(other))
	if err := p.writeAppcast("windows_x64", filepath.Join(p.releaseDir(), filepath.Base(setup))); err == nil {
		t.Error("another key signed the installer")
	}
}

func TestWriteAppcastReleaseNotes(t *testing.T) {
	p, key := updatingProject(t, "")
	t.Setenv("NSGO_UPDATES_KEY", updatekey.EncodeSecret(key))
	if err := p.cleanReleaseDir(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"hello-1.2.0-windows-x64-setup.exe": "installer",
		"notes.md": "Faster `sync`, and:\n\n- A dark theme\n- No more ]]> in feeds\n\n<script>alert(1)</script>\n"})
	p.updatesNotes = filepath.Join(dir, "notes.md")
	if err := p.readReleaseNotes(); err != nil {
		t.Fatal(err)
	}
	if err := p.releaseInstaller("windows_x64", filepath.Join(dir, "hello-1.2.0-windows-x64-setup.exe")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(p.releaseDir(), "appcast-windows_x64.xml"))
	if err != nil {
		t.Fatal(err)
	}
	// Sparkle and WinSparkle read the description as HTML, which leaves the notes' raw HTML out.
	var feed struct {
		Description string `xml:"channel>item>description"`
	}
	if err := xml.Unmarshal(data, &feed); err != nil {
		t.Fatal(err)
	}
	want := "<p>Faster <code>sync</code>, and:</p>\n<ul>\n<li>A dark theme</li>\n<li>No more ]]&gt; in feeds</li>\n</ul>\n<!-- raw HTML omitted -->"
	if feed.Description != want {
		t.Errorf("description %q, want %q", feed.Description, want)
	}
	item, err := updates.ParseAppcast(data)
	if err != nil || item.Notes != "Faster sync, and:\n• A dark theme\n• No more ]]> in feeds" {
		t.Errorf("ParseAppcast's notes %q, %v", item.Notes, err)
	}
	p.updatesNotes = filepath.Join(dir, "missing.md")
	if err := p.readReleaseNotes(); err == nil {
		t.Error("missing release notes read")
	}
}

func TestUpdateAutomaticDownloadsDefault(t *testing.T) {
	for _, automatic := range []string{"false", "true"} {
		p, _ := updatingProject(t, ", automatic_downloads: "+automatic)
		if plist := p.sparklePlist("macos_arm64"); !strings.Contains(plist, "<key>SUAutomaticallyUpdate</key><"+automatic+"/>") {
			t.Fatalf("automatic_downloads=%s: %s", automatic, plist)
		}
	}
}

func TestWriteLinuxAppcastListsAllPackages(t *testing.T) {
	p, key := updatingProject(t, "")
	t.Setenv("NSGO_UPDATES_KEY", updatekey.EncodeSecret(key))
	if err := p.cleanReleaseDir(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"hello-1.2.0-linux-x64.deb":            "deb-bytes",
		"hello-1.2.0-linux-x64.pkg.tar.gz":     "arch-bytes",
		"hello-1.2.0-linux-x64.AppImage":       "appimage-bytes",
		"hello-1.2.0-linux-x64.AppImage.zsync": "delta-control",
	}
	writeFiles(t, dir, files)
	if err := p.releaseInstaller("linux_x64",
		filepath.Join(dir, "hello-1.2.0-linux-x64.deb"),
		filepath.Join(dir, "hello-1.2.0-linux-x64.pkg.tar.gz"),
		filepath.Join(dir, "hello-1.2.0-linux-x64.AppImage"),
		filepath.Join(dir, "hello-1.2.0-linux-x64.AppImage.zsync"),
	); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(p.releaseDir(), "appcast-linux_x64.xml"))
	if err != nil {
		t.Fatal(err)
	}
	items, err := updates.ParseAppcastItems(data, driver.UpdateRequest{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("Linux appcast has %d items, want 3", len(items))
	}
	control := filepath.Join(p.releaseDir(), "hello-1.2.0-linux-x64.AppImage.zsync")
	if data, err := os.ReadFile(control); err != nil || string(data) != "delta-control" {
		t.Fatalf("released AppImage control = %q, %v", data, err)
	}
	if data, err := os.ReadFile(control + ".sha256"); err != nil || !strings.HasSuffix(string(data), "  hello-1.2.0-linux-x64.AppImage.zsync\n") {
		t.Fatalf("released control checksum = %q, %v", data, err)
	}
	// First item stays .deb for backwards compatibility with older Linux builds.
	first, err := updates.ParseAppcast(data)
	if err != nil || first != items[0] || !strings.HasSuffix(first.Download, ".deb") {
		t.Fatalf("ParseAppcast = %+v, %v; want .deb first", first, err)
	}
	pub := key.Public().(ed25519.PublicKey)
	wantOrder := []struct{ name, body string }{
		{"hello-1.2.0-linux-x64.deb", "deb-bytes"},
		{"hello-1.2.0-linux-x64.pkg.tar.gz", "arch-bytes"},
		{"hello-1.2.0-linux-x64.AppImage", "appimage-bytes"},
	}
	for i, w := range wantOrder {
		if !strings.HasSuffix(items[i].Download, "/"+w.name) || items[i].Size != int64(len(w.body)) {
			t.Errorf("item[%d] = %+v, want %s", i, items[i], w.name)
		}
		sig, err := base64.StdEncoding.DecodeString(items[i].Signature)
		if err != nil || !ed25519.Verify(pub, []byte(w.body), sig) {
			t.Errorf("item[%d] signature invalid for %s", i, w.name)
		}
	}
}

// keygen prints a key pair and writes nothing.
func TestKeygenPrintsAKeyPair(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	err = keygen()
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(r)
	var public, secret string
	if _, err := fmt.Sscanf(string(out), "public: %s\nsecret: %s\n", &public, &secret); err != nil {
		t.Fatalf("keygen printed %q: %v", out, err)
	}
	pub, err := updatekey.DecodePublic(public)
	if err != nil {
		t.Fatal(err)
	}
	key, err := updatekey.DecodeSecret(secret)
	if err != nil || !key.Public().(ed25519.PublicKey).Equal(pub) {
		t.Fatalf("the secret key %q is not the public one's: %v", secret, err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("keygen wrote %v", files)
	}
}
