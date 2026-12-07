package project

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"mime"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"go.yaml.in/yaml/v3"
)

const (
	macOSRuntimeMinimum = "13.0"
	iosRuntimeMinimum   = "15.0"
	assetsDir           = "assets"
	maxWidgets          = 10
)

var (
	assetPackName     = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	packageSlugFormat = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)
	extensionPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	utiPattern        = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	mimePattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]*/[a-z0-9][a-z0-9!#$&^_.+-]*$`)
	schemePattern     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*$`)
	domainPattern     = regexp.MustCompile(`^(\*\.)?[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$`)
	widgetKindPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	appGroupPattern   = regexp.MustCompile(`^group\.[A-Za-z0-9][A-Za-z0-9.-]*$`)
	webLocalePattern  = regexp.MustCompile(`^[A-Za-z]{2,3}(?:_[A-Za-z]{4})?(?:_(?:[A-Za-z]{2}|[0-9]{3}))?$`)
	keychainGroupPart = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(\.[A-Za-z0-9][A-Za-z0-9_-]*)*$`)
	appleTeamPrefix   = regexp.MustCompile(`^[A-Z0-9]{10}\.`)

	webImageExts = []string{".png", ".jpg", ".jpeg", ".webp", ".gif"}

	widgetFamilies = []string{"small", "medium", "large", "extra_large", "circular", "rectangular", "inline"}

	systemSchemes = map[string]bool{
		"http": true, "https": true, "file": true, "ftp": true, "mailto": true, "tel": true, "sms": true, "facetime": true,
		"data": true, "about": true, "blob": true, "javascript": true, "asset": true, "x-apple-helpviewer": true,
	}

	iosOrientations = []string{"portrait", "portrait_upside_down", "landscape_left", "landscape_right"}

	linuxMainCategories = []string{"AudioVideo", "Audio", "Video", "Development", "Education", "Game", "Graphics", "Network", "Office", "Science", "Settings", "System", "Utility"}

	linuxAdditionalCategories = []string{
		"Building", "Debugger", "IDE", "GUIDesigner", "Profiling", "RevisionControl", "Translation",
		"Calendar", "ContactManagement", "Database", "Dictionary", "Chart", "Email", "Finance", "FlowChart", "PDA", "ProjectManagement", "Presentation", "Spreadsheet", "WordProcessor",
		"2DGraphics", "VectorGraphics", "RasterGraphics", "3DGraphics", "Scanning", "OCR", "Photography", "Publishing", "Viewer",
		"TextTools", "DesktopSettings", "HardwareSettings", "Printing", "PackageManager",
		"Dialup", "InstantMessaging", "Chat", "IRCClient", "Feed", "FileTransfer", "HamRadio", "News", "P2P", "RemoteAccess", "Telephony", "TelephonyTools", "VideoConference", "WebBrowser", "WebDevelopment",
		"Midi", "Mixer", "Sequencer", "Tuner", "TV", "AudioVideoEditing", "Player", "Recorder", "DiscBurning",
		"ActionGame", "AdventureGame", "ArcadeGame", "BoardGame", "BlocksGame", "CardGame", "KidsGame", "LogicGame", "RolePlaying", "Shooter", "Simulation", "SportsGame", "StrategyGame",
		"Art", "Construction", "Music", "Languages", "ArtificialIntelligence", "Astronomy", "Biology", "Chemistry", "ComputerScience", "DataVisualization", "Economy", "Electricity", "Geography", "Geology", "Geoscience", "History", "Humanities", "ImageProcessing", "Literature", "Maps", "Math", "NumericalAnalysis", "MedicalSoftware", "Physics", "Robotics", "Spirituality", "Sports", "ParallelComputing",
		"Amusement", "Archiving", "Compression", "Electronics", "Emulator", "Engineering", "FileTools", "FileManager", "TerminalEmulator", "Filesystem", "Monitor", "Security", "Accessibility", "Calculator", "Clock", "TextEditor", "Documentation", "Adult",
		"Core", "KDE", "GNOME", "XFCE", "DDE", "LXQt", "GTK", "Qt", "Motif", "Java", "ConsoleOnly",
	}

	linuxReservedCategories = []string{"Screensaver", "TrayIcon", "Applet", "Shell"}
)

// AppleVersion parses a 1-to-3-part numeric Apple OS version string.
func AppleVersion(value string) ([3]uint32, bool) {
	var numbers [3]uint32
	parts := strings.Split(value, ".")
	if len(parts) > len(numbers) {
		return numbers, false
	}
	for i, part := range parts {
		if part == "" {
			return numbers, false
		}
		for _, c := range part {
			if c < '0' || c > '9' {
				return numbers, false
			}
		}
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return numbers, false
		}
		numbers[i] = uint32(n)
	}
	return numbers, true
}

// ValidateChannel refuses a channel updates.channel or -channel cannot name.
func ValidateChannel(channel string) error {
	switch channel {
	case "", ChannelDirect, ChannelStore, ChannelSteam, ChannelNone:
		return nil
	}
	return fmt.Errorf("updates: channel %q is not direct, store, steam or none", channel)
}

// ValidateSkipInstallers checks desktop system names for build.skip_installers.
func ValidateSkipInstallers(systems []string) error {
	for _, system := range systems {
		switch system {
		case "macos", "windows", "linux":
		default:
			return fmt.Errorf("unknown desktop system %q; use macos, windows or linux", system)
		}
	}
	return nil
}

