//go:build darwin && !ios && nsgo_update_mirrors && !nsgo_steam

package macos

import "github.com/nsgo-dev/nsgo/internal/platform/updates"

func init() {
	openSparkleSources = func(c updates.Config) (sparkleSources, error) {
		feed, download, close, err := updates.ServeSparkleSources(c)
		return sparkleSources{feed: feed, download: download, close: close}, err
	}
}
