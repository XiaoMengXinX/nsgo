package updates

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/updatedownload"
)

// MirrorDownloadWait is the extra idle time a local Sparkle request needs while
// the relay tries the configured upstreams.
func (c Config) MirrorDownloadWait() time.Duration {
	return time.Duration(strings.Count(c.Mirrors, ",")+1) * updatedownload.MirrorIdleTimeout
}

// An appcast can link to a download on another server. Leave those URLs on
// their own origin instead of passing them to the configured mirrors.
func (c Config) packageMirrors(download string) string {
	if c.Mirrors == "" {
		return ""
	}
	feed, _ := url.Parse(c.Feed)
	asset, err := url.Parse(download)
	if err != nil || asset.Scheme != "https" || asset.User != nil || feed == nil ||
		!strings.EqualFold(asset.Host, feed.Host) {
		return ""
	}
	return c.Mirrors
}

// fetchAppcast reads c's appcast from its sources in order and answers with the
// first that parses, with the items r allows now (ParseAppcastItems).
func fetchAppcast(ctx context.Context, c Config, r driver.UpdateRequest) ([]byte, []Item, error) {
	urls := updatedownload.Sources(c.Feed, c.Mirrors)
	var last error
	for i, source := range urls {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		attempt, cancel := ctx, func() {}
		if i < len(urls)-1 {
			// Leave part of the check's budget for each later source.
			attempt, cancel = context.WithTimeout(ctx, timeout/time.Duration(len(urls)))
		}
		body, err := get(attempt, source)
		cancel()
		if err == nil {
			var items []Item
			items, err = ParseAppcastItems(body, r, time.Now())
			if err == nil {
				return body, items, nil
			}
		}
		last = err
	}
	return nil, nil, last
}