// ValidTag reports whether tag is a valid Go build tag: letters, digits,
// underscores and dots.
func ValidTag(tag string) bool {
	if tag == "" {
		return false
	}
	for _, r := range tag {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// ValidateAppImageUpdate checks an AppImage update locator string.
func ValidateAppImageUpdate(info string) error {
	if info == "" {
		return nil
	}
	if strings.ContainsAny(info, "\x00\r\n") {
		return errors.New("contains a NUL or line break")
	}
	parts := strings.Split(info, "|")
	switch parts[0] {
	case "zsync":
		if len(parts) == 2 {
			u, err := url.Parse(parts[1])
			if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Fragment == "" {
				return nil
			}
		}
		return errors.New("use zsync| followed by an absolute HTTP or HTTPS control-file URL without a fragment")
	case "gh-releases-zsync":
		if len(parts) == 5 && parts[1] != "" && parts[2] != "" && parts[3] != "" && parts[4] != "" && !strings.ContainsAny(parts[1]+parts[2], "/\\") {
			return nil
		}
		return errors.New("use gh-releases-zsync|owner|repository|tag|filename-pattern")
	default:
		return errors.New("transport must be zsync or gh-releases-zsync")
	}
}

// ValidateLinuxDeps rejects blank entries and line breaks in Linux package
// dependency lists.
func ValidateLinuxDeps(field string, depends, recommends LinuxDeps) error {
	for _, key := range []struct {
		name   string
		values []string
	}{
		{"depends.deb", depends.Deb},
		{"depends.arch", depends.Arch},
		{"recommends.deb", recommends.Deb},
		{"recommends.arch", recommends.Arch},
	} {
		for i, value := range key.values {
			if strings.TrimSpace(value) == "" {
				return fmt.Errorf("%s.%s entry %d is empty", field, key.name, i+1)
			}
			if strings.ContainsAny(value, "\r\n") {
				return fmt.Errorf("%s.%s entry %d contains a line break", field, key.name, i+1)
			}
		}
	}
	return nil
}

func (c *Config) minimumVersion(key, floor string) (string, error) {
	value, exists := c.Apple.Info[key]
	if !exists {
		return floor, nil
	}
	text, ok := value.(string)
	parsed, valid := AppleVersion(text)
	baseline, _ := AppleVersion(floor)
	if !ok || !valid {
		return "", fmt.Errorf("apple.info.%s: write a version string of one to three numbers, from the runtime minimum %s up", key, floor)
	}
	if slices.Compare(parsed[:], baseline[:]) < 0 {
		return "", fmt.Errorf("apple.info.%s: %q is below the runtime minimum %s", key, text, floor)
	}
	return text, nil
}

func (c *Config) validateAppleMinimums() error {
	for _, item := range [][2]string{
		{"LSMinimumSystemVersion", macOSRuntimeMinimum},
		{"MinimumOSVersion", iosRuntimeMinimum},
	} {
		if _, err := c.minimumVersion(item[0], item[1]); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateIPadMultitasking() error {
	seen := make(map[string]bool, len(c.Apple.Orientations))
	for _, orientation := range c.Apple.Orientations {
		if !slices.Contains(iosOrientations, orientation) {
			return fmt.Errorf("nsgo.yaml: apple.orientations has %q; use portrait, portrait_upside_down, landscape_left or landscape_right", orientation)
		}
		if seen[orientation] {
			return fmt.Errorf("nsgo.yaml: apple.orientations repeats %q", orientation)
		}
		seen[orientation] = true
	}
	if !c.IOSRequiresFullScreen() && len(c.Apple.Orientations) > 0 && len(c.Apple.Orientations) < len(iosOrientations) {
		return fmt.Errorf("nsgo.yaml: apple.requires_full_screen is false, so apple.orientations must list all four orientations, as an iPad app that multitasks supports each; leave it out to declare them all")
	}
	for _, k := range [][2]string{
		{"UIRequiresFullScreen", "apple.requires_full_screen"},
		{"UISupportedInterfaceOrientations~ipad", "apple.orientations"},
		{"UIApplicationSupportsMultipleScenes", "apple.multiple_scenes"},
	} {
		if _, ok := c.Apple.Info[k[0]]; ok {
			return fmt.Errorf("nsgo.yaml: apple.info sets %s, which the iOS package writes; set %s instead", k[0], k[1])
		}
	}
	return nil
}

func validateAllowResources(paths []string) error {
	for _, entry := range paths {
		name := strings.TrimSuffix(entry, "/")
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:*?[]{}\x00\r\n") {
			return fmt.Errorf("nsgo.yaml: build.allow_resources entry %q must be an exact project-relative path with forward slashes and no globs", entry)
		}
	}
	return nil
}

func (c *Config) validateAssetPacks() error {
	names := map[string]bool{}
	for i := range c.Mobile.AssetPacks {
		pack := &c.Mobile.AssetPacks[i]
		if pack.Name == "base" || !assetPackName.MatchString(pack.Name) || names[pack.Name] {
			return fmt.Errorf("mobile.asset_packs has invalid or duplicate name %q", pack.Name)
		}
		names[pack.Name] = true
		switch pack.Delivery {
		case "install-time", "fast-follow":
		default:
			return fmt.Errorf("mobile.asset_packs %s: delivery must be install-time or fast-follow", pack.Name)
		}
		if pack.Dir == "" {
			return fmt.Errorf("mobile.asset_packs %s needs a dir", pack.Name)
		}
		pack.Dir = c.Resolve(pack.Dir)
		info, err := os.Lstat(pack.Dir)
		if err != nil {
			return fmt.Errorf("mobile.asset_packs %s: %w", pack.Name, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			name, err := filepath.Rel(c.Dir, pack.Dir)
			if err != nil || !filepath.IsLocal(name) {
				name = filepath.Base(pack.Dir)
			}
			return fmt.Errorf("mobile.asset_packs %s: %q is a symbolic link; use a real directory", pack.Name, filepath.ToSlash(name))
		}
		if !info.IsDir() {
			return fmt.Errorf("mobile.asset_packs %s: %s must be a directory", pack.Name, rel(pack.Dir))
		}
	}
	return nil
}

func (c *Config) validateLicenses() error {
	for _, rule := range []struct{ name, value string }{
		{"unknown", c.Licenses.Unknown},
		{"copyleft", c.Licenses.Copyleft},
	} {
		switch rule.value {
		case "", "error", "warn":
		default:
			return fmt.Errorf("licenses.%s is %q; use error or warn", rule.name, rule.value)
		}
	}
	for _, module := range c.Licenses.Allow {
		if module == "" || len(strings.Fields(module)) != 1 || strings.TrimSpace(module) != module {
			return fmt.Errorf("licenses.allow needs exact module paths, got %q", module)
		}
	}
	return nil
}

// ValidateWebURL checks that raw is empty or an absolute http or https URL
// suitable for canonical and Open Graph links.
func ValidateWebURL(raw string) error {
	if raw == "" {
		return nil
	}
	if strings.Contains(raw, "\\") || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("web.url %q must be an absolute http or https URL", raw)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Fragment != "" {
		return fmt.Errorf("web.url %q must be an absolute http or https URL", raw)
	}
	return nil
}

// ValidateWebLocale checks that raw is empty or an Open Graph locale such as
// en_US or zh_CN.
func ValidateWebLocale(raw string) error {
	if raw == "" {
		return nil
	}
	if !webLocalePattern.MatchString(raw) {
		return fmt.Errorf("web.locale %q must be an Open Graph locale such as en_US or zh_CN", raw)
	}
	return nil
}

func (c *Config) validateWeb() error {
	switch c.Web.Storage {
	case "", "localstorage", "indexeddb":
	default:
		return fmt.Errorf("web.storage is %q; use localstorage or indexeddb", c.Web.Storage)
	}
	if err := ValidateWebURL(c.Web.URL); err != nil {
		return err
	}
	if err := ValidateWebLocale(c.Web.Locale); err != nil {
		return err
	}
	if c.Web.Image != "" {
		c.Web.Image = c.Resolve(c.Web.Image)
		info, err := os.Stat(c.Web.Image)
		if err != nil {
			return fmt.Errorf("web.image: %w", err)
		}
		if info.IsDir() {
			return fmt.Errorf("web.image: %s is a directory", rel(c.Web.Image))
		}
		if ext := strings.ToLower(filepath.Ext(c.Web.Image)); !slices.Contains(webImageExts, ext) {
			return fmt.Errorf("web.image: %s is not %s", rel(c.Web.Image), strings.Join(webImageExts, ", "))
		}
	}
	if err := c.validateWebHead(); err != nil {
		return err
	}
	if err := c.validateWebOffline(); err != nil {
		return err
	}
	return nil
}

var preflightRulePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func (c *Config) validateCompliance() error {
	for rule, reason := range c.Compliance.GooglePlay.Acknowledged {
		if !preflightRulePattern.MatchString(rule) {
			return fmt.Errorf("compliance.google_play.acknowledged has invalid rule ID %q", rule)
		}
		if strings.TrimSpace(reason) == "" {
			return fmt.Errorf("compliance.google_play.acknowledged.%s needs a reason", rule)
		}
		if strings.ContainsAny(reason, "\r\n") {
			return fmt.Errorf("compliance.google_play.acknowledged.%s reason must be a single line", rule)
		}
	}
	return nil
}

func (c *Config) validateLaunchScreen() error {
	s := c.LaunchScreen
	if s == nil {
		return nil
	}
	if s.Background == "" && s.Image == "" {
		return fmt.Errorf("launch_screen needs a background or image")
	}
	if (s.Dark.Background != "" && s.Background == "") || (s.Dark.Image != "" && s.Image == "") || (s.Dark.Progress != "" && s.Progress == "") {
		return fmt.Errorf("launch_screen.dark overrides a background, image or progress set in launch_screen")
	}
	if _, ok := c.Apple.Info["UILaunchScreen"]; ok {
		return fmt.Errorf("launch_screen and apple.info.UILaunchScreen both set the iOS launch screen")
	}
	if err := c.resolveLaunchAppearance("launch_screen", &s.LaunchAppearance); err != nil {
		return err
	}
	return c.resolveLaunchAppearance("launch_screen.dark", &s.Dark)
}

func (c *Config) resolveLaunchAppearance(key string, a *LaunchAppearance) error {
	if a.Background != "" {
		if _, ok := parseLaunchColor(a.Background); !ok {
			return fmt.Errorf("%s.background: %q is not a #RRGGBB color", key, a.Background)
		}
	}
	if a.Progress != "" {
		if _, ok := parseLaunchColor(a.Progress); !ok {
			return fmt.Errorf("%s.progress: %q is not a #RRGGBB color", key, a.Progress)
		}
	}
	if a.Image != "" {
		a.Image = c.Resolve(a.Image)
		if _, err := os.Stat(a.Image); err != nil {
			return fmt.Errorf("%s.image: %w", key, err)
		}
	}
	return nil
}

func (c *Config) validateFileTypes() error {
	seen := map[string]bool{}
	for i := range c.FileTypes {
		f := &c.FileTypes[i]
		key := fmt.Sprintf("file_types[%d]", i)
		if f.Folders {
			if f.Name == "" {
				f.Name = "Folder"
			}
			if len(f.Extensions) > 0 {
				return fmt.Errorf("%s: folders cannot also list extensions", key)
			}
			if len(f.Conforms) > 0 {
				return fmt.Errorf("%s: folders uses public.folder and cannot set conforms", key)
			}
			if f.ID != "" && f.ID != "public.folder" {
				return fmt.Errorf("%s.id %q: folders uses public.folder", key, f.ID)
			}
			f.ID = "public.folder"
		} else {
			if f.Name == "" {
				return fmt.Errorf("%s.name is required", key)
			}
			if len(f.Extensions) == 0 {
				return fmt.Errorf("%s.extensions is required", key)
			}
			for _, ext := range f.Extensions {
				if !extensionPattern.MatchString(ext) {
					return fmt.Errorf("%s.extensions: %q is not an extension; write flow, not .flow", key, ext)
				}
			}
			if f.ID == "" {
				f.ID = c.ID + "." + strings.ToLower(f.Extensions[0])
			}
		}
		for _, m := range f.MIME {
			if !mimePattern.MatchString(m) {
				return fmt.Errorf("%s.mime: %q is not a media type, as video/mp4", key, m)
			}
		}
		if !utiPattern.MatchString(f.ID) {
			return fmt.Errorf("%s.id %q is not a type identifier, as com.example.app.doc", key, f.ID)
		}
		if seen[f.ID] {
			return fmt.Errorf("%s: the type %q is listed twice", key, f.ID)
		}
		seen[f.ID] = true
		switch f.Role {
		case "", "editor", "viewer":
		default:
			return fmt.Errorf("%s.role is %q; use editor, viewer or leave it out", key, f.Role)
		}
		for _, conf := range f.Conforms {
			if !utiPattern.MatchString(conf) {
				return fmt.Errorf("%s.conforms: %q is not a type identifier, as public.data", key, conf)
			}
		}
		if f.Icon != "" {
			f.Icon = c.Resolve(f.Icon)
			if ext := filepath.Ext(f.Icon); ext != ".icns" && ext != ".png" {
				return fmt.Errorf("%s.icon: %s is neither an .icns nor a .png", key, rel(f.Icon))
			}
			if _, err := os.Stat(f.Icon); err != nil {
				return fmt.Errorf("%s.icon: %w", key, err)
			}
		}
	}
	return nil
}

func (c *Config) validateURLSchemes() error {
	seen := map[string]bool{}
	for i, s := range c.URLSchemes {
		key := fmt.Sprintf("url_schemes[%d]", i)
		if !schemePattern.MatchString(s) {
			return fmt.Errorf("%s: %q is not a URL scheme; write myapp, not myapp://", key, s)
		}
		if len(s) < 2 {
			return fmt.Errorf("%s: %q is a Windows drive's letter; choose a longer scheme", key, s)
		}
		s = strings.ToLower(s)
		if systemSchemes[s] {
			return fmt.Errorf("%s: %q belongs to the system; choose a scheme of the app's own, as its name", key, s)
		}
		if seen[s] {
			return fmt.Errorf("%s: the scheme %q is listed twice", key, s)
		}
		seen[s] = true
		c.URLSchemes[i] = s
	}
	return nil
}

func (c *Config) validateBeforeUninstall() error {
	for i, arg := range c.Windows.BeforeUninstall {
		if strings.TrimSpace(arg) == "" || strings.ContainsRune(arg, 0) {
			return fmt.Errorf("windows.before_uninstall entry %d is blank; list the arguments the uninstaller runs the app with, such as [--restore]", i+1)
		}
	}
	return nil
}

func (c *Config) validateAppLinks() error {
	seen := map[string]bool{}
	for i, raw := range c.AppLinks {
		domain := strings.ToLower(raw)
		if strings.HasPrefix(domain, "*.") || !domainPattern.MatchString(domain) || len(domain) > 253 || net.ParseIP(domain) != nil {
			return fmt.Errorf("app_links[%d] %q is not an explicit DNS host; write example.com without a scheme, path, port or wildcard", i, raw)
		}
		for label := range strings.SplitSeq(domain, ".") {
			if len(label) > 63 {
				return fmt.Errorf("app_links[%d] %q has a DNS label longer than 63 bytes", i, raw)
			}
		}
		if seen[domain] {
			return fmt.Errorf("app_links[%d]: the host %q is listed twice", i, domain)
		}
		seen[domain] = true
		c.AppLinks[i] = domain
	}
	return nil
}

func (c *Config) validatePackage() error {
	if c.Package == "" {
		return nil
	}
	if !packageSlugFormat.MatchString(c.Package) || strings.Contains(c.Package, "--") {
		return fmt.Errorf("package %q must be at least two lowercase ASCII letters, digits or single hyphens, starting and ending with a letter or digit", c.Package)
	}
	base := strings.ToUpper(c.Package)
	if slices.Contains([]string{"CON", "PRN", "AUX", "NUL", "UNINSTALL", "APPRUN"}, base) || len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9' {
		return fmt.Errorf("package %q is a reserved name", c.Package)
	}
	return nil
}

func (c *Config) validateCommands() error {
	pkgSlug := c.PackageSlug()
	for i, cmd := range c.Commands {
		if !ValidCommandName(cmd.Name) {
			return fmt.Errorf("commands entry %d: name %q must be letters, digits, '-' and '_', starting with a letter or a digit", i+1, cmd.Name)
		}
		base := strings.ToUpper(cmd.Name)
		if slices.Contains([]string{"CON", "PRN", "AUX", "NUL"}, base) || len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9' {
			return fmt.Errorf("commands: %s is a reserved Windows file name", cmd.Name)
		}
		for _, taken := range []string{c.Name, pkgSlug, "Uninstall", "AppRun"} {
			if strings.EqualFold(cmd.Name, taken) {
				if strings.EqualFold(taken, pkgSlug) && !strings.EqualFold(c.Name, taken) {
					return fmt.Errorf("commands: %s is the name of the app's own %s; name the command another way or set package in nsgo.yaml", cmd.Name, takenFile(c.Name, pkgSlug, taken))
				}
				return fmt.Errorf("commands: %s is the name of the app's own %s; name the command another way", cmd.Name, takenFile(c.Name, pkgSlug, taken))
			}
		}
		for _, other := range c.Commands[:i] {
			if strings.EqualFold(cmd.Name, other.Name) {
				return fmt.Errorf("commands: %s and %s name the same file", other.Name, cmd.Name)
			}
		}
		if cmd.Package == "" || strings.HasPrefix(cmd.Package, "-") || strings.Contains(cmd.Package, "...") || strings.ContainsAny(cmd.Package, " \t\r\n") {
			return fmt.Errorf("commands: %s's package %q is not one Go package's path", cmd.Name, cmd.Package)
		}
	}
	return nil
}

// validateDevServices checks dev.services and dev.env, and makes each service's watch paths absolute.
func (c *Config) validateDevServices() error {
	for i := range c.Dev.Services {
		s := &c.Dev.Services[i]
		if !ValidCommandName(s.Name) {
			return fmt.Errorf("dev.services entry %d: name %q must be letters, digits, '-' and '_', starting with a letter or a digit", i+1, s.Name)
		}
		for _, other := range c.Dev.Services[:i] {
			if other.Name == s.Name {
				return fmt.Errorf("dev.services: two services are named %s", s.Name)
			}
		}
		if strings.TrimSpace(s.Run) == "" {
			return fmt.Errorf("dev.services: %s has no run command", s.Name)
		}
		if err := validateDevReady(s.Ready); err != nil {
			return fmt.Errorf("dev.services: %s's ready %q %w", s.Name, s.Ready, err)
		}
		for j, w := range s.Watch {
			if w == "" {
				return fmt.Errorf("dev.services: %s's watch entry %d is empty", s.Name, j+1)
			}
			s.Watch[j] = c.Resolve(w)
		}
	}
	for name := range c.Dev.Env {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return fmt.Errorf("dev.env: %q is not an environment variable's name", name)
		}
	}
	return nil
}

// DevReadyCommand reports whether a dev service's ready is a command line, which has a space, rather than a host:port or a URL, which have none.
func DevReadyCommand(ready string) bool { return strings.ContainsAny(ready, " \t") }

// validateDevReady checks a dev service's ready: empty, a command line, a host:port or an http or https URL.
func validateDevReady(ready string) error {
	if ready == "" || DevReadyCommand(ready) {
		return nil
	}
	if strings.Contains(ready, "://") {
		u, err := url.Parse(ready)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("must be an http or https URL, or a host:port")
		}
		return nil
	}
	host, port, err := net.SplitHostPort(ready)
	if err != nil || host == "" {
		return errors.New("must be a host:port, such as 127.0.0.1:5432, an http or https URL, or a command line with its arguments")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return errors.New("has no port from 1 to 65535")
	}
	return nil
}

