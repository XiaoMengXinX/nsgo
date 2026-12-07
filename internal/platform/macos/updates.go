//go:build darwin && !ios && !nsgo_steam && !nsgo_noupdates

package macos

import (
	"log"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
	"github.com/nsgo-dev/nsgo/internal/platform/updates"
)

const sparkleEnabled = true

var sparkleConfig updates.Config
var sparkleFailure string
var sparkleDelegate objc.ID
var sparkleFound, sparkleNotes string

// channelDefault is the user defaults key that keeps the release channel the user chose, which Sparkle's delegate allows besides the default stream.
const channelDefault = "NSGoReleaseChannel"

// sparkleChannel reads the release channel the user chose, "" for the default stream.
func sparkleChannel() string {
	defaults := objc.ID(apple.Class("NSUserDefaults")).Send(sel("standardUserDefaults"))
	return apple.GoString(defaults.Send(sel("stringForKey:"), apple.NSString(channelDefault)))
}

type sparkleSources struct {
	feed     string
	download func(string, int64) string
	close    func()
}

var openSparkleSources func(updates.Config) (sparkleSources, error)

// startSparkle starts the platform updater before the engine's first view.
func startSparkle(c updates.Config) func() {
	sparkleConfig = c
	sparkleFailure = ""
	sparkleFound, sparkleNotes = "", ""
	if !c.Checks(false) {
		return nil
	}
	main := objc.ID(apple.Class("NSBundle")).Send(sel("mainBundle"))
	path := apple.GoString(main.Send(sel("privateFrameworksPath"))) + "/Sparkle.framework"
	framework := objc.ID(apple.Class("NSBundle")).Send(sel("bundleWithPath:"), apple.NSString(path))
	controller := objc.Class(0)
	if framework != 0 && objc.Send[bool](framework, sel("load")) {
		controller = apple.Class("SPUStandardUpdaterController")
	}
	if controller == 0 {
		sparkleFailure = "updates: this direct build's Sparkle.framework could not be loaded"
		log.Printf("nsgo: %s: %s", sparkleFailure, path)
		return nil
	}
	methods := []objc.MethodDef{
		{Cmd: sel("updater:didFindValidUpdate:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID, item objc.ID) {
			sparkleFound = apple.GoString(item.Send(sel("displayVersionString")))
			sparkleNotes = updates.NotesText(apple.GoString(item.Send(sel("itemDescription"))))
			reportSparkle()
		}},
		{Cmd: sel("updaterDidNotFindUpdate:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) { sparkleFound, sparkleNotes = "", ""; reportSparkle() }},
		{Cmd: sel("updater:didAbortWithError:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID, _ objc.ID) { apple.OnMain(reportSparkle) }},
		{Cmd: sel("updaterSettingsChanged:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) { apple.OnMain(reportSparkle) }},
		{Cmd: sel("allowedChannelsForUpdater:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) objc.ID {
			set := objc.ID(apple.Class("NSSet"))
			if channel := sparkleChannel(); channel != "" {
				return set.Send(sel("setWithObject:"), apple.NSString(channel))
			}
			return set.Send(sel("set"))
		}},
	}
	var sources sparkleSources
	if openSparkleSources != nil && c.Mirrors != "" {
		// The universal package sets the final feed in Info.plist after lipo.
		c.Feed = apple.GoString(main.Send(sel("objectForInfoDictionaryKey:"), apple.NSString("SUFeedURL")))
		var err error
		sources, err = openSparkleSources(c)
		if err != nil {
			log.Printf("nsgo: updates: %v", err)
		} else {
			methods = append(methods,
				objc.MethodDef{Cmd: sel("feedURLStringForUpdater:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) objc.ID {
					return apple.NSString(sources.feed)
				}},
				objc.MethodDef{Cmd: sel("updater:willDownloadUpdate:withRequest:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID, item, request objc.ID) {
					original := apple.GoString(request.Send(sel("URL")).Send(sel("absoluteString")))
					if local := sources.download(original, int64(objc.Send[uint64](item, sel("contentLength")))); local != "" {
						request.Send(sel("setURL:"), objc.ID(apple.Class("NSURL")).Send(sel("URLWithString:"), apple.NSString(local)))
						// The relay may wait for several stalled upstreams before returning bytes.
						wait := objc.Send[float64](request, sel("timeoutInterval"))
						request.Send(sel("setTimeoutInterval:"), wait+c.MirrorDownloadWait().Seconds())
					}
				}},
			)
		}
	}
	cls := register("NsgoUpdaterDelegate", apple.Class("NSObject"), []*objc.Protocol{objc.GetProtocol("SPUUpdaterDelegate")}, methods)
	sparkleDelegate = objc.ID(cls).Send(selAlloc).Send(sel("init"))
	sparkle = objc.ID(controller).Send(selAlloc).Send(sel("initWithStartingUpdater:updaterDelegate:userDriverDelegate:"), true, sparkleDelegate, objc.ID(0))
	center := objc.ID(apple.Class("NSNotificationCenter")).Send(sel("defaultCenter"))
	center.Send(sel("addObserver:selector:name:object:"), sparkleDelegate, sel("updaterSettingsChanged:"), apple.NSString("NSUserDefaultsDidChangeNotification"), objc.ID(0))
	return sources.close
}

func sparkleStatus() driver.UpdaterState {
	appStore := sparkleConfig.Channel == "store"
	state := sparkleConfig.State(appStore)
	if appStore {
		return state
	}
	state.NativePreferences = true
	if sparkleFailure != "" {
		state.Managed = driver.UpdateManagedUnavailable
	}
	if sparkle == 0 {
		return state
	}
	updater := sparkle.Send(sel("updater"))
	state.AutomaticChecks = objc.Send[bool](updater, sel("automaticallyChecksForUpdates"))
	state.AutomaticDownloads = objc.Send[bool](updater, sel("automaticallyDownloadsUpdates"))
	state.Channel = sparkleChannel()
	if date := updater.Send(sel("lastUpdateCheckDate")); date != 0 {
		state.LastCheck = time.UnixMilli(int64(objc.Send[float64](date, sel("timeIntervalSince1970")) * 1000))
	}
	state.Available, state.Notes = sparkleFound, sparkleNotes
	return state
}

func reportSparkle() {
	state := sparkleStatus()
	for surface := range surfaces {
		if surface.engine != nil {
			surface.engine.Dispatch(driver.Event{Kind: driver.EventUpdate, Data: &state})
		}
	}
}

func (s *surface) setUpdatePreference(p *driver.UpdatePreference) {
	if sparkle == 0 {
		return
	}
	updater := sparkle.Send(sel("updater"))
	if p.AutomaticChecks != nil {
		updater.Send(sel("setAutomaticallyChecksForUpdates:"), *p.AutomaticChecks)
	}
	if p.AutomaticDownloads != nil {
		updater.Send(sel("setAutomaticallyDownloadsUpdates:"), *p.AutomaticDownloads)
	}
	if p.Channel != nil {
		defaults := objc.ID(apple.Class("NSUserDefaults")).Send(sel("standardUserDefaults"))
		if *p.Channel == "" {
			defaults.Send(sel("removeObjectForKey:"), apple.NSString(channelDefault))
		} else {
			defaults.Send(sel("setObject:forKey:"), apple.NSString(*p.Channel), apple.NSString(channelDefault))
		}
	}
	reportSparkle()
}

func (s *surface) checkForUpdates(background bool, id uint32) {
	if sparkleConfig.Channel == "store" {
		apple.CheckAppStore(sparkleConfig, true, id, s.engine.Dispatch)
		return
	}
	state := sparkleStatus()
	update := driver.Update{App: sparkleConfig.App, Current: sparkleConfig.Version, Managed: state.Managed, Store: state.Store, Err: sparkleFailure}
	ev := driver.Event{Kind: driver.EventUpdate, Count: id, Data: &update}
	if sparkle != 0 {
		ev.Finished = true
		if background {
			sparkle.Send(sel("updater")).Send(sel("checkForUpdatesInBackground"))
		} else {
			sparkle.Send(sel("checkForUpdates:"), objc.ID(0))
		}
	}
	s.engine.Dispatch(ev)
}
