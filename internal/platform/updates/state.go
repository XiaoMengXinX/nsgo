package updates

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// Config is how the app updates, as the nsgo tool sets it from
// nsgo.yaml's updates; nsgo.Run gives it to the backend.
type Config struct {
	// App and ID are the app's name and identifier.
	App, ID string
	// Version is the running version as users see it, and Build the one
	// an appcast item's sparkle:version is compared with: the build
	// number, else Version.
	Version, Build string
	// Feed is this target's appcast, and Key the public EdDSA key its
	// downloads are signed with, in base64.
	Feed, Key string
	// Mirrors is the ordered, comma-separated list of HTTPS reverse proxy prefixes.
	Mirrors string
	// Automatic has the app check on its own: WinSparkle on its schedule,
	// and nsgo.Run once a day as the app starts elsewhere.
	Automatic bool
	// Interval is how long automatic checks leave between them, nsgo.yaml's updates.interval, 0 for a day.
	Interval time.Duration
	// Channel and Development distinguish intentionally disabled builds.
	Channel     string
	Development bool
	// PageOnly means this installation cannot install the appcast package.
	PageOnly bool
	// Store is what installed the app and updates it in nsgo.yaml's
	// place, as the backend finds as the app starts: Google Play or
	// another store on Android, Flatpak or Snap on Linux, TestFlight on
	// iOS. Store installs read no appcast; Google Play supports manual native checks.
	Store string
}

// Checks reports whether the app has anything to check, appStore for iOS,
// which asks the App Store, and elsewhere its appcast. It is constant false in a build of the none channel (built), where the callers' updaters and schedules compile away.
func (c Config) Checks(appStore bool) bool {
	return built && c.checks(appStore)
}

func (c Config) checks(appStore bool) bool {
	managed := c.State(appStore).Managed
	return managed == driver.UpdateManagedSelf || managed == driver.UpdateManagedPage
}

// PlayUpdates reports whether a manual check may enter Google's native update
// flow. Play keeps its own automatic schedule; other stores and disabled or
// development builds never enter this SDK or fall back to an appcast.
func (c Config) PlayUpdates() bool {
	return c.Store == "com.android.vending" && !c.Development && c.Channel != "none" && c.Channel != "steam"
}

// AndroidStore names the store that installed an Android app, which
// updates it, from installer, the installing package: com.android.vending
// for Google Play. It is "" for an APK the user installed through the
// system's package installer, or adb did, and for none known. An
// installer it does not know is a store, so an app never sends a store's
// users to its own downloads, which stores forbid.
func AndroidStore(installer string) string {
	if installer == "" || installer == "com.android.shell" || strings.HasSuffix(installer, ".packageinstaller") {
		return ""
	}
	return installer
}

// RequestOf is what check it asks of an appcast: its Update, else the default stream's releases without phased rollouts.
func RequestOf(it *driver.MountItem) driver.UpdateRequest {
	if it.Update() == nil {
		return driver.UpdateRequest{}
	}
	return *it.Update()
}

// State resolves build and installation facts without network I/O.
func (c Config) State(appStore bool) driver.UpdaterState {
	managed := driver.UpdateManagedSelf
	switch {
	case c.Store != "":
		managed = driver.UpdateManagedStore
	case c.Development:
		managed = driver.UpdateManagedDevelopment
	case c.Channel == "none" || c.Channel == "steam":
		managed = driver.UpdateManagedChannel
	case appStore:
		managed = driver.UpdateManagedPage
	case c.Channel == "store":
		managed = driver.UpdateManagedChannel
	case c.Feed == "":
		managed = driver.UpdateManagedChannel
	case c.PageOnly:
		managed = driver.UpdateManagedPage
	}
	return driver.UpdaterState{Managed: managed, Store: c.Store, AutomaticChecks: c.Automatic && (managed == driver.UpdateManagedSelf || managed == driver.UpdateManagedPage),
		CheckInterval: c.Interval}
}

func (c Config) answer(appStore bool) driver.Update {
	s := c.State(appStore)
	return driver.Update{App: c.App, Current: c.Version, Managed: s.Managed, Store: s.Store}
}