// ValidCommandName reports whether name is letters, digits, '-' and '_' and
// starts with a letter or a digit, so it is a safe executable or extension name
// on every platform.
func ValidCommandName(name string) bool {
	for i, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || i > 0 && (r == '-' || r == '_')) {
			return false
		}
	}
	return name != ""
}

func takenFile(name, pkgSlug, taken string) string {
	switch taken {
	case name:
		return "executable"
	case pkgSlug:
		return "command in /usr/bin"
	case "Uninstall":
		return "Windows uninstaller"
	}
	return "AppImage entry point"
}

func (c *Config) validateAndroidShareTypes() error {
	seen := make(map[string]bool, len(c.Android.ShareTypes))
	for i, value := range c.Android.ShareTypes {
		media, params, err := mime.ParseMediaType(value)
		major, minor, pair := strings.Cut(media, "/")
		wildcard := media == "*/*" || !strings.Contains(major, "*") &&
			(minor == "*" || !strings.Contains(minor, "*"))
		if err != nil || !pair || major == "" || minor == "" || len(params) != 0 || !wildcard {
			return fmt.Errorf("android.share_types: %q needs a MIME type, such as text/plain or image/*", value)
		}
		if seen[media] {
			return fmt.Errorf("android.share_types: duplicate MIME type %q", media)
		}
		seen[media] = true
		c.Android.ShareTypes[i] = media
	}
	return nil
}

