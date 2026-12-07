//go:build (darwin && !nsgoembed && !nsgowatch && !nsgotui) || (linux && !nsgotui) || (windows && !nsgotui) || android || nsgoandroidhost

package backend

import (
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/platform/updates"
)

// Set by the nsgo tool with -ldflags -X: updateFeed is this target's appcast, updateKey the public key its downloads are signed with, updateMirrors the comma-separated HTTPS prefixes tried before it, updateAutomatic "1" when the app checks on its own, and updateInterval the seconds between automatic checks, "" for a day.
var updateFeed, updateKey, updateMirrors, updateAutomatic, updateChannel, updateInterval = "", "", "", "", "", ""

// updateConfig is how the app updates, as the nsgo tool set it from
// nsgo.yaml's updates; macOS's Sparkle reads its own from Info.plist.
func updateConfig() updates.Config {
	info := core.App()
	c := updates.Config{App: name, ID: id, Version: info.Version, Build: info.Build,
		Feed: updateFeed, Key: updateKey, Mirrors: updateMirrors, Automatic: updateAutomatic == "1", Channel: updateChannel, Development: info.Development}
	if seconds, err := strconv.ParseInt(updateInterval, 10, 64); err == nil && seconds > 0 {
		c.Interval = time.Duration(seconds) * time.Second
	}
	return c
}