func (c *Config) validateAndroidPlayGames() error {
	id := strings.TrimSpace(c.Android.PlayGames.ServerClientID)
	if id == "" {
		c.Android.PlayGames.ServerClientID = ""
		return nil
	}
	for _, r := range id {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("android.play_games.server_client_id: %q must not contain spaces or control characters", id)
		}
	}
	c.Android.PlayGames.ServerClientID = id
	return nil
}

func (c *Config) validateIOSShareTypes() error {
	seen := map[string]bool{}
	for _, uti := range c.Apple.ShareTypes {
		if !utiPattern.MatchString(uti) {
			return fmt.Errorf("apple.share_types: %q needs a uniform type identifier, as public.url", uti)
		}
		if seen[uti] {
			return fmt.Errorf("apple.share_types: duplicate type %q", uti)
		}
		seen[uti] = true
	}
	if c.Apple.ShareOpenApp {
		if len(c.Apple.ShareTypes) == 0 {
			return errors.New("apple.share_open_app: the app has no share extension; set apple.share_types")
		}
		if len(c.URLSchemes) == 0 {
			return errors.New("apple.share_open_app: the share extension opens the app through its URL scheme; set url_schemes")
		}
	}
	return nil
}

func (c *Config) validateWidgets() error {
	limit := maxWidgets
	if c.LiveActivities.Enabled {
		limit = maxWidgets - 1
	}
	if len(c.Widgets) > limit {
		return fmt.Errorf("widgets lists %d kinds, more than the %d a widget extension holds", len(c.Widgets), limit)
	}
	seen := map[string]bool{}
	for i, w := range c.Widgets {
		if !widgetKindPattern.MatchString(w.Kind) {
			return fmt.Errorf("widgets[%d].kind %q is not a kind: letters, digits, '.', '_' and '-', up to 64", i, w.Kind)
		}
		if seen[w.Kind] {
			return fmt.Errorf("widgets[%d]: the kind %q is listed twice", i, w.Kind)
		}
		seen[w.Kind] = true
		for _, f := range w.Families {
			if !slices.Contains(widgetFamilies, f) {
				return fmt.Errorf("widgets[%d].families: %q is none of %s", i, f, strings.Join(widgetFamilies, ", "))
			}
		}
	}
	if g := c.Apple.AppGroup; g != "" && !appGroupPattern.MatchString(g) {
		return fmt.Errorf("apple.app_group %q is not an app group, as group.com.example.app", g)
	}
	if s := c.Apple.ServicesID; s != "" {
		if !utiPattern.MatchString(s) {
			return fmt.Errorf("apple.services_id %q is not a reverse-DNS identifier, as %s.web", s, c.ID)
		}
		if s == c.ID {
			return fmt.Errorf("apple.services_id %q must differ from the app's bundle ID", s)
		}
	}
	return nil
}

func (c *Config) validateKeychainAccessGroups() error {
	seen := make(map[string]bool, len(c.Apple.KeychainAccessGroups))
	for i, raw := range c.Apple.KeychainAccessGroups {
		if raw == "" || strings.ContainsAny(raw, " \t\r\n\x00") {
			return fmt.Errorf("apple.keychain_access_groups[%d]: %q is not a keychain access group", i, raw)
		}
		trimmed, hasVar := strings.CutPrefix(raw, "$(AppIdentifierPrefix)")
		suffix := trimmed
		if !hasVar && appleTeamPrefix.MatchString(trimmed) {
			suffix = trimmed[11:]
		}
		if suffix != "*" && !keychainGroupPart.MatchString(suffix) {
			return fmt.Errorf("apple.keychain_access_groups[%d]: %q is not a keychain access group, as dev.example.shared or ABCDE12345.dev.example.shared", i, raw)
		}
		if seen[trimmed] {
			return fmt.Errorf("apple.keychain_access_groups[%d]: %q is listed twice", i, raw)
		}
		seen[trimmed] = true
	}
	return nil
}

func (c *Config) validateAppClip() error {
	clip := c.AppClip
	if clip == nil {
		return nil
	}
	if clip.Name == "" {
		clip.Name = c.Name + " Clip"
	}
	if clip.ID == "" {
		clip.ID = c.ID + ".Clip"
	}
	if !strings.HasPrefix(clip.ID, c.ID+".") || !utiPattern.MatchString(clip.ID) {
		return fmt.Errorf("app_clip.id %q is not under the app's ID, as %s.Clip", clip.ID, c.ID)
	}
	if clip.Main == "" {
		clip.Main = "."
	}
	if clip.Minimum == "" {
		clip.Minimum = "16.0"
	}
	if version, ok := AppleVersion(clip.Minimum); !ok || version[0] < 16 {
		return fmt.Errorf("app_clip.minimum %q is not an iOS version from 16.0", clip.Minimum)
	} else if !strings.Contains(clip.Minimum, ".") {
		clip.Minimum += ".0"
	}
	for i, d := range clip.Domains {
		if !domainPattern.MatchString(d) {
			return fmt.Errorf("app_clip.domains[%d] %q is not a domain; write example.com, not https://example.com", i, d)
		}
	}
	return nil
}

func (c *Config) validateQuickLook() error {
	if err := c.validateQuickLookExtension(c.QuickLook, "quicklook", "quicklook"); err != nil {
		return err
	}
	if err := c.validateQuickLookExtension(c.QuickLookThumbnail, "quicklook_thumbnail", "thumbnail"); err != nil {
		return err
	}
	if c.QuickLook != nil && c.QuickLookThumbnail != nil && c.QuickLook.ID == c.QuickLookThumbnail.ID {
		return fmt.Errorf("quicklook_thumbnail.id %q collides with the QuickLook preview extension's bundle ID", c.QuickLookThumbnail.ID)
	}
	return nil
}

func (c *Config) validateKeyboard() error {
	kb := c.Keyboard
	if kb == nil {
		return nil
	}
	if kb.Main == "" || strings.HasPrefix(kb.Main, "-") || strings.Contains(kb.Main, "...") || strings.ContainsAny(kb.Main, " \t\r\n") {
		return fmt.Errorf("keyboard.main %q is not one Go package's path", kb.Main)
	}
	if kb.ID == "" {
		kb.ID = c.ID + ".keyboard"
	}
	if !strings.HasPrefix(kb.ID, c.ID+".") || !utiPattern.MatchString(kb.ID) {
		return fmt.Errorf("keyboard.id %q is not under the app's ID, as %s.keyboard", kb.ID, c.ID)
	}
	if len(c.Widgets) > 0 && kb.ID == c.ID+".widgets" {
		return fmt.Errorf("keyboard.id %q collides with the widget extension's bundle ID", kb.ID)
	}
	if len(c.Apple.ShareTypes) > 0 && kb.ID == c.ID+".share" {
		return fmt.Errorf("keyboard.id %q collides with the share extension's bundle ID", kb.ID)
	}
	if c.QuickLook != nil && kb.ID == c.QuickLook.ID {
		return fmt.Errorf("keyboard.id %q collides with the QuickLook preview extension's bundle ID", kb.ID)
	}
	if c.QuickLookThumbnail != nil && kb.ID == c.QuickLookThumbnail.ID {
		return fmt.Errorf("keyboard.id %q collides with the QuickLook thumbnail extension's bundle ID", kb.ID)
	}
	if c.AppClip != nil && kb.ID == c.AppClip.ID {
		return fmt.Errorf("keyboard.id %q collides with the App Clip's bundle ID", kb.ID)
	}
	if kb.Name == "" {
		kb.Name = c.Name
	}
	if strings.ContainsAny(kb.Name, "\r\n") {
		return fmt.Errorf("keyboard.name %q must be a single line", kb.Name)
	}
	if kb.Language == "" {
		kb.Language = "mul"
	}
	if strings.ContainsAny(kb.Language, " \t\r\n<>\"&") {
		return fmt.Errorf("keyboard.language %q is not a valid language tag", kb.Language)
	}
	if kb.Layout == "" {
		kb.Layout = "default"
	}
	if strings.ContainsAny(kb.Layout, " \t\r\n<>\"&") {
		return fmt.Errorf("keyboard.layout %q is not a valid keyboard layout name", kb.Layout)
	}
	if strings.ContainsAny(kb.Symbol, "\r\n") {
		return fmt.Errorf("keyboard.symbol %q must be a single line", kb.Symbol)
	}
	if strings.ContainsAny(kb.Description, "\r\n") {
		return fmt.Errorf("keyboard.description must be a single line")
	}
	return nil
}

// validateQuickLookExtension checks the QuickLook extension of nsgo.yaml's
// key, whose bundle ID is <app id>.<suffix> by default.
func (c *Config) validateQuickLookExtension(ql *QuickLook, key, suffix string) error {
	if ql == nil {
		return nil
	}
	if ql.Main == "" || strings.HasPrefix(ql.Main, "-") || strings.Contains(ql.Main, "...") || strings.ContainsAny(ql.Main, " \t\r\n") {
		return fmt.Errorf("%s.main %q is not one Go package's path", key, ql.Main)
	}
	if ql.ID == "" {
		ql.ID = c.ID + "." + suffix
	}
	if !strings.HasPrefix(ql.ID, c.ID+".") || !utiPattern.MatchString(ql.ID) {
		return fmt.Errorf("%s.id %q is not under the app's ID, as %s.%s", key, ql.ID, c.ID, suffix)
	}
	if len(c.Widgets) > 0 && ql.ID == c.ID+".widgets" {
		return fmt.Errorf("%s.id %q collides with the widget extension's bundle ID", key, ql.ID)
	}
	if len(ql.Types) == 0 {
		for _, f := range c.FileTypes {
			if f.Folders {
				continue
			}
			ql.Types = append(ql.Types, f.ID)
		}
	}
	if len(ql.Types) == 0 {
		return fmt.Errorf("%s needs types or file_types", key)
	}
	seen := make(map[string]bool, len(ql.Types))
	for i, uti := range ql.Types {
		if !utiPattern.MatchString(uti) {
			return fmt.Errorf("%s.types[%d]: %q is not a uniform type identifier, as %s.doc", key, i, uti, c.ID)
		}
		if seen[uti] {
			return fmt.Errorf("%s.types[%d]: the type %q is listed twice", key, i, uti)
		}
		seen[uti] = true
	}
	for i, pattern := range ql.Resources {
		if err := validateGlobPattern(pattern, "fonts/**"); err != nil {
			return fmt.Errorf("%s.resources[%d] %q: %w", key, i, pattern, err)
		}
	}
	return nil
}

func (c *Config) validatePrivacy() error {
	for name, reasons := range c.Apple.Privacy.AccessedAPIs {
		if !strings.HasPrefix(name, "NSPrivacyAccessedAPICategory") {
			return fmt.Errorf("apple.privacy.accessed_apis: %q is not an NSPrivacyAccessedAPICategory", name)
		}
		if len(reasons) == 0 || slices.Contains(reasons, "") {
			return fmt.Errorf("apple.privacy.accessed_apis: %s needs its reasons, such as E174.1", name)
		}
	}
	for i, item := range c.Apple.Privacy.CollectedData {
		if s, _ := item["NSPrivacyCollectedDataType"].(string); s == "" {
			return fmt.Errorf("apple.privacy.collected_data[%d] has no NSPrivacyCollectedDataType", i)
		}
	}
	return nil
}

func (c *Config) validateCloud() error {
	for _, section := range []struct {
		name string
		list []string
	}{
		{"cloud.containers", c.Cloud.Containers},
		{"icloud.containers", c.ICloud.Containers},
		{"apple.icloud.containers", c.Apple.ICloud.Containers},
	} {
		seen := map[string]bool{}
		for _, item := range section.list {
			if item == "" || strings.ContainsAny(item, " \t\r\n") {
				return fmt.Errorf("%s has invalid container %q", section.name, item)
			}
			if !strings.HasPrefix(item, "iCloud.") || len(item) == len("iCloud.") {
				return fmt.Errorf("%s container %q must start with \"iCloud.\"", section.name, item)
			}
			if seen[item] {
				return fmt.Errorf("%s repeats container %q", section.name, item)
			}
			seen[item] = true
		}
	}
	return nil
}

func (c *Config) validateAttest() error {
	switch c.Apple.AppAttest {
	case "", "development", "production":
	default:
		return fmt.Errorf("apple.app_attest must be \"development\" or \"production\", not %q", c.Apple.AppAttest)
	}
	if c.Android.PlayIntegrityProject < 0 {
		return fmt.Errorf("android.play_integrity_project must be a positive Google Cloud project number, not %d", c.Android.PlayIntegrityProject)
	}
	return nil
}

func (c *Config) validateUpdates() error {
	u := &c.Updates
	if err := ValidateChannel(u.Channel); err != nil {
		return err
	}
	if u.Interval != "" {
		d, err := time.ParseDuration(u.Interval)
		if err != nil || d < MinUpdatesInterval {
			return fmt.Errorf("updates: interval %q is not a duration of at least an hour, such as 6h", u.Interval)
		}
	}
	if u.Key == "" {
		if u.Channel == "" && (u.Feed != "" || len(u.Mirrors) != 0 || u.Automatic != nil || u.AutomaticDownloads || u.Interval != "") {
			return errors.New("updates: key holds no public key; make one with nsgo keygen, or set channel to store")
		}
		return nil
	}
	if _, err := updatekey.DecodePublic(u.Key); err != nil {
		return fmt.Errorf("updates: key: %w; set it to the public key nsgo keygen prints", err)
	}
	if u.Feed == "" {
		return nil
	}
	f, err := url.Parse(u.Feed)
	if err != nil || f.Scheme != "https" || f.Host == "" || strings.ContainsAny(u.Feed, "'\"") {
		return fmt.Errorf("updates: feed %q is not an https URL", u.Feed)
	}
	if !strings.HasSuffix(u.Feed, "/") {
		u.Feed += "/"
	}
	return nil
}

func (c *Config) validateStore() error {
	if p := strings.TrimSpace(c.Store.AppStore.Platform); p != "" {
		switch strings.ToLower(p) {
		case "ios", "macos", "tvos", "visionos":
			c.Store.AppStore.Platform = strings.ToLower(p)
		default:
			return fmt.Errorf("store.app_store.platform %q is invalid; use ios, macos, tvos or visionos", p)
		}
	}
	if track := strings.TrimSpace(c.Store.GooglePlay.Track); track != "" {
		if strings.ContainsAny(track, "/ \t\n\r") {
			return fmt.Errorf("store.google_play.track %q contains invalid characters", track)
		}
		c.Store.GooglePlay.Track = track
	}
	if f := c.Store.GooglePlay.Rollout; f != nil {
		if !(*f > 0 && *f < 1) {
			return fmt.Errorf("store.google_play.rollout %g must be strictly between 0 and 1", *f)
		}
	}
	if pr := c.Store.GooglePlay.InAppUpdatePriority; pr != nil {
		if *pr < 0 || *pr > 5 {
			return fmt.Errorf("store.google_play.in_app_update_priority %d must be between 0 and 5", *pr)
		}
	}
	return nil
}

func (c *Config) validateLinuxCategories() error {
	categories := c.LinuxCategories()
	if len(categories) == 0 {
		return nil
	}
	main := false
	for i, cat := range categories {
		switch {
		case slices.Contains(linuxMainCategories, cat):
			main = true
		case slices.Contains(linuxAdditionalCategories, cat):
		case slices.Contains(linuxReservedCategories, cat):
			return fmt.Errorf("linux.categories entry %d, %q, is reserved for desktop components", i+1, cat)
		case strings.HasPrefix(cat, "X-") && len(cat) > 2 && strings.Trim(cat[2:], "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.") == "":
		default:
			return fmt.Errorf("linux.categories entry %d, %q, is not a freedesktop category; an extension starts with X- and holds letters, digits, '-', '_' and '.'", i+1, cat)
		}
		if slices.Index(categories, cat) < i {
			return fmt.Errorf("linux.categories names %q twice", cat)
		}
	}
	for _, cat := range []string{"Audio", "Video"} {
		if slices.Contains(categories, cat) && !slices.Contains(categories, "AudioVideo") {
			return fmt.Errorf("linux.categories names %s without AudioVideo, which it belongs to", cat)
		}
	}
	if !main {
		return fmt.Errorf("linux.categories names no main category, so menus would file the app under Other; add one of %s", strings.Join(linuxMainCategories, ", "))
	}
	return nil
}

func (c *Config) resolveIcons() error {
	if err := c.resolveIconSet(&c.Icon, "icon", ""); err != nil {
		return err
	}
	return c.resolveIconSet(&c.Dev.Icon, "dev.icon", "-dev")
}

func (c *Config) resolveIconSet(set *Icons, key, suffix string) error {
	var err error
	if set.Apple, err = c.iconPath(key, set.Apple, "AppIcon"+suffix+".icon", "AppIcon"+suffix+".icns"); err != nil {
		return err
	}
	if ext := filepath.Ext(set.Apple); set.Apple != "" && ext != ".icon" && ext != ".icns" {
		return fmt.Errorf("%s.apple: %s is neither an .icon nor an .icns", key, rel(set.Apple))
	}
	if set.PNG, err = c.iconPath(key, set.PNG, "Icon"+suffix+".png"); err != nil {
		return err
	}
	if set.TVOS, err = c.iconPath(key, set.TVOS, "AppIconTV"+suffix+".brandassets", "AppIconTV"+suffix+".png"); err != nil {
		return err
	}
	switch ext := filepath.Ext(set.TVOS); ext {
	case "", ".png":
	case ".brandassets":
		if info, err := os.Stat(set.TVOS); err != nil || !info.IsDir() {
			return fmt.Errorf("%s.tvos: %s is not a .brandassets folder", key, rel(set.TVOS))
		}
	default:
		return fmt.Errorf("%s.tvos: %s is neither a .brandassets nor a .png", key, rel(set.TVOS))
	}
	if set.WatchOS, err = c.iconPath(key, set.WatchOS, "AppIconWatch"+suffix+".icon", "AppIconWatch"+suffix+".png"); err != nil {
		return err
	}
	if ext := filepath.Ext(set.WatchOS); set.WatchOS != "" && ext != ".icon" && ext != ".png" {
		return fmt.Errorf("%s.watchos: %s is neither an .icon nor a .png", key, rel(set.WatchOS))
	}
	if set.Windows, err = c.iconPath(key+".windows", set.Windows, "IconWindows"+suffix+".png"); err != nil {
		return err
	}
	if set.Linux, err = c.iconPath(key+".linux", set.Linux, "IconLinux"+suffix+".png"); err != nil {
		return err
	}
	if set.Android != nil {
		if set.Android.PNG != "" {
			if set.Android.PNG, err = c.iconPath(key+".android.png", set.Android.PNG); err != nil {
				return err
			}
		}
		adaptive := set.Android.Foreground != "" || set.Android.Background != "" || set.Android.Monochrome != ""
		if adaptive && (set.Android.Foreground == "" || set.Android.Background == "") {
			return fmt.Errorf("%s.android needs foreground and background", key)
		}
		if !adaptive {
			if set.Android.PNG == "" {
				return fmt.Errorf("%s.android needs png or foreground and background", key)
			}
			return nil
		}
		if strings.HasPrefix(set.Android.Background, "#") {
			rgba, err := hex.DecodeString(set.Android.Background[1:])
			if err != nil || len(rgba) != 3 && len(rgba) != 4 {
				return fmt.Errorf("icon.android.background: %q is not a #RRGGBB or #RRGGBBAA color", set.Android.Background)
			}
		} else {
			resolved := c.Resolve(set.Android.Background)
			if _, err := os.Stat(resolved); err != nil {
				return fmt.Errorf("%s.android.background: %w", key, err)
			}
			set.Android.Background = resolved
		}
		for name, path := range map[string]*string{"foreground": &set.Android.Foreground, "monochrome": &set.Android.Monochrome} {
			if *path == "" {
				continue
			}
			resolved := c.Resolve(*path)
			if _, err := os.Stat(resolved); err != nil {
				return fmt.Errorf("%s.android.%s: %w", key, name, err)
			}
			*path = resolved
		}
	}
	return nil
}

func (c *Config) iconPath(key, path string, defaults ...string) (string, error) {
	if path != "" {
		path = c.Resolve(path)
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("%s: %w", key, err)
		}
		return path, nil
	}
	for _, name := range defaults {
		path := filepath.Join(c.Dir, assetsDir, name)
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", nil
}

func (c *Config) resolveInstallerFiles() error {
	for _, f := range []struct {
		key  string
		path *string
		exts []string
	}{
		{"macos.dmg_background", &c.MacOS.DMGBackground, []string{".png"}},
		{"macos.dmg_icon", &c.MacOS.DMGIcon, []string{".icns", ".png"}},
		{"windows.installer_icon", &c.Windows.InstallerIcon, []string{".ico", ".png"}},
		{"windows.uninstaller_icon", &c.Windows.UninstallerIcon, []string{".ico", ".png"}},
	} {
		if *f.path == "" {
			continue
		}
		*f.path = c.Resolve(*f.path)
		if _, err := os.Stat(*f.path); err != nil {
			return fmt.Errorf("%s: %w", f.key, err)
		}
		if ext := strings.ToLower(filepath.Ext(*f.path)); !slices.Contains(f.exts, ext) {
			return fmt.Errorf("%s: %s is not %s", f.key, rel(*f.path), strings.Join(f.exts, " or "))
		}
	}
	return nil
}

func rel(path string) string {
	if wd, err := os.Getwd(); err == nil {
		if r, err := filepath.Rel(wd, path); err == nil && !strings.HasPrefix(r, "..") {
			return r
		}
	}
	return path
}

func parseRegistries(node *yaml.Node, dir string) ([]Registry, error) {
	if node == nil || node.IsZero() {
		return nil, nil
	}
	if node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		return nil, nil
	}
	if err := checkRegistryYAMLNode(node); err != nil {
		return nil, fmt.Errorf("nsgo.yaml: %w", err)
	}
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("nsgo.yaml: line %d: registries must be a mapping of @name to an https URL or relative path", node.Line)
	}
	var out []Registry
	seen := make(map[string]int, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		keyNode, valNode := node.Content[i], node.Content[i+1]
		if keyNode.Kind != yaml.ScalarNode || keyNode.Tag != "!!str" {
			return nil, fmt.Errorf("nsgo.yaml: line %d: registry key must be a string", keyNode.Line)
		}
		key := keyNode.Value
		if !strings.HasPrefix(key, "@") {
			return nil, fmt.Errorf("nsgo.yaml: line %d: invalid registry key %q: must start with @", keyNode.Line, key)
		}
		name := key[1:]
		if name == "nsgo" {
			return nil, fmt.Errorf("nsgo.yaml: line %d: %q is reserved for NSGo's built-in index", keyNode.Line, key)
		}
		if !validRegistryName(name) {
			return nil, fmt.Errorf("nsgo.yaml: line %d: invalid registry key %q: name after @ must be 1 to 64 characters of [a-z0-9-], not starting or ending with '-'", keyNode.Line, key)
		}
		if prev, dup := seen[key]; dup {
			return nil, fmt.Errorf("nsgo.yaml: line %d: duplicate registry %q (first defined on line %d)", keyNode.Line, key, prev)
		}
		seen[key] = keyNode.Line

		if valNode.Kind != yaml.ScalarNode || valNode.Tag != "!!str" {
			return nil, fmt.Errorf("nsgo.yaml: line %d: registry %s value must be an https URL or relative path", valNode.Line, key)
		}
		raw := valNode.Value
		remoteURL, localPath, err := validateRegistryValue(raw, dir)
		if err != nil {
			return nil, fmt.Errorf("nsgo.yaml: line %d: registry %s: %w", valNode.Line, key, err)
		}
		out = append(out, Registry{
			Name: key,
			Raw:  raw,
			URL:  remoteURL,
			Path: localPath,
			Line: keyNode.Line,
		})
	}
	slices.SortFunc(out, func(a, b Registry) int {
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

func checkRegistryYAMLNode(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Anchor != "" {
		return fmt.Errorf("line %d: YAML anchors are not allowed", n.Line)
	}
	if n.Kind == yaml.AliasNode {
		return fmt.Errorf("line %d: YAML aliases are not allowed", n.Line)
	}
	if n.Tag == "!!merge" {
		return fmt.Errorf("line %d: YAML merge keys are not allowed", n.Line)
	}
	switch n.Kind {
	case yaml.ScalarNode:
		if containsForbiddenRune(n.Value) {
			return fmt.Errorf("line %d: string contains a control or Unicode format character", n.Line)
		}
	case yaml.MappingNode:
		seen := make(map[string]int, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Tag == "!!merge" || (k.Kind == yaml.ScalarNode && k.Value == "<<" && k.Style == 0) {
				return fmt.Errorf("line %d: YAML merge keys are not allowed", k.Line)
			}
			if err := checkRegistryYAMLNode(k); err != nil {
				return err
			}
			if k.Kind == yaml.ScalarNode {
				if prev, dup := seen[k.Value]; dup {
					return fmt.Errorf("line %d: duplicate key %q (first defined on line %d)", k.Line, k.Value, prev)
				}
				seen[k.Value] = k.Line
			}
			if err := checkRegistryYAMLNode(v); err != nil {
				return err
			}
		}
		return nil
	}
	for _, child := range n.Content {
		if err := checkRegistryYAMLNode(child); err != nil {
			return err
		}
	}
	return nil
}

func containsForbiddenRune(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return true
		}
	}
	return false
}

func validRegistryName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	if s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func validateRegistryValue(raw, dir string) (remoteURL, localPath string, err error) {
	if strings.TrimSpace(raw) == "" {
		return "", "", errors.New("value must not be empty")
	}
	if strings.TrimSpace(raw) != raw {
		return "", "", errors.New("value must not have leading or trailing whitespace")
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", fmt.Errorf("invalid URL: %w", err)
		}
		switch u.Scheme {
		case "https":
		case "http":
			if !isLoopbackHost(u.Hostname()) {
				return "", "", errors.New("URL must use https (http is allowed only for a loopback host)")
			}
		default:
			return "", "", fmt.Errorf("unsupported URL scheme %q; use https", u.Scheme)
		}
		if u.Hostname() == "" {
			return "", "", errors.New("URL must include a host")
		}
		if u.User != nil {
			return "", "", errors.New("URL must not include user credentials")
		}
		if u.RawQuery != "" || u.ForceQuery {
			return "", "", errors.New("URL must not include a query string")
		}
		if u.Fragment != "" || strings.Contains(raw, "#") {
			return "", "", errors.New("URL must not include a fragment")
		}
		return raw, "", nil
	}
	if u, parseErr := url.Parse(raw); parseErr == nil && u.Scheme != "" {
		return "", "", fmt.Errorf("unsupported URL scheme %q; use https or a path relative to nsgo.yaml", u.Scheme)
	}
	if filepath.IsAbs(raw) || strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "\\") || filepath.VolumeName(raw) != "" {
		return "", "", errors.New("local registry path must be relative to nsgo.yaml")
	}
	if strings.Contains(raw, "\\") {
		return "", "", errors.New("local registry path must use forward slashes")
	}
	clean := filepath.Clean(filepath.FromSlash(raw))
	if clean == "." || clean == ".." {
		return "", "", errors.New("local registry path must name a file")
	}
	return "", filepath.Join(dir, clean), nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// subpackageName is a subpackage's name in nsgo.yaml's miniprogram.subpackages or minigame.subpackages, which names its folder and its manifest entry.
var subpackageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// reservedSubpackage is the subpackage the build puts the module in.
const reservedSubpackage = "nsgo-app"

// validateSubpackages refuses miniprogram.subpackages or minigame.subpackages whose names are not valid or repeat, whose resources are empty, outside resources/ or not valid patterns, and two subpackages that name the same files where that shows without the files: the same path, one path in another's folder, or a pattern that takes another's path. The build refuses a file two patterns take when it lays the files out.
func validateSubpackages(key string, subs []Subpackage) error {
	type owned struct{ sub, pattern string }
	var all []owned
	names := map[string]string{}
	for i, s := range subs {
		if !subpackageName.MatchString(s.Name) {
			return fmt.Errorf("%s[%d]: name %q must be letters, digits, _ and -, starting with a letter or digit, at most 64 characters", key, i, s.Name)
		}
		if strings.EqualFold(s.Name, reservedSubpackage) {
			return fmt.Errorf("%s[%d]: name %q is the module's own subpackage", key, i, s.Name)
		}
		// Folder names may not differ only in case: macOS and Windows file systems would merge them.
		if prev, ok := names[strings.ToLower(s.Name)]; ok {
			return fmt.Errorf("%s: %q and %q name the same subpackage", key, prev, s.Name)
		}
		names[strings.ToLower(s.Name)] = s.Name
		if len(s.Resources) == 0 {
			return fmt.Errorf("%s %s: resources is empty; list the files, folders or patterns under resources/ it holds", key, s.Name)
		}
		seen := map[string]bool{}
		for _, entry := range s.Resources {
			pattern := strings.TrimSuffix(entry, "/")
			if pattern == "." || pattern == "" || !fs.ValidPath(pattern) || strings.ContainsAny(pattern, "\\:\x00\r\n") {
				return fmt.Errorf("%s %s: resources entry %q must be a path under resources/ with forward slashes, without .. or a leading /", key, s.Name, entry)
			}
			if _, err := path.Match(pattern, ""); err != nil {
				return fmt.Errorf("%s %s: resources entry %q is not a valid pattern: %v", key, s.Name, entry, err)
			}
			if seen[pattern] {
				return fmt.Errorf("%s %s: resources lists %q twice", key, s.Name, entry)
			}
			seen[pattern] = true
			all = append(all, owned{s.Name, pattern})
		}
	}
	for i, a := range all {
		for _, b := range all[i+1:] {
			if a.sub == b.sub {
				continue
			}
			if subpackagePatternsOverlap(a.pattern, b.pattern) || subpackagePatternsOverlap(b.pattern, a.pattern) {
				return fmt.Errorf("%s: %s's %q and %s's %q take the same files; a resource goes in one subpackage", key, a.sub, a.pattern, b.sub, b.pattern)
			}
		}
	}
	return nil
}

// subpackagePatternsOverlap reports whether a takes b's files where that shows from the patterns alone: b is a path a takes, or a is a path in folder b. Two patterns that both take some file show only against the files.
func subpackagePatternsOverlap(a, b string) bool {
	if !hasSubpackageGlob(b) && MatchSubpackageResource(a, b) {
		return true
	}
	return !hasSubpackageGlob(b) && strings.HasPrefix(a, b+"/")
}

func hasSubpackageGlob(s string) bool { return strings.ContainsAny(s, "*?[") }

func (c *Config) validateWasm() error {
	switch c.Wasm.Split {
	case "", "auto", "always", "off":
	default:
		return fmt.Errorf("wasm.split is %q; use auto, always or off", c.Wasm.Split)
	}
	switch c.Wasm.Mode {
	case "", "shared", "memregs", "data":
	default:
		return fmt.Errorf("wasm.mode is %q; use shared, memregs or data", c.Wasm.Mode)
	}
	if c.Wasm.MaxChunkBytes < 0 {
		return fmt.Errorf("wasm.max_chunk_bytes (%d) must be non-negative", c.Wasm.MaxChunkBytes)
	}
	if c.Wasm.MaxChunkBytes > 0 && c.Wasm.MaxChunkBytes < 64<<10 {
		return fmt.Errorf("wasm.max_chunk_bytes (%d) must be at least 65536 bytes", c.Wasm.MaxChunkBytes)
	}
	seen := map[string]string{}
	for i, ch := range c.Wasm.Chunks {
		if !subpackageName.MatchString(ch.Name) {
			return fmt.Errorf("wasm.chunks[%d]: name %q must be letters, digits, _ and -, starting with a letter or digit, at most 64 characters", i, ch.Name)
		}
		lower := strings.ToLower(ch.Name)
		if prev, ok := seen[lower]; ok {
			return fmt.Errorf("wasm.chunks: %q and %q name the same chunk", prev, ch.Name)
		}
		seen[lower] = ch.Name
		if len(ch.Packages) == 0 && len(ch.Symbols) == 0 {
			return fmt.Errorf("wasm.chunks %s: list at least one entry in packages or symbols", ch.Name)
		}
		for _, p := range ch.Packages {
			if strings.TrimSpace(p) == "" {
				return fmt.Errorf("wasm.chunks %s: packages contains an empty entry", ch.Name)
			}
		}
		for _, s := range ch.Symbols {
			if strings.TrimSpace(s) == "" {
				return fmt.Errorf("wasm.chunks %s: symbols contains an empty entry", ch.Name)
			}
		}
		if ch.Subpackage != "" && !subpackageName.MatchString(ch.Subpackage) {
			return fmt.Errorf("wasm.chunks %s: subpackage %q is not a valid subpackage name", ch.Name, ch.Subpackage)
		}
	}
	return nil
}

var steamDepotTargets = []string{
	"macos_universal", "macos_arm64", "macos_x64",
	"windows_x64", "windows_arm64",
	"linux_x64", "linux_arm64",
}

func (c *Config) validateSteam() error {
	if len(c.Steam.Depots) == 0 {
		return nil
	}
	byDepot := make(map[uint32]string, len(c.Steam.Depots))
	for _, target := range slices.Sorted(maps.Keys(c.Steam.Depots)) {
		if !slices.Contains(steamDepotTargets, target) {
			return fmt.Errorf("steam.depots.%s: %q is not a desktop target; use %s", target, target, strings.Join(steamDepotTargets, ", "))
		}
		id := c.Steam.Depots[target]
		if id == 0 {
			return fmt.Errorf("steam.depots.%s: depot ID must be positive", target)
		}
		if prev, dup := byDepot[id]; dup {
			return fmt.Errorf("steam.depots: %s and %s both use depot %d", prev, target, id)
		}
		byDepot[id] = target
	}
	return nil
}

const (
	androidRuntimeMinSDK    = 28
	androidDefaultTargetSDK = 36
)

// androidChannelName is a valid channel key in nsgo.yaml's android.channels.
var androidChannelName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// validateAndroidChannels checks android.channels names and per-channel overrides.
func (c *Config) validateAndroidChannels() error {
	if len(c.Android.Channels) == 0 {
		return nil
	}
	names := make([]string, 0, len(c.Android.Channels))
	for name := range c.Android.Channels {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if !androidChannelName.MatchString(name) {
			return fmt.Errorf("android.channels.%s: channel name must be lowercase letters, digits, _ and -, starting with a letter or digit, at most 64 characters", name)
		}
		if name == "all" {
			return fmt.Errorf("android.channels.all: %q is reserved for selecting every configured channel", name)
		}
		ch := c.Android.Channels[name]
		if ch.MinSDK < 0 || (ch.MinSDK > 0 && ch.MinSDK < androidRuntimeMinSDK) {
			return fmt.Errorf("android.channels.%s.min_sdk: %d is below the Android runtime floor %d", name, ch.MinSDK, androidRuntimeMinSDK)
		}
		if ch.TargetSDK < 0 {
			return fmt.Errorf("android.channels.%s.target_sdk: must be positive", name)
		}
		effectiveTarget := c.Android.TargetSDK
		if ch.TargetSDK > 0 {
			effectiveTarget = ch.TargetSDK
		}
		if effectiveTarget == 0 {
			effectiveTarget = androidDefaultTargetSDK
		}
		if ch.MinSDK > effectiveTarget {
			return fmt.Errorf("android.channels.%s.min_sdk: %d exceeds target_sdk %d", name, ch.MinSDK, effectiveTarget)
		}
		for _, entry := range ch.ExcludeResources {
			trimmed := strings.TrimSuffix(entry, "/")
			if trimmed == "" || trimmed == "." || !fs.ValidPath(trimmed) || strings.ContainsAny(trimmed, "\\:\x00\r\n") {
				return fmt.Errorf("android.channels.%s.exclude_resources: %q must be a relative path under resources/ with forward slashes", name, entry)
			}
		}
		if strings.ContainsAny(ch.AppID, "\x00\r\n") {
			return fmt.Errorf("android.channels.%s.app_id: contains a NUL or line break", name)
		}
	}
	return nil
}

func (c *Config) validateTestFlight() error {
	tf := &c.Apple.TestFlight
	seenGroups := make(map[string]bool, len(tf.Groups))
	for i, raw := range tf.Groups {
		g := strings.TrimSpace(raw)
		if g == "" {
			return fmt.Errorf("apple.testflight.groups[%d] must not be empty", i)
		}
		key := strings.ToLower(g)
		if seenGroups[key] {
			return fmt.Errorf("apple.testflight.groups repeats %q", g)
		}
		seenGroups[key] = true
		tf.Groups[i] = g
	}
	seenTesters := make(map[string]bool, len(tf.Testers))
	for i, raw := range tf.Testers {
		email := strings.TrimSpace(raw)
		if !validSimpleEmail(email) {
			return fmt.Errorf("apple.testflight.testers[%d]: %q is not a valid email address", i, raw)
		}
		key := strings.ToLower(email)
		if seenTesters[key] {
			return fmt.Errorf("apple.testflight.testers repeats %q", email)
		}
		seenTesters[key] = true
		tf.Testers[i] = email
	}
	if tf.File != "" {
		tf.File = c.Resolve(strings.TrimSpace(tf.File))
	}
	if tf.FeedbackEmail != "" {
		tf.FeedbackEmail = strings.TrimSpace(tf.FeedbackEmail)
		if !validSimpleEmail(tf.FeedbackEmail) {
			return fmt.Errorf("apple.testflight.feedback_email: %q is not a valid email address", tf.FeedbackEmail)
		}
	}
	if tf.Review.ContactEmail != "" {
		tf.Review.ContactEmail = strings.TrimSpace(tf.Review.ContactEmail)
		if !validSimpleEmail(tf.Review.ContactEmail) {
			return fmt.Errorf("apple.testflight.review.contact_email: %q is not a valid email address", tf.Review.ContactEmail)
		}
	}
	return nil
}

func validSimpleEmail(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	local, domain, ok := strings.Cut(s, "@")
	return ok && local != "" && domain != "" && strings.Contains(domain, ".") && !strings.Contains(domain, "@")
}

func (c *Config) validateStoreVitals() error {
	v := c.Store.Vitals
	for _, rate := range []struct {
		name  string
		value *float64
	}{
		{"store.vitals.crash_rate", v.CrashRate},
		{"store.vitals.anr_rate", v.ANRRate},
	} {
		if rate.value == nil {
			continue
		}
		f := *rate.value
		if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f >= 1 {
			return fmt.Errorf("%s must be a fraction in [0, 1) (e.g. 0.02 for 2%%)", rate.name)
		}
	}
	if v.MaxCrashes != nil && *v.MaxCrashes < 0 {
		return errors.New("store.vitals.max_crashes must be zero or positive")
	}
	if v.MaxRegressions != nil && *v.MaxRegressions < 0 {
		return errors.New("store.vitals.max_regressions must be zero or positive")
	}
	return nil
}
