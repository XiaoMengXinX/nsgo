package core

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"hash/maphash"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core/internal/scroll"
	coretext "github.com/nsgo-dev/nsgo/core/internal/text"
	"github.com/nsgo-dev/nsgo/internal/devtools"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/layout"
	"github.com/nsgo-dev/nsgo/internal/logging"
)

// The shadow tree has one node per native view and one per region. A
// region is a span of its parent's children that a Show, Each, Dynamic
// or Catch replaces; it mounts nothing natively and lays its children out
// as its parent's.
//
// The Go element layer builds the tree through a handful of operations:
// create a node, set its parts, place it among its siblings, discard it.

// Tree is the shadow tree of one surface. Commit turns its changes into a
// MountBatch. It is not safe for concurrent use: the engine owns it.
type Tree struct {
	sensors        map[uint32]*SensorStream
	discovery      map[uint32]discoveryOperation
	systemGestures []*SystemGestureOptions
	drag           *viewDrag

	root *Scope
	// env is a window's own environment (Scope.Env); the first tree's is
	// the graph's. reported is the platform's last report of it, and reportedLocale its locale for DevTools' agent, which reads it from another goroutine (devtools.Surface.Locale).
	env      *Env
	reported Environment
	// pixelsHeld is whether a view held back a new copy of an app's pixels while the surface was in the background (holdPixels).
	pixelsHeld     bool
	reportedLocale atomic.Pointer[string]
	// id numbers an opened surface's tree, 0 the first's; window is its
	// handle, closed set once it is gone.
	id              uint32
	window          *Window
	closed          bool
	animationFrames frameQueue
	// menuOrder is the sequence in which this tree last sent an application menu, including a nil menu that restores the default.
	menuOrder       uint64
	rt              *runtime
	text            driver.TextEngine
	textBatcher     driver.TextBatcher
	textPreparer    driver.TextPreparer
	inputText       driver.InputTextEngine
	textColorAtDraw bool
	prepQueue       []prepPending
	fastChanged     []prepPending
	nodes           []*node // index is NodeID; 0 is unused
	free            []NodeID
	nodesCreated    uint64 // monotonic count of native view nodes allocated
	view            *node  // the surface's root view
	touches         touchState
	size            Size
	changed         bool
	deleted         []NodeID // retired nodes kept for command cancellation, created or not
	released        []NodeID // views culled far from a scroll viewport, their Go nodes kept
	commands        []driver.MountItem
	hapticActive    bool
	moves           []move
	items           []driver.MountItem
	syncSeq         []int
	syncStay        []bool
	syncPrev        []int
	syncTails       []int
	checkFrames     []Bounds
	layoutRuns      int
	laidOut         []*node
	transits        []*node // nodes whose frames in this commit their layout transition moves
	ending          []*node // nodes with OnTransitionEnd restyled since the last commit
	reports         []report
	stacks          []*node

	// overlayRoom is where the platform shows the root view's anchored
	// overlays past the window (EventOverlayArea), nil while they stay
	// in it.
	overlayRoom *overlayRoom

	// remounting keeps logical focus while the next commit recreates views.
	remounting bool

	pointerLock     *pointerLock
	nextPointerLock uint32

	// fit is the largest size of a panel that takes its content's (PanelOptions.FitContent), zero for a surface of the platform's size; reportedSize is the size its platform last reported, which a fitted size differing from is sent (driver.WindowFitSize), and refit says the environment has yet to hear t.size.
	fit, reportedSize Size
	refit             bool

	// textColors shares default ink bindings among each owner's views.
	textColors map[*Scope]*textColorBinding
	// matchGone and matchNew are the views with a MatchID the round
	// deletes, with the layout root each was in, and creates, which
	// emitMatches pairs.
	matchGone []matchGone
	matchNew  []*node
	// pictured are the nodes whose shaders read pictures; shaderStarts
	// the transitions starting in the next batch, which come first in it;
	// navTops each stack's top screen as the last commit showed it.
	pictured         []*node
	shaderStarts     []NodeID
	navTops          map[*node]*node
	pagesTurned      []*node // the pages that came to the top in this commit and may take the focus (turnPageFocus)
	pageMotions      map[*node]*pageMotion
	discardedScreens int
	blurLeaving      []NodeID
	backPage         *node
	lists            []*node
	scrolls          []*node
	cull             cullState
	pips             []*node
	accessories      []*node
	// labels registers elements declaring label associations; labelled also holds controls named by those labels in the previous round.
	labels, labelled []*node
	labelScratch     *labelScratch
	// tooltips registers anchors; described retains their previous description targets.
	tooltips, described []*node
	tooltipNext         map[*node]tooltipDesc
	dirtyTooltips       []*node
	tooltipsDirty       bool
	// tipHovered holds the views with a tooltip the mouse is over, outermost first; only the innermost one's tooltip shows (hoverTip).
	tipHovered  []*node
	headerViews []*node
	inputBars   []*node
	status      statusBars
	// topBackground is the color WindowSetBackground last gave the window's default title bar (emitWindowBackground).
	topBackground  Color
	topBgDirty     bool
	hasAttachments bool
	// attachRefit lists the texts with attachments whose content width
	// changed in a layout, and attachFitted those whose attachments were
	// fitted to their width in this commit (fitAttachments).
	attachRefit       []*node
	attachFitted      map[*node]struct{}
	hasStacked        bool
	hasGroups         bool
	fastTexts         []*node
	fastTextsOverflow bool
	pageHead          pageHeads
	orientations      orientationRequests
	fullScreenErrors  []*screenErrorHandler
	orientationErrors []*screenErrorHandler
	anim              animations
	layoutCalls       []layoutCall  // what Ref.AnimateLayout asked of the next commit
	reframed          []reframed    // the views whose frames this commit changed
	leaving           []leavingView // the tops of the subtrees this commit deleted
	layoutEnds        map[uint64]func() bool
	layoutEndSeq      uint64
	fontScale         float32
	// layoutUntil is when the last layout animation is over at the latest, and resized says the surface got another size since the last commit (resolveLayoutMotion).
	layoutUntil time.Time
	// layoutWas is layoutUntil as the commit began, as DevTools resolves its motion more than once.
	layoutWas time.Time
	resized   bool
	// ratio is the device pixels per point layout rounds to.
	ratio  float32
	alerts map[uint32]alertWait
	waits  map[uint32]wait
	auths  map[uint32]*authSession // the auth sessions waiting for the platform
	// backgroundTime ends each background time hold the app keeps as the system takes it back (backgroundtime.go).
	backgroundTime map[uint32]func()
	imageInfos     map[uint32]imageInfoWait
	// dismissing holds deleted modals awaiting EventModalDismissed or its fallback (awaitDismissal); their IDs stay out of free until then, so a report never reaches a node that reused one.
	dismissing map[NodeID]dismissingModal
	// lateDismissals are the deleted modals dismissFallback released before the platform reported them gone, whose report Dispatch drops if it still comes.
	lateDismissals map[NodeID]bool
	overlayOps     *overlayHooks
	modalOps       *modalHooks
	keys           []*keyBinding
	keyID          uint32
	keysChanged    bool
	// keyMarks counts the rounds of keyPlacesOf that read only marked
	// scopes (Scope.keyMark).
	keyMarks uint64
	// typings are the fields FocusOnTyping names, oldest first, and typingSent the one the last keymap named.
	typings    []*typingField
	typingSent NodeID
	// held counts the keys down on the surface by name, from EventKeyDown and EventKeyUp, so both Shifts read as one "shift" until both are up; heldRead is what KeysDown reads, made by the first read, which asks the platform for every key (heldKeys).
	held, heldCodes    map[string]int
	heldRead, codeRead *Signal[[]string]
	// keyPlacesRead changes as modal coverage or keymap visibility changes, so modal-aware key reads rerender; keyPlacesSig identifies the visible modal chain.
	keyPlacesRead *Signal[uint64]
	keyPlacesSig  uint64
	keyCodeNames  *Signal[map[string]string]
	heldKeys      bool
	// passedKeys are the views around an input that heard a key it passed on go down, by the key's name, for its up (passKeyDown).
	passedKeys map[string][]*node
	// heldButtons is a bitmask of the mouse buttons down on the surface (1<<b), from EventMouseDown and EventMouseUp; heldMouseRead is what MouseButtonsDown reads, made by the first read, which asks the platform for every mouse button (heldMouse).
	heldButtons   uint8
	heldMouseRead *Signal[[]MouseButton]
	heldMouse     bool
	// streak follows the presses at one place, pressing the view the last one is down on, and streakOpened says an overlay or a modal opened on it since the last commit.
	streak       driver.PressStreak
	pressing     NodeID
	streakOpened bool
	// auxClicks are the aux clicks reported since the last commit, which hands them out once its first round has taken away what the release's OnMouseUp removed.
	auxClicks       []auxClick
	backs           []*backHandler
	forwards        []*forwardHandler
	swipeNavs       []*swipeNavHandler
	activeSwipeNavs []*swipeNavHandler
	swipeNavActive  bool
	// backPlaces keeps where the back handlers show, as of keyPlaces round backPlacesRound, until something they depend on changes (invalidateBackPlacesFor).
	backPlaces      *keyPlaces
	backPlacesRound uint64
	// regions are the live regions, which the views do not number: an owner may have no view but a region, as a Holder's content may (keyPlaces).
	regions map[*node]struct{}
	// placeholderSizers size placeholders from the rows built beside them:
	// lazy Each mounts and parents Element placeholders sit in.
	placeholderSizers []placeholderSizer
	// placeholderAsks are the Element placeholders culling asked for, called
	// in one batch by flushPlaceholderAsks.
	placeholderAsks []*elementPlaceholder
	// peeking is the screen a back gesture may uncover (Tree.peek).
	peeking *node
	// previewing is the back handler whose BackOptions.Preview a back
	// gesture moves, and previewed the view it moves, until the gesture ends.
	previewing *backHandler
	previewed  NodeID
	// backProgress is the back handler whose BackOptions.OnProgress owns
	// the active predictive back gesture, and backEdge its starting edge.
	backProgress *backHandler
	backEdge     BackEdge
	// history is the depth ItemHistory last sent, which historyAgain
	// sends again, and historyTaken its BackTaken. instantBack is set for
	// one commit when a browser-animated back (PopStateEvent.hasUAVisualTransition)
	// already transitioned visually so popped screens leave at once.
	history      int
	historyTaken bool
	historyAgain bool
	instantBack  bool
	alertID      uint32
	menuActions  map[uint32]menuAction
	// viewMenuActions are the items of the views' own menus (IOSViewProps.Menu), by ID.
	viewMenuActions map[uint32]menuAction
	menu            []driver.MenuEntry // the application menu set, nil for the platform's default (menuHasKey)
	menuShown       []driver.MenuEntry // the application menu last sent to the platform, which keeps its IDs (keepShownMenu)
	popup           popupMenu
	menuID          uint32
	menuGen         uint32
	rtl             bool // the layout direction the nodes were mapped for
	// directionSent records that the platform has the direction and
	// language, the language it was told last and whether the app forced it.
	directionSent bool
	language      string
	forced        bool
	// sticky are the views whose position is Sticky; stuckIn the scroll
	// views that pinned some at the last commit.
	sticky  map[*node]bool
	stuckIn []*node
	// full has the next commit resolve and compare every node; fullRound
	// the round running; checking is set during checkCommit's verification pass.
	full, fullRound, checking bool
	hoistedDirty              bool
	// boundaries are the relayout boundaries a change inside marked.
	boundaries    []*node
	canvases      []*node
	offscreens    map[uint64]*OffscreenImage
	measures      coretext.MeasureCache
	canvasMetrics driver.TextMetricsCache
	// fonts counts unscoped font invalidations: text prepared with fewer is
	// prepared again. fontsSeq counts every font change (scoped or unscoped)
	// for fontsRead subscribers. fontDeps indexes text, input and canvas nodes
	// by normalized font family name ("" for system/fallback), with fontNodeKeys
	// holding each indexed node's current keys so per-node structs stay small.
	fonts        uint32
	fontsSeq     uint32
	fontDeps     map[string]map[*node]struct{}
	fontNodeKeys map[*node][]string
	// fontsRead invalidates reactive Scope.MeasureText users when fonts change.
	fontsRead *Signal[uint32]
	// followers are the views that follow another's frame, and followMoved
	// says what they follow changed.
	followers   []*node
	followMoved bool
	// scrollTargets are the views whose ScrollTarget names a scroll view.
	scrollTargets []*node
	// framesMoved says a frame, a scroll, a deletion, a restyle layout reads or a Visibility changed the boxes the layout audit draws since a round last looked; auditRead, bumpAudit and tickAudit are what keep them up to date, nil until DevTools' overlay mounts (keepAudit).
	framesMoved bool
	auditRead   func() bool
	bumpAudit   func()
	tickAudit   func()
	// devDrawn tracks drawn geometry (transforms, animations, transitions, sticky shifts) while DevTools or their overlay read bounds; nil in release builds.
	devDrawn           *devDrawn
	syncDevDrawnFn     func(time.Time)
	devNative          *devGeometryState
	devSource          func(func(driver.GeometrySnapshot))
	webDispatch        func(*Tree, *node, driver.Event)
	webClose           func(*Tree, *node)
	updateListsFn      func() bool
	flushListsFn       func()
	listContentChanged []*node
	nav                *navHooks
	// edgeBars are the views that are bars over a scroll view's side, and
	// edgeScrolls the scroll views they last reached into.
	edgeBars, edgeScrolls []*node
	// commits counts commits, the last of which started at commitStart;
	// paceStop cancels the frame paced lists wait for.
	commits     int
	commitStart time.Time
	paceStop    func()
	// work, layoutStats and phaseClock track cumulative work counts and
	// optional per-phase commit timings (phases.go).
	work        driver.WorkCounts
	layoutStats layout.Stats
	phaseClock  phaseClock
	// pageEpoch, pageOrigins and pageOriginWalk cache surfaceBounds origins
	// per node epoch (page_origin.go).
	pageEpoch      uint64
	pageOrigins    []pageOrigin
	pageOriginWalk []*node
	// views and waiting pace views over frames (pace.go): waiting are the
	// views not made yet whose parents are.
	views   viewPace
	waiting []*node
	// classParents coalesces child-order and spacing changes per parent until resolve, so invalidating child order never walks siblings. Its bool keeps spacing that a class replacement removed.
	classParents map[*node]bool
	// peerStyled enables sibling-state tracking; peerParents batches changes per parent.
	peerStyled      bool
	peerParents     map[*node]struct{}
	refreshingPeers bool
	// containers are the @container views, with the width their readers
	// were resolved at (containers.go); containerReaders the views whose
	// container queries resolve again before the next layout.
	containers       map[*node]*classContainer
	containerReaders map[*node]struct{}
	peerScan         *peerWalk
	// Relational classes coalesce updates within their source's scope.
	relationSources     map[*node]*node
	relationRoots       map[*node]struct{}
	relationScopes      map[*node][]*node // relationSources by scope, nil until needed
	refreshingRelations bool
	// bars draws the bars of scroll views that have none of their own,
	// watches hear scroll views move (scrollbars.go), and boundsWatches
	// hear views move in their overlay host (hoist.go).
	bars          ScrollbarMaker
	watches       []*scrollWatch
	boundsWatches []*boundsWatch
	// directionWatches hear views turn right to left and back (direction.go).
	directionWatches []*directionWatch
	// focus is the node with the keyboard focus, whatever tracks it,
	// blurredHidden is the hidden focused editor, or the focused view on a
	// covered page, whose blur was already sent while waiting for the
	// platform's EventBlur, and focusChain is the focus and the nodes around
	// it, which hold stateFocusWithin (updateFocusWithin). focusMoved asks
	// the next commit to walk them.
	focus         *node
	blurredHidden *node
	focusChain    []*node
	focusMoved    bool
	// focusStart is where the focus was as its view left the tree, until something takes it, and focusStartSent the views last sent for it (ItemFocusStart).
	focusStart     focusStart
	focusStartSent [2]NodeID
	focusStarted   bool // TakeFocusStarted
	// modality is what the user last gave the surface input with
	// (driver.EventInputModality), 0 before any. focusVisible is whether
	// the focus shows (focusShows), decided as it moves and again as a key
	// is typed; focusVisibleOn is the node holding stateFocusVisible, and
	// focusParts the nodes whose part shows the focus (PartStates.Focused),
	// restyled as it starts or stops showing (updateFocusVisible).
	modality       uint32
	focusVisible   bool
	focusVisibleOn *node
	focusParts     []*node
	// focusByKeyboard is whether the keyboard moved the focus where it
	// is (keyboardMovesFocus), decided as it moves and kept whatever is
	// typed meanwhile; focusHint is the node whose tooltip that focus
	// shows (updateFocusHint). focusNoReveal is the target of the latest
	// programmatic ItemFocus (Ref.Focus, AutoFocus, Remount, LabelFor),
	// which suppresses automatic keyboard-traversal scroll reveal when its
	// EventFocus arrives.
	focusByKeyboard bool
	focusHint       *node
	focusNoReveal   *node
	// focusAsked is the view the app last asked to focus, by a Ref's Focus or an input's AutoFocus, and modalFocus the one an opening modal gave the focus until the platform reports a focus or the user gives input (focusModal).
	focusAsked, modalFocus *node
	// modalBacks are the views the open modals give the focus to as they close (focusUnderModal).
	modalBacks []modalFocusBack
	// activated is the owner of the view the user's input last landed on, a press, a touch or a menu chosen, until the commit after it, which lets a confined owner move the focus (mayMoveFocus).
	activated *Scope
	// yielding are the views with YieldsToControls (updateYielding).
	yielding []*node
	// frames are the views other than the root and modals that host a confined owner's overlays (Scope.Confine), which layout places after the root's.
	frames []*node
	// reveals are the Reveals asked for, done at the commit's layout.
	reveals []reveal
	// anchoredScrolls are the Scrolls with AnchorContent, and scrollAnchors what each keeps in place through a round's layout (scrollanchor.go).
	anchoredScrolls []*node
	scrollAnchors   []scrollAnchor
	// edgePinned are plain vertical scroll views pinned to an edge while
	// estimated content settles (edgepin.go).
	edgePinned []*node
	// pendingOverflow holds parents whose children's hit areas changed outside
	// a layout walk (late pacing/culling creation, reclaim, or HitSlop updates).
	pendingOverflow []*node
	// pointerStyled is set once a style has named PointerEvents, as apps
	// without one skip their walk; pointersMoved asks the next commit
	// for it (updatePointerEvents).
	pointerStyled, pointersMoved bool
	// replacing holds, by element and component type, the fields an
	// XFunc beside them replaces (twins.go).
	replacing map[reflect.Type][]twin
	// lscratch and sscratch are where restyle builds layout and resolved styles
	// without escaping locals to the heap on every restyle; cnormal, cimportant,
	// cnprops and ciprops do the same for resolving Tailwind classes.
	lscratch            layout.Style
	sscratch            Style
	cnormal, cimportant Style
	cnprops, ciprops    classProps
	// effectsCache shares immutable resolved *driver.Effects across sibling views
	// in this tree, and vsCache deduplicates repeated ViewStyle snapshots
	// (including those with Effects or dynamic StyleFuncs) without map-key allocs.
	effectsCache effectsCache
	vsCache      vsCache
	// lastItems is how many items the last commit sent, lastShared
	// whether its batch was these items (CommitShared), and sharedBatch
	// the MountBatch header reused by CommitShared.
	lastItems   int
	lastShared  bool
	sharedBatch driver.MountBatch
	// highlights, while an UpdateHighlights is mounted, outlines what each commit changed.
	highlights     *highlights
	overlayMounted bool
	// appDeleted records whether the current commit deleted any node outside DevTools' overlay.
	appDeleted bool
	// devSurface is this tree's devtools.Surface, shared between devtools.Register and devtools.MountOverlay.
	devSurface *devSurface
	// record, while DevTools record a test, hears what the user does; devScrolls holds each scroll view's offset until the scroll is a step (devFlushScrolls).
	record     func(devtools.Step)
	devScrolls map[*node]Point
	// follower, while nsgo dev -automation's agent follows the tree (devtools.Surface.Follow), hears each batch it commits and each event it dispatches.
	follower devtools.Follower
	// suspended holds the regions of the Contents of the Suspenses that wait, whose views hide.
	suspended map[*node]bool
	// gpuSubmit forwards off-commit GPUFrames directly to the platform backend.
	gpuSubmit func(driver.GPUFrame)
	// gpuAuto is set while gpuSubmit is the one connectGPU chose.
	gpuAuto bool
	// reconnectGPU, set once a GPU view mounts, connects gpuSubmit again when the platform changes.
	reconnectGPU func()
	// platform is the backend surface t's batches mount on (SetPlatform); a window's differs from the text engine, which every surface shares.
	platform any
}

// report is a handler to run under owner after the commit.
type report struct {
	owner *node
	fn    func()
}

// after runs fn under n's owner once the commit's items are out.
func (t *Tree) after(n *node, fn func()) { t.reports = append(t.reports, report{n, fn}) }

// nodeFlags holds copy-on-write ownership and dirty bits for node state.
type nodeFlags uint32

const (
	flagBaseOwned nodeFlags = 1 << iota
	flagStyleOwned
	flagPropsOwned
	flagSentVSOwned
	flagPartsDirty
	flagFastText
	flagFlatDirty
	flagFlatOwned
	flagChildrenQueued
	flagPeerQueued
	flagClassKidsQueued
	flagHasTooltip
	flagElement
	flagClassShared
	flagClassEnvBound
	flagClassThemeBound
	flagHandedOn // its view went to the node that took its place (handOn)
	flagPaletteSub
)

// nodeExtra holds rare per-node element payloads and feature state, allocated
// lazily only when a node sets one of these fields; plain views and texts share
// the read-only zeroExtra sentinel.
type nodeExtra struct {
	// contentBox is allocated only when a Ref observes its layout content box.
	contentBox *Signal[Bounds]
	// pointerLocked is allocated only when a Ref observes its pointer lock.
	pointerLocked *Signal[bool]

	responder    *Responder // a view's part in the touch responder
	drop         *viewDrop
	follow       *following  // what its frame follows (View.Follow)
	scrollTarget *Ref        // scroll view this view hands scrolls to (View.ScrollTarget)
	match        string      // View.MatchID
	keyContext   *keyContext // View.KeyContext
	// tip is the tooltip's: what shows it as the pointer comes onto the
	// view or the keyboard's focus into it, and hides it.
	tip *tooltipHooks
	// tooltipOwner marks the synthetic root containing an anchor's hint.
	tooltipOwner       *node
	tooltipDescription string
	// tooltipNames says tooltipDescription is plain text for this element alone, which names it when nothing else does.
	tooltipNames bool
	// yields is View.YieldsToControls, and yielded that such a view holds an accessible control now (updateYielding).
	yields, yielded bool

	labels *labelRelations
	// viewMenu is the system's menu a tap on the view opens (IOSViewProps.Menu);
	// contextMenu is the system's context menu a long press or secondary click opens (IOSViewProps.ContextMenu).
	viewMenu, contextMenu *viewMenu
	// cellRecycle counts how many times a core.List cell wrapper has been spared or recycled,
	// so active-descendant references never linger onto a cell reused for another row.
	cellRecycle uint64
	// reusedIn is the commit that last gave a core.List cell another row.
	reusedIn int
	// bound are the animated values its gestures and scrolling set, as
	// an element last bound them (rebind).
	bound        *boundValues
	env          *envValues // what its padding's and margin's terms come to
	input        *inputNode
	scroll       *scrollNode
	image        *imageNode
	cursorPixels *[2]pixelFrame
	hoist        *hoistNode // an overlay's or a modal's
	hosted       []*node    // the overlays and modals this root view, modal or frame hosts
	attach       *attachNode
	screen       *screenNode
	list         *listNode
	canvas       *canvasNode
	gpu          *gpuNode
	shader       *shaderNode
	fx           *fxNode // an effect's, a transition's or a navigation's shader
	icon         *iconNode
	web          *webNode
	video        *videoNode
	native       *nativeNode
	// accessory is an InputAccessoryView's: a layout root as wide as the
	// surface that no view holds.
	accessory *accessoryNode
	pip       *pictureInPictureNode
	anim      *viewAnimation // the animated values bound to the view
	part      PartStates     // the states it is styled in as a control's part
	// edgeBar is the scroll view side the view is a bar over.
	edgeBar *EdgeBar
	// place is the holder a place region shows; held the holder whose
	// content this region is.
	place, held *Holder
	// placeholder is the unbuilt row of a lazy Each this view stands in for.
	placeholder rowPlaceholder
	// elemState holds optional per-prop composition state for an Element
	// (state style overrides, classList, Scroll NoShrink, Input InputSource);
	// nil for ordinary elements.
	elemState *elementState
	// selection holds rich Markdown/HTML selection semantics when set (e.g. by base/textview).
	selection *selectionNode
	endStop   func() bool // stops the OnTransitionEnd waiting for its transition
	fill      *Size       // the size a root fills, if it fills one

	elevation  Points // Android.Elevation
	material   driver.BackdropMaterial
	appearance Appearance // what its subtree forces (Scope.SetSubtreeAppearance)
}

type node struct {
	parent   *node
	owner    *Scope
	children []*node
	flat     []*node // native children, through regions

	// base, style, props, h, and nodeExtra are always non-nil, pointing at
	// read-only sentinels or shared interned values until a node needs its own.
	base   *Style
	dyn    *Style // the StyleFunc's, kept once and updated in place
	style  *Style // base and dyn merged, with the states' styles
	props  *driver.ViewProps
	h      *handlers
	ink    *textColorBinding
	cls    *nodeClasses // its Tailwind classes
	passed *textFields  // interned text fields it passed its children last
	lstyle *layout.Style
	text   *textNode
	ref    *Ref
	*nodeExtra

	// synced is the count of its children's roundings syncFrames last
	// took their frames after (layout.State.Rounds).
	synced uint64
	sent   sent
	lstate *layout.State
	frame  Bounds

	id    NodeID // 0 for regions
	color Color  // text color the node has, for CurrentColor

	kind       driver.ViewKind // 0 for regions
	states     uint8
	ownPointer PointerEvents
	pace       uint8 // paceWaiting or paceNow, until its view is made
	flags      nodeFlags
	cullStamp  uint32 // the cull walk that found a scroll view under it
	scrollAxes uint8  // cached unconstrained scroll axes + container main axis (syncScrollAxes)

	showsExpanded              bool
	pointerNone, pointerTarget bool
	envBound                   bool
	confines                   bool
	transformed                bool
	hidden                     bool
	noScrollAnchor             bool
	covered                    bool // a screen DisplayNone hides only as another of its stack covers it: its view hides, its layout stays as it last showed
	headerView                 bool
	inputBar                   bool
	panning                    bool // it follows pans: OnPan or PanValues
	pinching                   bool // it follows pinches: OnPinch or PinchValue
	rotating                   bool // it follows rotations: OnRotation or RotationValue
	isStack                    bool
	layoutDirty                bool
	transit                    bool // in Tree.transits
	restyled                   bool // in Tree.ending
	queued                     bool // a boundary waiting in Tree.boundaries
	rtl                        bool // laid out right to left
	isRoot                     bool // a layout root: the root view, an overlay or a modal
	created                    bool
	cullMade                   bool // the last cull walk under it found every view made
	deleted                    bool
	childrenDirty              bool
	dirty, dirtyKids           bool
	unresolved, resolveKids    bool
}

func (n *node) ownExtra() *nodeExtra {
	if n.nodeExtra == &zeroExtra {
		n.nodeExtra = new(nodeExtra)
	}
	return n.nodeExtra
}

func (n *node) hasFlag(f nodeFlags) bool { return n.flags&f != 0 }

func (n *node) palette() driver.ColorLookup {
	if n.ink != nil && n.ink.palette != nil {
		return (*paletteLookup)(n.ink.palette)
	}
	return nil
}

func (t *Tree) ensurePaletteBinding(owner *Scope) *textColorBinding {
	if owner == nil {
		owner = t.root
	}
	b := t.textColors[owner]
	if b != nil {
		return b
	}
	if t.textColors == nil {
		t.textColors = make(map[*Scope]*textColorBinding)
	}
	b = &textColorBinding{
		rebind: NewSignal(owner, uint64(0)),
		nodes:  make(map[*node]struct{}),
	}
	t.textColors[owner] = b
	t.within(owner, func() {
		owner.addCleanup(func() { delete(t.textColors, owner) })
		owner.renderEffect(func() {
			b.rebind.Get()
			p := owner.palettePtr()
			color := p.Text
			if color == 0 {
				dp := t.rt.defaultTheme().Light
				if owner.Dark() {
					dp = t.rt.defaultTheme().Dark
				}
				color = dp.Text
			}
			if b.color != color {
				b.color = color
				for n := range b.nodes {
					t.markResolve(n)
				}
			}
			if !samePalette(b.palette, p) {
				b.palette = p
				for n := range b.paletteNodes {
					n.flags |= flagPartsDirty
					t.markResolve(n)
				}
			}
		})
	})
	return b
}

// setPaletteSub updates n's default-ink and palette-role membership on b,
// cleanly migrating n across bindings when a subtree gains a new theme or
// appearance scope.
func (t *Tree) setPaletteSub(n *node, b *textColorBinding, wantInk, wantPalette bool) {
	if !wantInk && !wantPalette {
		if n.ink != nil {
			delete(n.ink.nodes, n)
			if n.hasFlag(flagPaletteSub) {
				delete(n.ink.paletteNodes, n)
				n.flags &^= flagPaletteSub
			}
			n.ink = nil
		}
		return
	}
	prev := n.ink
	if prev != nil && prev != b {
		delete(prev.nodes, n)
		if n.hasFlag(flagPaletteSub) {
			delete(prev.paletteNodes, n)
			n.flags &^= flagPaletteSub
		}
	}
	n.ink = b
	if wantInk {
		b.nodes[n] = struct{}{}
	} else if prev == b {
		delete(b.nodes, n)
	}
	if wantPalette {
		if !n.hasFlag(flagPaletteSub) {
			if b.paletteNodes == nil {
				b.paletteNodes = make(map[*node]struct{})
			}
			b.paletteNodes[n] = struct{}{}
			n.flags |= flagPaletteSub
		}
	} else if n.hasFlag(flagPaletteSub) {
		delete(b.paletteNodes, n)
		n.flags &^= flagPaletteSub
	}
}

func scopeContains(anc, s *Scope) bool {
	for ; s != nil; s = s.parent {
		if s == anc {
			return true
		}
	}
	return false
}

// markScopePalettes updates bindings and subscribed nodes affected when scope
// installs a new theme or subtree appearance override after mount.
func (t *Tree) markScopePalettes(scope *Scope) {
	for owner, b := range t.textColors {
		if scopeContains(scope, owner) {
			b.rebind.Update(func(v uint64) uint64 { return v + 1 })
			continue
		}
		for n := range b.nodes {
			if scopeContains(scope, n.owner) {
				t.markResolve(n)
			}
		}
		for n := range b.paletteNodes {
			if scopeContains(scope, n.owner) {
				n.flags |= flagPartsDirty
				t.markResolve(n)
			}
		}
	}
}

func (n *node) usesPalette(inherited textFields) bool {
	if n.style.usesPalette() || inherited.usesPalette() {
		return true
	}
	if n.text != nil {
		for i := range n.text.spans {
			if n.text.spans[i].style.usesPalette() {
				return true
			}
		}
	}
	if n.screen != nil && (n.screen.headerStyle.usesPalette() || n.screen.headerClass.usesPalette()) {
		return true
	}
	return false
}

func cloneCursorHeaders(ci *CustomCursor) *CustomCursor {
	if ci == nil || (len(ci.Image.Headers) == 0 && len(ci.Image2x.Headers) == 0) {
		return ci
	}
	cp := *ci
	cp.Image = cloneImageSource(cp.Image)
	cp.Image2x = cloneImageSource(cp.Image2x)
	return &cp
}

func (n *node) setBase(t *Tree, s *Style) {
	if ci := cloneCursorHeaders(s.CursorImage); ci != s.CursorImage {
		cp := *s
		cp.CursorImage = ci
		s = &cp
	}
	n.flags &^= flagBaseOwned
	n.base = t.internStyle(s)
}

func (n *node) setSharedBase(ss *SharedStyle) {
	n.flags &^= flagBaseOwned
	n.base = ss.ptr()
}

func (n *node) ownBase() *Style {
	if n.flags&flagBaseOwned == 0 {
		cp := *n.base
		n.base = &cp
		n.flags |= flagBaseOwned
	}
	return n.base
}

func (n *node) ownProps() *driver.ViewProps {
	if n.flags&flagPropsOwned == 0 {
		cp := *n.props
		n.props = &cp
		n.flags |= flagPropsOwned
	}
	return n.props
}

func (n *node) setProps(p driver.ViewProps) {
	if p == zeroViewProps {
		n.props = &zeroViewProps
		n.flags &^= flagPropsOwned
		return
	}
	if p == defaultTextProps {
		n.props = &defaultTextProps
		n.flags &^= flagPropsOwned
		return
	}
	*n.ownProps() = p
}

func (n *node) ownHandlers() *handlers {
	if n.h == &noHandlers {
		n.h = new(handlers)
	}
	return n.h
}

func (n *node) setHandlers(h handlers) {
	if h.empty() {
		n.h = &noHandlers
		return
	}
	if n.h == &noHandlers {
		n.h = new(handlers)
	}
	*n.h = h
}

func (n *node) ownClasses() *nodeClasses {
	if n.cls != nil && n.hasFlag(flagClassShared) {
		cp := *n.cls
		n.cls = &cp
		n.flags &^= flagClassShared
	}
	return n.cls
}

func (n *node) hasParentSpacing() bool {
	p := n.nativeParent()
	return p != nil && p.cls != nil && (p.cls.spacing.hasSpaceX || p.cls.spacing.hasSpaceY)
}

type handlers struct {
	press, longPress, pressDown, pressUp func(PressEvent)
	focusIn, focusOut                    func()
	mouseEnter, mouseLeave, mouseMove    func(MouseEvent)
	mouseDown, mouseUp                   func(MouseButtonEvent)
	auxClick                             func(AuxClickEvent)
	pointerDelta                         func(dx, dy float64)
	pointerUnlock                        func()
	textSelection                        func(TextSelection)
	selectionAction                      func(string)
	focus, blur                          func()
	keyDown                              func(KeyEvent) bool
	keyUp                                func(KeyEvent)
	touch, touchCapture                  func(TouchEvent)
	contextMenu                          func(ContextMenuEvent)
	change, submit                       func(string)
	scroll, pressOutside                 func(Point)
	layout                               func(Bounds)
	cancel                               func()
	loadStart, loadEnd                   func()
	progress                             func(int64, int64)
	load                                 func(Size)
	loadError                            func(error)
	pan                                  func(PanEvent)
	pinch, rotation                      func(GestureEvent)
	wheel                                func(WheelEvent) bool
	fileEnter, fileLeave                 func()
	fileDrop                             func([]string)
	dragFilesEnd                         func(DragOperation)
	valueEnter, valueMove, valueLeave    func(ValueDropEvent)
	valueDrop                            func(ValueDropEvent)
	action                               func(string)
	canvasAction                         func(CanvasActionEvent)
	transitionEnd                        func()
}

func (h *handlers) empty() bool {
	return h.press == nil && h.longPress == nil && h.pressDown == nil && h.pressUp == nil &&
		h.focusIn == nil && h.focusOut == nil &&
		h.mouseEnter == nil && h.mouseLeave == nil && h.mouseMove == nil &&
		h.mouseDown == nil && h.mouseUp == nil && h.auxClick == nil &&
		h.pointerDelta == nil && h.pointerUnlock == nil &&
		h.textSelection == nil && h.selectionAction == nil &&
		h.focus == nil && h.blur == nil &&
		h.keyDown == nil && h.keyUp == nil &&
		h.touch == nil && h.touchCapture == nil &&
		h.contextMenu == nil &&
		h.change == nil && h.submit == nil &&
		h.scroll == nil && h.pressOutside == nil &&
		h.layout == nil && h.cancel == nil &&
		h.loadStart == nil && h.loadEnd == nil &&
		h.progress == nil && h.load == nil && h.loadError == nil &&
		h.pan == nil && h.pinch == nil && h.rotation == nil &&
		h.wheel == nil &&
		h.fileEnter == nil && h.fileLeave == nil && h.fileDrop == nil && h.dragFilesEnd == nil &&
		h.valueEnter == nil && h.valueMove == nil && h.valueLeave == nil && h.valueDrop == nil &&
		h.action == nil && h.canvasAction == nil && h.transitionEnd == nil
}

// textFitState holds fit-to-box text state allocated only when a text shrinks to fit.
type textFitState struct {
	fitted   driver.PreparedText
	fitTrees []*fittedAttachmentNode
	fitText  driver.AttributedText
	fitStale bool
}

// textAttachState holds attachment sizing and baseline state allocated only
// when a text node contains inline attachments or participates in baseline
// alignment inside an attachment.
type textAttachState struct {
	attachWidth, settledWidth Points
	baselineY                 Points
	attachLaid                bool
	baselineSet               bool
	baselineOK                bool
}

const (
	tfColorAtDraw uint8 = 1 << iota
	tfHasStyleHash
	tfSingleFast
)

type textNode struct {
	content   string
	lines     func([]TextLine) // OnTextLayout
	spans     []spanNode
	text      driver.AttributedText // what was prepared
	prepLease *coretext.PreparedLease
	// layout is the layout sent last, which Ref's text queries read.
	layout driver.TextLayout
	// laid retains the last shareable final layout for this node so that when
	// the text changes (e.g. rows moving in a ticking table) the outgoing
	// layout can be returned to Tree.measures for another node to reuse.
	laid *laidTextState
	// fitState holds fit-to-box state, allocated lazily only when fit is used.
	fitState *textFitState
	// An attachment reads the line's baseline before the text is sent. Keep that layout for emission, and its baseline for later commits.
	pending     *driver.TextContent
	attachState *textAttachState
	// mouse follows the mouse on its spans, made for the first that
	// follows it.
	mouse *spanMouse
	// engine measures the words of minContent, whose width minWidth
	// caches while it is not negative.
	engine driver.TextEngine
	// hash is text's layout hash, which measures keys its sizes by.
	hash      uint64
	styleHash uint64
	measures  *coretext.MeasureCache

	// maxLines and attachments fit comfortably in int32 and keep textNode compact.
	maxLines    int32
	attachments int32
	// fonts is the tree's fonts it was prepared with.
	fonts uint32
	// minScale is the least fit shrinks the text to.
	minScale float32
	maxScale float32
	// ratio is the device pixels per point its sizes round up to.
	ratio    float32
	minWidth Points
	box      Bounds
	sentBox  Bounds
	shownBox Bounds // where the layout went: box, moved by its vertical alignment

	ellipsize EllipsizeMode
	alignV    TextAlignVertical
	// selectable is the text's own Selectable, over the UserSelect it
	// inherits.
	selectable Selectable
	// listenForSpan can install a press listener just to receive span events.
	ownPress bool
	// noScale and maxScale limit the user's text size setting.
	noScale bool
	// fit shrinks the text into its box, down to minScale.
	fit       bool
	stale     bool // content or style changed since prepared
	fontStale bool // a font family this text depends on changed
	resent    bool // a new prepared text needs a new layout
	// noWrap keeps the lines unwrapped (WhiteSpaceNoWrap).
	noWrap     bool
	resolved   bool  // tn.text has been resolved at least once (prepared may be lazy)
	cacheFlags uint8 // tfColorAtDraw | tfHasStyleHash | tfSingleFast
}

func (tn *textNode) ensureAttachState() *textAttachState {
	if tn.attachState == nil {
		tn.attachState = &textAttachState{}
	}
	return tn.attachState
}

func (tn *textNode) setFlag(flag uint8, on bool) {
	if on {
		tn.cacheFlags |= flag
	} else {
		tn.cacheFlags &^= flag
	}
}

func (tn *textNode) hasCacheFlag(flag uint8) bool {
	return tn.cacheFlags&flag != 0
}

func (tn *textNode) ensureFitState() *textFitState {
	if tn.fitState == nil {
		tn.fitState = &textFitState{}
	}
	return tn.fitState
}

// ensurePrepared returns tn's PreparedText, taking a shared state from the
// current commit's SharedPrepared cache or preparing tn.text on demand.
func (tn *textNode) ensurePrepared() driver.PreparedText {
	if tn.prepLease != nil {
		return tn.prepLease.Prepared()
	}
	if tn.engine == nil {
		return nil
	}
	if tn.measures != nil {
		singleFast := tn.hasCacheFlag(tfSingleFast)
		if !singleFast {
			if lease := tn.measures.GetSharedPrepared(tn.hash, &tn.text, tn.hasCacheFlag(tfColorAtDraw)); lease != nil {
				tn.setPrepared(lease)
				return lease.Prepared()
			}
		}
		tn.measures.Prepares++
		var p driver.PreparedText
		if tn.measures.Timing {
			started := time.Now()
			p = tn.engine.Prepare(&tn.text)
			tn.measures.RecordTypeset(time.Since(started))
		} else {
			p = tn.engine.Prepare(&tn.text)
		}
		lease := tn.measures.NewLease(p)
		if !singleFast {
			tn.measures.PutSharedPrepared(tn.hash, &tn.text, lease)
		}
		tn.setPrepared(lease)
		return p
	}
	p := tn.engine.Prepare(&tn.text)
	tn.prepLease = coretext.NewPreparedLease(p)
	return p
}

// size returns what the prepared text measures wrapped at width.
func (tn *textNode) size(width Points) Size {
	if tn.measures == nil {
		p := tn.ensurePrepared()
		if p == nil {
			return Size{}
		}
		return p.Measure(width)
	}
	return tn.measures.SizeWith(tn.hash, width, tn.ensurePrepared)
}

// attachmentSpace is the space its attachments are laid out in, as CSS
// lays out an inline-block in its containing block: the text's content
// width, which their percentages are of and which they shrink to fit, and
// their content's height. Before the text has a width, their max-content.
func (tn *textNode) attachmentSpace() Size {
	if as := tn.attachState; as != nil && as.attachLaid {
		return Size{Width: as.attachWidth, Height: attachmentSpace}
	}
	return Size{Width: maxContentWidth, Height: attachmentSpace}
}

// attachmentAvailable is attachmentSpace as layout takes it.
func (tn *textNode) attachmentAvailable() layout.Size[layout.AvailableSpace] {
	space := tn.attachmentSpace()
	return layout.Size[layout.AvailableSpace]{Width: rootWidth(space.Width), Height: layout.Definite(float32(space.Height))}
}

// fitContent returns the width a wrapping text whose box takes its width
// from its content breaks its lines in, given room points: CSS's
// fit-content. Its words stay whole in less room than its longest one,
// which then sets its width, unless its box's maximum width, limit, is
// narrower still, and it breaks its words in that. A text that fits in
// room unbroken has its words left unmeasured.
func (tn *textNode) fitContent(room Points, limit layout.Opt) Points {
	if !tn.resolved || tn.size(Auto).Width <= room {
		return room
	}
	// Rounded up as a measured width is: in exactly its natural width, a
	// word laid out in its line could come out a hair wider and break.
	longest := ceil(tn.minContent(), tn.ratio)
	if limit.Valid {
		longest = min(longest, Points(limit.Value))
	}
	return max(room, longest)
}

// minContent returns the text's min-content width: its widest word, or
// character when lines may break anywhere, measured alone.
func (tn *textNode) minContent() Points {
	if tn.minWidth >= 0 {
		return tn.minWidth
	}
	tn.minWidth = 0
	if tn.engine == nil {
		return 0
	}
	spans := tn.text.Spans
	atts := tn.text.Attachments
	spansOrdered := len(spans) > 0
	for i, sp := range spans {
		if sp.End < sp.Start || (i > 0 && sp.Start < spans[i-1].End) {
			spansOrdered = false
			break
		}
	}
	attsOrdered := len(atts) > 0
	for i := 1; i < len(atts); i++ {
		if atts[i].Offset < atts[i-1].Offset {
			attsOrdered = false
			break
		}
	}
	base := driver.AttributedText{Style: tn.text.Style}
	// Words are measured without the indent, which the first word of each
	// paragraph adds.
	indent := tn.text.Style.Indent
	base.Style.Indent = 0
	widen := func(w Points, first bool) {
		if first {
			w += indent
		}
		if w > 0 {
			tn.minWidth = max(tn.minWidth, ceil(w, tn.ratio))
		}
	}
	// The words a TextBatcher measures together, and which of them are the
	// first of their paragraphs.
	batch := tn.measures != nil && tn.measures.Batcher != nil
	var words []driver.AttributedText
	var firsts []bool
	var seenPlain map[string]struct{}
	var seenStyled map[uint64]struct{}
	var seed maphash.Seed
	spanIdx, attIdx := 0, 0
	prevEnd := -1
	ranges := breakWords
	if b := tn.text.Style.LineBreak; b != 0 {
		ranges = func(s string) []wordRange { return lineUnits(b, s) }
	}
	for _, r := range ranges(tn.text.Text) {
		first := indent > 0 && (prevEnd < 0 || strings.Contains(tn.text.Text[prevEnd:r.start], "\n"))
		prevEnd = r.end
		// Measure the word as it lies in the text: its spans and
		// attachments decide its width, not the base style alone.
		// MaxLines, Ellipsize and Shadow do not affect a single
		// unwrapped word, so leave them zeroed to share cache entries.
		var at driver.AttributedText
		if (len(spans) == 0 || spansOrdered) && (len(atts) == 0 || attsOrdered) {
			at = base
			at.Text = tn.text.Text[r.start:r.end]
			if spansOrdered {
				for spanIdx < len(spans) && spans[spanIdx].End <= r.start {
					spanIdx++
				}
				for j := spanIdx; j < len(spans) && spans[j].Start < r.end; j++ {
					sp := spans[j]
					sp.Start, sp.End = max(sp.Start, r.start)-r.start, min(sp.End, r.end)-r.start
					if sp.End > sp.Start {
						at.Spans = append(at.Spans, sp)
					}
				}
			}
			if attsOrdered {
				for attIdx < len(atts) && atts[attIdx].Offset < r.start {
					attIdx++
				}
				for ; attIdx < len(atts) && atts[attIdx].Offset < r.end; attIdx++ {
					att := atts[attIdx]
					att.Offset -= r.start
					at.Attachments = append(at.Attachments, att)
				}
			}
		} else {
			at = tn.text.Slice(r.start, r.end)
			at.MaxLines, at.Ellipsize, at.Shadow, at.Origin = 0, 0, driver.TextShadow{}, nil
			at.Style.Indent = 0
		}
		// A paragraph's first word is measured each time, as its indent
		// sets it apart from the same word elsewhere.
		if !first && len(at.Spans) == 0 && len(at.Attachments) == 0 {
			if seenPlain == nil {
				seenPlain = map[string]struct{}{}
			}
			if _, ok := seenPlain[at.Text]; ok {
				continue
			}
			seenPlain[at.Text] = struct{}{}
		} else if !first && tn.measures == nil {
			if seenStyled == nil {
				seed = maphash.MakeSeed()
				seenStyled = map[uint64]struct{}{}
			}
			h := coretext.Hash(seed, &at)
			if _, ok := seenStyled[h]; ok {
				continue
			}
			seenStyled[h] = struct{}{}
		}
		switch {
		case batch:
			words, firsts = append(words, at), append(firsts, first)
		case tn.measures != nil:
			widen(tn.measures.Word(tn.engine, &at), first)
		default:
			p := tn.engine.Prepare(&at)
			widen(p.Measure(Auto).Width, first)
			p.Release()
		}
	}
	if batch {
		for i, w := range tn.measures.Words(tn.engine, words) {
			widen(w, firsts[i])
		}
	}
	return tn.minWidth
}

// wordRange is one word of breakWords: its byte range in the text.
type wordRange struct{ start, end int }

// breakWords splits s where lines may break: after spaces and hyphens, and
// around each Han, Kana and Hangul character, as most of Unicode's line
// breaking rules allow. Trailing spaces hang, so words leave them out.
func breakWords(s string) []wordRange {
	var words []wordRange
	start := 0
	cut := func(end int) {
		if w := strings.TrimRight(s[start:end], " \t\n"); w != "" {
			words = append(words, wordRange{start, start + len(w)})
		}
		start = end
	}
	for i, r := range s {
		size := utf8.RuneLen(r)
		switch {
		case wide(r):
			cut(i)
			cut(i + size)
		case r == ' ' || r == '\t' || r == '\n' || r == '-' || r == '\u2014':
			cut(i + size)
		}
	}
	cut(len(s))
	return words
}

// lineUnits splits s where b lets lines break: at white space, or around each character.
func lineUnits(b LineBreak, s string) []wordRange {
	units := driver.LineUnits(b, s)
	words := make([]wordRange, len(units))
	for i, u := range units {
		words[i] = wordRange{u[0], u[1]}
	}
	return words
}

// wide reports whether lines may break on either side of r: a Han, Kana
// or Hangul character.
func wide(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

// dropTextLayout releases a layout the platform has yet to take.
func (tn *textNode) dropTextLayout() {
	if tn.pending != nil {
		tn.pending.Layout.Release()
		tn.pending = nil
	}
	if tn.attachState != nil {
		tn.attachState.baselineSet = false
	}
}

// setPrepared replaces tn's prepared state with lease (taking ownership of
// one reference on lease).
func (tn *textNode) setPrepared(lease *coretext.PreparedLease) {
	tn.releasePrepared()
	tn.prepLease = lease
}

// releasePrepared drops tn's reference to its prepared text.
func (tn *textNode) releasePrepared() {
	if tn.prepLease != nil {
		tn.prepLease.Release()
		tn.prepLease = nil
	}
}

// LayoutStats implements layout.Node so layout.Compute and layout.Relayout
// attribute cache hits and misses directly to the active tree.
func (n *node) LayoutStats() *layout.Stats {
	if n.owner == nil || n.owner.rt == nil {
		return nil
	}
	return n.owner.rt.layoutStyles.activeStats
}

// laidTextState holds a node's outgoing shareable layout out-of-line so
// textNode stays compact. The matching AttributedText and hash live on
// textNode.text and textNode.hash until the next resolve overwrites them.
type laidTextState struct {
	layout     driver.SharedTextLayout
	box        Size
	missStreak uint8
}

// setLaid retains layout as tn's outgoing shareable layout.
func (tn *textNode) setLaid(box Size, layout driver.SharedTextLayout) {
	if layout != nil {
		layout.Retain()
	}
	tn.releaseLaid()
	if layout != nil {
		st := tn.laid
		if st == nil {
			st = &laidTextState{}
			tn.laid = st
		}
		st.layout = layout
		st.box = box
	}
}

// noteLaidHit resets tn's single-text cache miss streak after a LaidOut hit.
func (tn *textNode) noteLaidHit() {
	if tn.laid != nil {
		tn.laid.missStreak = 0
	}
}

// noteLaidMiss increments tn's single-text cache miss streak (saturating) and
// reports whether tn is a monotonic single-text updater that should stop
// churning LaidCache until it hits or updates alongside siblings.
func (tn *textNode) noteLaidMiss(singleFast bool) bool {
	if !singleFast {
		if tn.laid != nil {
			tn.laid.missStreak = 0
		}
		return false
	}
	st := tn.laid
	if st == nil {
		st = &laidTextState{}
		tn.laid = st
	}
	if st.missStreak < 8 {
		st.missStreak++
		return false
	}
	return true
}

// releaseLaid drops tn's retained reference to its outgoing shareable layout,
// keeping the laidTextState allocation for reuse across commits.
func (tn *textNode) releaseLaid() {
	if tn.laid != nil && tn.laid.layout != nil {
		tn.laid.layout.Release()
		tn.laid.layout = nil
	}
}

// release frees the text's prepared texts and any unsent layout.
func (tn *textNode) release() {
	tn.dropTextLayout()
	tn.releasePrepared()
	tn.releaseLaid()
	tn.laid = nil
	tn.attachState = nil
	if fs := tn.fitState; fs != nil {
		if fs.fitted != nil {
			fs.fitted.Release()
			fs.fitted = nil
		}
		fs.fitTrees = nil
		tn.fitState = nil
	}
}

// fontMultiplier is what the user's text size setting, scale, multiplies
// the text's sizes by.
func (tn *textNode) fontMultiplier(scale float32) float32 {
	return fontMultiplier(scale, tn.noScale, tn.maxScale)
}

// fontMultiplier is what scale, the user's text size setting, multiplies
// a text's sizes by when noScale keeps them or maxScale caps it.
func fontMultiplier(scale float32, noScale bool, maxScale float32) float32 {
	if noScale {
		return 1
	}
	if maxScale >= 1 {
		return min(scale, maxScale)
	}
	return scale
}

type spanNode struct {
	end         int  // end byte in the prepared text, before emoji split the run
	hidden      bool // resolved visibility, including hover styles
	content     string
	copyItem    *driver.ClipboardItem
	testID      string
	style       Style
	press       func(PressEvent)
	long        func(PressEvent)
	contextMenu func(ContextMenuEvent)
	iosMenu     func() []MenuItem
	menu        []driver.MenuEntry
	menuIDs     []uint32
	enter       func(MouseEvent)
	leave       func(MouseEvent)
	tip         Node
	attach      *node        // the view of an attachment
	cls         *spanClasses // its classes, when it has any
	// made is, for an attachment a SpansFunc mounted, the span its view was made of, which the spans that follow keep the view for when they hold the same; scope owns that view.
	made  *Span
	scope *Scope
}

// attachNode is the view of a text's attachment: a layout root of its own at its content size, which the text places in its lines.
type attachNode struct {
	// size, align and descent are what the text was prepared with.
	size    Size
	align   VerticalAlign
	descent Points
	cut     bool // cut off by the text's line limit
	// fitSize is the selected visual size when fitScale is positive.
	fitSize  Size
	fitScale float32
}

type inputNode struct {
	sent      driver.InputConfig // the config last sent
	config    driver.InputConfig
	valueFn   func() string
	value     string // the app's
	shown     string // what the field shows, as far as the engine knows
	count     uint32 // the platform's last edit
	autoFocus bool
	accessory string // the InputAccessoryView's ID
	suggest   *Suggest
	// themeSelection and themeCaret are its theme's colors, which the
	// input shows without a SelectionColor of its style's.
	themeSelection, themeCaret Color
	lineH                      Points
	// ratio is the device pixels per point its sizes round up to.
	ratio float32
	// noScale and maxScale limit the user's text size setting.
	noScale  bool
	maxScale float32

	selection   func(TextRange)
	keyPress    func(string)
	composition func(Composition)
	contentSize func(Size)
	caret       func(CaretEvent)
	paste       func(PasteEvent)
	editAction  func(EditAction)
	// edits are the edit actions the field could take as it last asked for its context menu (Ref.EditActions).
	edits       EditAction
	textCommand func(string)
	caretDrag   func(CaretDrag)
	// measured is what a multiline field is measured with: its value, or
	// its placeholder while empty; sized the value's text, for
	// OnContentSizeChange.
	measured, sized preparedInput
	measuredDirty   bool // measured is deferred while layout is independent of the value
	reported        Size // the content size last reported
	reportedOK      bool
	composing       bool // an input method composition is active
	composedSize    bool // reported was measured while composing
	// continueLists is Input's, and at the selection as far as the engine knows.
	continueLists bool
	at            TextRange
	// typedCaret is where the platform reports the caret after a line break that a list went on from, and listCaret where the value sent for it puts it. They are equal when no report is due.
	typedCaret, listCaret int
	// rebased is the value an edit of a text older than the app's value made of it, nil once the app set another (rebase.go).
	rebased *string
	// Multiline scrolling and app-drawn scroll bar (scrollbars.go).
	ownBar            ScrollbarMaker
	hideIndicator     bool
	barHost           *node
	bar               *Signal[ScrollbarMaker]
	scroll            scroll.Tracker
	platformScroll    Size // non-zero when platform reported its exact scrollable content size
	onScroll          func(ScrollEvent)
	reportHandOn      bool       // tell onScroll the kept view's offset after the commit's layout
	deferredSelection *TextRange // selection queued while hidden before first creation
}

// preparedInput is text of a field prepared in its style.
type preparedInput struct {
	text     driver.AttributedText
	editor   driver.InputTextEngine // what prepared it, nil for the text engine
	ratio    float32                // for editor's display
	prepared driver.PreparedText
}

type scrollNode struct {
	// ownBar is what draws its bar over the app's; hideIndicator is what
	// the app set, config's also while a bar stands in for the indicator.
	// barHost holds the bar (scrollbars.go).
	ownBar        ScrollbarMaker
	hideIndicator bool
	// flexContent is Scroll.FlexContent, and contentGrow the growth it takes from its children (syncContentGrow).
	flexContent bool
	contentGrow float32
	barHost     *node
	bar         *Signal[ScrollbarMaker]
	barInset    *Signal[Edges]
	// sent and sentContent are the config and content size last sent.
	sent        driver.ScrollConfig
	sentContent Size
	// sentFitted is the content size the platform has (fittedContent), and
	// contentEnd how far down the content reaches, even short of the view.
	sentFitted Size
	contentEnd Points
	config     driver.ScrollConfig
	content    Size
	scroll.Tracker
	// start is the ContentOffset it was sent before it first showed.
	start Point
	zoom  float32 // the last reported
	// dragging tracks an active user drag; animating is true after an animated
	// programmatic scroll is acknowledged until EventScrollEnd or drag start;
	// programmatic is reported on ScrollEvent.Programmatic.
	dragging     bool
	animating    bool
	programmatic bool
	on           scrollSpec
	resend       bool // EventRefresh came: send the config again
	// by is the ItemScrollBy the lists ask for in this commit, sent with
	// the content size; to the ItemScrollTo their parent-viewport lists
	// ask for.
	by Point
	to *driver.MountItem
	// asked is the part of by the app asked for (Ref.ScrollBy), which goes out as it is; limitAnchor keeps the rest within the content.
	asked Point
	// dependents are the lists in this view's viewport; sticky the cells
	// sent in its last ItemStickyCells.
	dependents []*listNode
	sticky     []stickyRange
	// reported is when OnScroll last ran, latest the offset it runs with
	// next, waiting whether a timer waits for the throttle to pass, and
	// waitStop cancels that timer when a subscribed phase boundary flushes
	// early.
	reported      time.Time
	latest        Point
	waiting       bool
	waitStop      func() bool
	reportHandOn  bool // tell onScroll the kept view's offset after the commit's layout
	appDragging   bool
	hasAppDragEnd bool
	appDragEndSeq uint32
	// anchorPastStart is Scroll.AnchorContentPastStart.
	anchorPastStart bool
	// edge pins a vertical scroll view to start or end while estimated content
	// settles after a jump or desktop Home/End key (edgepin.go).
	edge              *edgePin
	lastStep          Point
	keyScrollPending  bool
	keyScrollAnimated bool
	keyScrollTo       Point
	// effects are the edge effects it asks for, and edges what its bars
	// measured (markEdgeScrolls).
	effects EdgeEffects
	edges   [4]driver.ScrollEdge
	// Deferred scroll/zoom commands queued while hidden before first creation.
	deferredScroll     bool
	deferredScrollAnim bool
	deferredOffset     Point
	deferredZoom       *driver.ZoomRequest
	deferredZoomAnim   bool
}

// settled reports whether every scroll the core asked for was applied.
func (sc *scrollNode) settled() bool {
	return sc.Tracker.Settled() && sc.by == (Point{}) && sc.to == nil
}

// main is p along the scroll view's axis.
func (sc *scrollNode) main(p Point) Points {
	if sc.config.Horizontal {
		return p.X
	}
	return p.Y
}

// along is a point offset by d along the scroll view's axis.
func (sc *scrollNode) along(d Points) Point {
	if sc.config.Horizontal {
		return Point{X: d}
	}
	return Point{Y: d}
}

type sent struct {
	parent    *node
	viewStyle *driver.ViewStyle // always non-nil (&defaultViewStyle, interned, or owned)
	props     *driver.ViewProps // always non-nil (&zeroViewProps, &defaultTextProps, or immutable snapshot)
	children  []*node
	events    driver.EventMask
	frame     Bounds
	overflow  Bounds // the area ItemOverflow last gave
	// transformed is the flag ItemOverflow last gave.
	transformed bool
	// removed is set from removal until the view is inserted again.
	removed bool
	// treeOrder is set while ItemTreeOrder gave the children an order of the tree's own.
	treeOrder bool
}

// NewTree returns an empty tree under root, laying text out with text.
func NewTree(root *Scope, text driver.TextEngine) *Tree {
	root.rt.tree = nil
	t := newTree(root, text, 0)
	root.rt.tree = t
	if root.rt.platformMain {
		w := &Window{t: t, scope: root, kind: driver.SurfaceWindow, visible: NewSignal(root, true)}
		t.window, root.rt.main = w, w
		root.addCleanup(func() { w.closed = true })
	}
	return t
}

// resetMeasureCache clears the tree's text measurement, shared prepared, and
// shared final layout caches while preserving cumulative WorkCounts.
func (t *Tree) resetMeasureCache() {
	t.measures.Clear()
	t.measures.Batcher = t.textBatcher
}

// newTree returns an empty tree under root, numbered id, which becomes the graph's first unless one is.
func newTree(root *Scope, text driver.TextEngine, id uint32) *Tree {
	t := &Tree{root: root, rt: root.rt, id: id, text: text, nodes: []*node{nil}, measures: coretext.NewMeasureCache(), ratio: 1, pageEpoch: 1}
	unwrapped := unwrapPlatform(text)
	if tb, ok := unwrapped.(driver.TextBatcher); ok {
		t.textBatcher = tb
		t.measures.Batcher = tb
	}
	if tp, ok := unwrapped.(driver.TextPreparer); ok {
		t.textPreparer = tp
	}
	if it, ok := unwrapped.(driver.InputTextEngine); ok {
		t.inputText = it
	}
	if tc, ok := unwrapped.(driver.TextColorAtDraw); ok && tc.DrawsColorsFromText() {
		t.textColorAtDraw = true
	}
	t.anim.t = t
	if root.rt.onPaletteScope == nil {
		root.rt.onPaletteScope = func(o *Scope) {
			if tr := o.rt.tree; tr != nil && len(tr.textColors) > 0 {
				tr.markScopePalettes(o)
			}
			for _, tr := range o.rt.surfaces {
				if tr != nil && tr != o.rt.tree && len(tr.textColors) > 0 {
					tr.markScopePalettes(o)
				}
			}
		}
	}
	if root.rt.tree != nil {
		root.surf = t
	}
	t.view = t.newNode(driver.KindView, nil, root)
	t.view.base = t.internStyle(&Style{Direction: Column})
	t.view.style = t.view.base
	// The app-wide bindings (KeyOptions.AllSurfaces) come before what it shows binds.
	for _, g := range root.rt.globalKeys {
		g.bind(t, false)
	}
	root.addCleanup(func() {
		for _, g := range root.rt.globalKeys {
			delete(g.bindings, t)
		}
	})
	// Prepared texts belong to this tree even when its platform will receive no final commit, as when an embedded engine stops.
	root.addCleanup(func() {
		t.discard(t.view)
		t.measures.Clear()
	})
	if devtools.Available && root.rt.dev != nil {
		// An app the automation agent drives makes every view its steps reach, below a scroll view's fold too: the agent keeps a model of the views the platform received (nsgotest's Batch), which a culled row has none of. NSH's test agent turns content culling off for the same reason (nsh-testing agent.rs, engine_started).
		if devtools.Automation != nil {
			t.SetViewPacing(false)
		}
		// An app that opens windows has a first tree of its own that shows no view (RootOptions.Windows): DevTools pages leave it out, while the automation's agent follows it for the app's alerts and main menu.
		t.devSurface = &devSurface{t}
		devtools.Register(t.devSurface, t.listed())
		root.addCleanup(func() { devtools.Unregister(t.devSurface) })
	}
	if root.rt.windows != nil || root.rt.platformMain {
		// The platform says which of the app's windows has the keyboard.
		t.SetWindowFocused(false)
	}
	return t
}

// listed reports whether t shows a view of its own, as DevTools list surfaces: every tree except the hidden app tree of an app that opens windows. A platform main shows the main view in its own window, so the first tree is listed too.
func (t *Tree) listed() bool { return t.rt.windows == nil || t.rt.platformMain || t.id != 0 }

// Mount builds what app returns as the root view's content.
func (t *Tree) Mount(app func(cx *Scope) Node) {
	if t.id == 0 {
		t.rt.rootView = app
		if w := t.window; w != nil {
			app = w.platformRoot(app)
		}
	}
	t.within(t.root, func() {
		t.mountDevOverlay()
		t.mount(t.root, t.view, Func(app))
	})
}

// Empty reports whether nothing is mounted: neither an element nor a region that may show one later.
func (t *Tree) Empty() bool { return len(t.view.children) == 0 }

func (t *Tree) mountDevOverlay() {
	if !devtools.Available || t.overlayMounted {
		return
	}
	overlayFn := devtools.MountOverlay
	panelFn := devtools.MountPanel
	if (overlayFn == nil && panelFn == nil) || t.root.rt.post == nil || !t.listed() || t.highlights != nil {
		return
	}
	t.overlayMounted = true
	if t.devSurface == nil {
		t.devSurface = &devSurface{t}
	}
	var (
		raw      any
		mounted  func()
		cleanups []func()
	)
	if overlayFn != nil {
		var cleanup func()
		raw, mounted, cleanup = overlayFn(t.devSurface)
		if cleanup != nil {
			cleanups = append(cleanups, cleanup)
		}
	}
	if panelFn != nil {
		var cleanup func()
		raw, cleanup = panelFn(t.devSurface, raw)
		if cleanup != nil {
			cleanups = append(cleanups, cleanup)
		}
	}
	if raw != nil {
		if n, ok := raw.(Node); ok {
			t.mount(t.root, t.view, n)
		}
		if mounted != nil {
			mounted()
		}
	}
	for _, cleanup := range cleanups {
		t.root.addCleanup(cleanup)
	}
}

// Resize sets the surface size the root fills and the fold geometry measured at it (Env.Geometry), in one batch, so what reads either sees both new. A geometry without regions is divided at size; the zero Geometry is a surface without a fold. A new geometry at the same size still applies.
func (t *Tree) Resize(size Size, g Geometry) {
	if t.fit != (Size{}) {
		// The content decides the size: what the platform reports only says whether it still has to hear it.
		if size != t.reportedSize {
			t.reportedSize = size
			t.markLayout(t.view)
			t.changed = true
		}
		return
	}
	if len(g.Regions) == 0 {
		g = divide(size, g)
	}
	if size != t.size {
		t.size, t.resized = size, true
		t.markLayout(t.view)
		t.changed = true
	}
	e := t.root.Env()
	t.root.Batch(func() {
		e.window.Set(size)
		if !e.geometry.GetUntracked().Equal(g) {
			e.geometry.Set(g.Clone())
		}
	})
}

// divide returns g's obstructions divided at size, with its hinge's state.
func divide(size Size, g Geometry) Geometry {
	d := driver.Divide(size, g.Obstructions)
	d.State, d.Angle, d.HasAngle = g.State, g.Angle, g.HasAngle
	return d
}

// fitContent has the surface take its content's size, up to largest, from the next commit on.
func (t *Tree) fitContent(largest Size) {
	t.fit, t.reportedSize = largest, t.size
	t.markLayout(t.view)
	t.changed = true
}

// fitted lays a surface that takes its content's size out at that size, up to t.fit, and sends its platform the size when it changed.
func (t *Tree) fitted() {
	t.layoutRoot(t.view, t.fit, false)
	l := t.view.roundedLayout().Size
	size := Size{Width: min(max(Points(l.Width), 1), t.fit.Width), Height: min(max(Points(l.Height), 1), t.fit.Height)}
	if size.Width != Points(l.Width) || size.Height != Points(l.Height) {
		// Too large, or empty: the content fills the size it gets.
		t.layoutRoot(t.view, size, true)
	}
	if size != t.size {
		t.size, t.refit = size, true
	}
	if size != t.reportedSize {
		t.reportedSize = size
		frame := WindowFrame{Width: size.Width, Height: size.Height}
		// A commit that lays out again, as its lists fill, sends only the last size: the platform would end at an earlier one.
		if i := slices.IndexFunc(t.commands, func(it driver.MountItem) bool {
			return it.Kind == driver.ItemWindow && it.Window().Action == driver.WindowFitSize
		}); i >= 0 {
			t.commands[i].Window().Frame = frame
			return
		}
		// Ahead of what the commit shows it with.
		t.commands = slices.Insert(t.commands, 0, driver.MountItem{Kind: driver.ItemWindow,
			Payload: &driver.WindowCommand{Action: driver.WindowFitSize, Frame: frame}})
	}
}

// reportFit has the environment hear the size the content gave the surface, once its commit round is done.
func (t *Tree) reportFit() {
	if !t.refit {
		return
	}
	t.refit = false
	e := t.root.Env()
	g := divide(t.size, e.geometry.GetUntracked())
	t.root.Batch(func() {
		e.window.Set(t.size)
		if !e.geometry.GetUntracked().Equal(g) {
			e.geometry.Set(g)
		}
	})
}

// SetEnvironment records what the platform reports about where the app runs.
func (t *Tree) SetEnvironment(env Environment) {
	if t.window != nil && t.window.edgeDocked {
		env.CanPlaceWindows = false
	}
	previous := t.reported
	e := t.root.Env()
	if keep := e.probed & env.Lazy; keep != 0 {
		env.MergeLazy(keep, previous)
		env.Lazy &^= keep
	}
	t.reported = env
	if env.KeyboardCues != previous.KeyboardCues {
		t.keyboardCuesChanged()
	}
	if env.Locale != previous.Locale || t.reportedLocale.Load() == nil {
		loc := env.Locale
		t.reportedLocale.Store(&loc)
	}
	if t.hapticActive && (env.Lifecycle == LifecycleBackground || (env.Lazy&driver.EnvLazyMedia == 0 && !env.HapticPatterns)) {
		t.setHapticPattern(nil)
	}
	t.updateAppAddress(previous, env)
	if env.TreeOrder && !previous.TreeOrder && t.hasStacked {
		// The platform takes the tree's order now: tell it where a ZIndex stacks children in another. The lists whose cells took other rows are told of by the next commit (syncRowOrders).
		for _, n := range t.nodes {
			if n != nil && !n.deleted && n.created && len(n.sent.children) > 1 {
				t.reorder(n)
			}
		}
	}
	safe, kb, headers := e.safe.GetUntracked(), e.keyboard.GetUntracked(), e.headers
	// In one batch, so what reads the environment sees all of it new.
	rt := t.rt
	rt.check()
	var notifyOtherAudio, otherAudioVal, notifyAllowed bool
	rt.batch++
	e.set(t.reported)
	if t == rt.tree {
		e.network.setEnvironment(t.reported.Network)
		e.removableStorage.setEnvironment(t.reported.RemovableStorage)
		if st := rt.audio; st != nil {
			if !t.reported.AudioRequiresGesture {
				if !st.allowed.GetUntracked() {
					st.allowed.Set(true)
					notifyAllowed = true
				} else if len(st.allowedHandlers) > 0 {
					notifyAllowed = true
				}
			} else if !previous.AudioRequiresGesture && t.reported.AudioRequiresGesture {
				st.allowed.Set(false)
			}
			if t.reported.OtherAudioPlaying != previous.OtherAudioPlaying && st.otherAudio.GetUntracked() != t.reported.OtherAudioPlaying {
				otherAudioVal = t.reported.OtherAudioPlaying
				st.otherAudio.Set(otherAudioVal)
				notifyOtherAudio = true
			}
		}
	}
	rt.batch--
	if rt.batch == 0 && !rt.flushing {
		rt.flush()
	}
	if st := rt.audio; st != nil {
		if notifyAllowed {
			st.notifyAllowed()
		}
		if notifyOtherAudio {
			st.notifyOtherAudio(otherAudioVal)
		}
	}
	// Modals and system headers are placed by the safe area.
	if e.safe.GetUntracked() != safe || e.headers != headers {
		t.markLayout(t.view)
	} else if e.keyboard.GetUntracked() != kb && t.overlayOps != nil {
		// The room beside a stationary anchor can change without moving any view.
		t.overlayOps.followAnchoredOverlays(t)
	}
	// Resolving and emitting read parts of the environment directly, such as an image's scale; views that held back pixels send their latest version once the surface shows.
	if environmentNeedsFullRound(previous, env) || t.pixelsHeld && env.Lifecycle != LifecycleBackground {
		t.pixelsHeld = false
		t.markAll()
	}
	t.recordDevWindowState(env)
}

// SetWindowFocused records whether the tree's window is the one that takes the keyboard, on a platform that tells the app's windows apart. On others it is the app's being active (SetEnvironment).
func (t *Tree) SetWindowFocused(on bool) {
	e := t.root.Env()
	e.focusReported = true
	e.windowFocused.Set(on)
}

// environmentNeedsFullRound reports whether env changes from previous in a field that resolving or emitting the tree reads directly. The fields below reach only what reads their Env signals (#178).
func environmentNeedsFullRound(previous, env Environment) bool {
	previous.WindowFrame = env.WindowFrame
	previous.Maximized = env.Maximized
	previous.NativeWindow = env.NativeWindow
	previous.PortalParent = env.PortalParent
	previous.Lifecycle = env.Lifecycle
	previous.TitleBar = env.TitleBar
	previous.ThermalState = env.ThermalState
	previous.LowPowerMode = env.LowPowerMode
	previous.Battery = env.Battery
	previous.HardwareKeyboard = env.HardwareKeyboard
	previous.Network = env.Network
	previous.HapticPatterns = env.HapticPatterns
	previous.NowPlaying = env.NowPlaying
	previous.Camera = env.Camera
	previous.ScanCode = env.ScanCode
	previous.CameraPreview = env.CameraPreview
	previous.Cameras = env.Cameras
	previous.GPU = env.GPU
	previous.CanvasShaders = env.CanvasShaders
	previous.Audio = env.Audio
	previous.AudioSchedule = env.AudioSchedule
	previous.AudioPlaybackControls = env.AudioPlaybackControls
	previous.AudioRequiresGesture = env.AudioRequiresGesture
	previous.OtherAudioPlaying = env.OtherAudioPlaying
	previous.Speech = env.Speech
	previous.Speak = env.Speak
	previous.Purchases = env.Purchases
	previous.AgeRange = env.AgeRange
	previous.CanRequestReview = env.CanRequestReview
	previous.CanUseGameServices = env.CanUseGameServices
	previous.CloudStorage = env.CloudStorage
	previous.ScheduledNotifications = env.ScheduledNotifications
	previous.NotificationActions = env.NotificationActions
	previous.NotificationReply = env.NotificationReply
	previous.NotificationSound = env.NotificationSound
	previous.NotificationIcon = env.NotificationIcon
	previous.NotificationImage = env.NotificationImage
	previous.CanQuickLook = env.CanQuickLook
	previous.ScreenColor = env.ScreenColor
	previous.KeyboardCues = env.KeyboardCues
	previous.DoubleClickInterval = env.DoubleClickInterval
	previous.DiscoverServices = env.DiscoverServices
	previous.DeviceName = env.DeviceName
	previous.DeviceModel = env.DeviceModel
	previous.HardwareConcurrency = env.HardwareConcurrency
	previous.DeviceMemoryGB = env.DeviceMemoryGB
	previous.CanFullScreen = env.CanFullScreen
	previous.FrontmostApp = env.FrontmostApp
	previous.Lazy = env.Lazy
	previous.PageURL, previous.PageBaseURL = env.PageURL, env.PageBaseURL
	previous.Displays = env.Displays
	previous.DisplayID = env.DisplayID
	return !previous.Equal(env)
}

// Size returns the surface size.
func (t *Tree) Size() Size { return t.size }

// Language returns the language the app shows (Env.Language): of its catalogs' languages, the one that suits the locale best, "" for an app without catalogs.
func (t *Tree) Language() string { return t.root.Env().Language() }

// Changed reports whether a Commit would produce items.
func (t *Tree) Changed() bool { return t.changed }

// within runs fn with o owning what it creates, untracked, in a batch.
func (t *Tree) within(o *Scope, fn func()) { t.rt.run(o, fn) }

func (t *Tree) newNode(kind driver.ViewKind, parent *node, owner *Scope) *node {
	n := &node{
		kind:          kind,
		parent:        parent,
		owner:         owner,
		base:          &zeroStyle,
		style:         &zeroStyle,
		props:         &zeroViewProps,
		h:             &noHandlers,
		nodeExtra:     &zeroExtra,
		sent:          sent{viewStyle: &defaultViewStyle, props: &zeroViewProps},
		layoutDirty:   true,
		childrenDirty: true,
		rtl:           t.rtl,
	}
	t.pointersMoved = t.pointerStyled
	if kind != 0 {
		t.nodesCreated++
		if k := len(t.free); k > 0 {
			n.id = t.free[k-1]
			t.free = t.free[:k-1]
			t.nodes[n.id] = n
			if int(n.id) < len(t.pageOrigins) {
				t.pageOrigins[n.id].epoch = 0
			}
		} else {
			n.id = NodeID(len(t.nodes))
			t.nodes = append(t.nodes, n)
		}
	}
	if parent != nil {
		addChild(parent, n)
		t.childrenChanged(parent)
	}
	t.markResolve(n)
	if kind != 0 && owner != nil && owner.rt.subtreeAppearance {
		owner.renderEffect(func() {
			if a := subtreeAppearance(owner); a != n.appearance {
				n.ownExtra().appearance = a
				t.mark(n)
			}
		})
	}
	t.invalidateBackPlacesFor(n)
	return n
}

func (t *Tree) newRegion(parent *node, owner *Scope) *node {
	n := t.newNode(0, parent, owner)
	if t.regions == nil {
		t.regions = map[*node]struct{}{}
	}
	t.regions[n] = struct{}{}
	return n
}

// nativeParent is the view n's native view goes into.
func (n *node) nativeParent() *node {
	if n.hoist != nil {
		return n.hoist.host
	}
	p := n.parent
	for p != nil && p.kind == 0 {
		p = p.parent
	}
	return p
}

func (n *node) invalidateFlat() {
	if n.flags&flagFlatOwned == 0 {
		n.flat = nil
	}
	n.flags |= flagFlatDirty
}

func (n *node) inFlow() bool {
	return !n.headerView && !n.inputBar &&
		(n.nodeExtra == &zeroExtra || (n.hoist == nil && n.attach == nil && n.accessory == nil && n.pip == nil))
}

func (t *Tree) childrenChanged(n *node) {
	t.invalidatePageOrigins()
	for n != nil && n.kind == 0 {
		n = n.parent
	}
	if n == nil {
		return
	}
	t.noteTooltipChange(n)
	n.invalidateFlat()
	if n.flags&flagChildrenQueued != 0 && n.childrenDirty && n.layoutDirty && len(t.relationSources) == 0 &&
		(!t.peerStyled || n.flags&flagPeerQueued != 0) && n.flags&flagClassKidsQueued != 0 {
		return
	}
	n.flags |= flagChildrenQueued
	t.queuePeerParent(n)
	t.queueRelations(n)
	if len(t.relationSources) > 0 {
		t.queueRelationRoot(n)
	}
	t.reorder(n)
	t.markLayout(n)
	t.queueClassKids(n)
}

// reorder records that n's native children may have changed or moved.
func (t *Tree) reorder(n *node) {
	n.childrenDirty = true
	t.mark(n)
	t.markGroups(n)
}

// markGroups marks the groups n is in that read their texts for a label, and the texts it is an attachment of, which read its label (sentProps): what n shows of its own may have changed.
func (t *Tree) markGroups(n *node) {
	if !t.hasGroups && !t.hasAttachments {
		return
	}
	for p := n.parent; p != nil; p = p.parent {
		// A text reads its attachments' labels where it has hidden spans.
		if p.props.Accessible == AccessibleYes && p.props.Label == "" && p.text == nil || p.text != nil && p.text.attachments > 0 {
			t.mark(p)
		}
	}
}

// mark records that n's parts may differ from what was sent, so the next
// commit compares them. A region marks the view it lays out in.
func (t *Tree) mark(n *node) {
	t.changed = true
	t.fastTextsOverflow = true
	t.noteTooltipChange(n)
	for n != nil && n.kind == 0 {
		n = n.parent
	}
	if n == nil {
		return
	}
	n.dirty = true
	n.flags |= flagPartsDirty
	for p := n.nativeParent(); p != nil && !p.dirtyKids; p = p.nativeParent() {
		p.dirtyKids = true
	}
}

// markContent marks n dirty for content-only updates (such as text content)
// without marking its style, props or event mask dirty.
func (t *Tree) markContent(n *node) {
	t.changed = true
	t.noteTooltipChange(n)
	for n != nil && n.kind == 0 {
		n = n.parent
	}
	if n == nil {
		return
	}
	n.dirty = true
	for p := n.nativeParent(); p != nil && !p.dirtyKids; p = p.nativeParent() {
		p.dirtyKids = true
	}
}

// setFrame sets n's frame, marking n when it moved or resized, and
// reports whether it did. An already-created view whose size did not change
// keeps flagPartsDirty clear so emit skips recomputing its ViewStyle, props
// and event mask.
func (t *Tree) setFrame(n *node, f Bounds) bool {
	if f == n.frame {
		return false
	}
	resized := f.Size != n.frame.Size
	n.frame = f
	t.invalidatePageOrigins()
	t.framesMoved = true
	if resized || !n.created {
		t.mark(n)
	} else {
		t.fastTextsOverflow = true
		t.markContent(n)
	}
	return true
}

// markResolve records that n's styles or content changed, so the next
// commit resolves it and sends what changed.
func (t *Tree) markResolve(n *node) {
	t.mark(n)
	t.markGroups(n)
	n.unresolved = true
	for p := n.parent; p != nil && !p.resolveKids; p = p.parent {
		p.resolveKids = true
	}
}

// markTextResolve records that text node n's content changed without
// changing its style, props or events.
func (t *Tree) markTextResolve(n *node) {
	t.markContent(n)
	t.markGroups(n)
	n.unresolved = true
	for p := n.parent; p != nil && !p.resolveKids; p = p.parent {
		p.resolveKids = true
	}
	if !t.fastTextsOverflow && n.created && !n.deleted && !n.hasFlag(flagPartsDirty) &&
		n.text != nil && n.text.attachments == 0 && len(n.text.spans) == 0 &&
		n.nodeExtra == &zeroExtra && n.style.Animated == nil &&
		n.passed != nil && n.parent != nil && n.parent.kind != 0 && n.parent.passed != nil {
		if !n.hasFlag(flagFastText) {
			if len(t.fastTexts) < 64 {
				n.flags |= flagFastText
				t.fastTexts = append(t.fastTexts, n)
			} else {
				t.fastTextsOverflow = true
			}
		}
	} else {
		t.fastTextsOverflow = true
	}
}

// carry marks the chains above n again after n moved to another parent,
// for the marks inside it.
func (t *Tree) carry(n *node) {
	if n.unresolved || n.resolveKids {
		for p := n.parent; p != nil && !p.resolveKids; p = p.parent {
			p.resolveKids = true
		}
	}
	if n.dirty || n.dirtyKids {
		for p := n.nativeParent(); p != nil && !p.dirtyKids; p = p.nativeParent() {
			p.dirtyKids = true
		}
	}
	if n.hasFlag(flagHasTooltip) {
		t.markTooltipAncestors(n.parent)
		t.tooltipsDirty = true
	} else {
		t.noteTooltipChange(n)
	}
}

// markAll has the next commit resolve and compare every node, as after a
// change of the environment they all read.
func (t *Tree) markAll() {
	t.full = true
	t.changed = true
}

// touch records that n's parts changed without a layout change.
func (t *Tree) touch(n *node) {
	t.mark(n)
	t.markGroups(n)
}

// relayout records that n's parts changed its layout.
func (t *Tree) relayout(n *node) {
	t.markLayout(n)
	t.markResolve(n)
}

// clear discards a region's children.
func (t *Tree) clear(region *node) {
	for _, c := range region.children {
		t.discard(c)
	}
	clear(region.children)
	region.children = region.children[:0]
	t.childrenChanged(region)
}

// discard deletes n's subtree. Its owner disposes the bindings.
func (t *Tree) discard(n *node) {
	if n.deleted {
		return
	}
	if (t.focus != nil || t.focusStart.parent != nil) && (n.parent == nil || !n.parent.deleted) {
		t.leaves(n)
	}
	t.invalidatePageOrigins()
	t.invalidateBackPlacesFor(n)
	if n.hasFlag(flagElement) {
		// An element only leaves; its owner releases it.
		n.parent = nil
		return
	}
	if t.holdLeavingScreen(n) {
		return
	}
	if n.screen != nil && n.screen.discarded {
		n.screen.discarded = false
		t.discardedScreens--
	}
	n.deleted = true
	if d := t.drag; d != nil {
		delete(d.checked, n)
		if d.source == n {
			t.finishViewDrag(false)
		} else if d.target == n {
			d.target = nil
		}
	}
	if n.tip != nil {
		t.queueDirtyTooltip(n)
	} else if n.tooltipDescription != "" || n.hasFlag(flagHasTooltip) {
		t.tooltipsDirty = true
	} else {
		t.noteTooltipChange(n)
	}
	t.setPaletteSub(n, nil, false, false)
	if n.kind == 0 {
		delete(t.regions, n)
	}
	if n.kind == driver.KindModal {
		// What it covered comes back to the keymap (keyActive).
		t.keysChanged = true
	}
	if n.states&stateFocusWithin != 0 || t.focus == n {
		t.focusMoved = true
	}
	if n.place != nil {
		// What it shows is the holder's, which keeps it.
		n.place.unplace(n)
	}
	delete(t.sticky, n)
	delete(t.navTops, n)
	if m := t.pageMotions[n]; m != nil {
		t.endPageMotion(n, m, false)
	}
	if t.backPage == n {
		t.backPage = nil
	}
	delete(t.suspended, n)
	delete(t.devScrolls, n)
	delete(t.classParents, n)
	delete(t.peerParents, n)
	delete(t.containerReaders, n)
	delete(t.containers, n)
	delete(t.relationRoots, n)
	t.clearNodeFontDeps(n)
	if _, ok := t.relationSources[n]; ok {
		delete(t.relationSources, n)
		t.relationScopes = nil
	}
	if t.focusVisibleOn == n {
		t.focusVisibleOn = nil
	}
	if t.focusHint == n {
		t.focusHint = nil
	}
	if t.focusNoReveal == n {
		t.focusNoReveal = nil
	}
	if t.focusAsked == n {
		t.focusAsked = nil
	}
	if t.modalFocus == n {
		t.modalFocus = nil
	}
	if t.peeking == n {
		t.peeking = nil
	}
	t.discardTouch(n)
	if n.part.Focused {
		t.forgetFocusPart(n)
	}
	if n.ref != nil && n.ref.n == n {
		n.ref.n = nil
	}
	if n.hoist != nil {
		h := n.hoist.host
		// Its host lets go of it, else the root view keeps the whole subtree. A new slice, as a loop over the host's may be what removes it.
		if i := slices.Index(h.hosted, n); i >= 0 {
			h.ownExtra().hosted = slices.Concat(h.hosted[:i:i], h.hosted[i+1:])
		}
		t.reorder(h)
		t.markLayout(h)
	}
	if n.accessory != nil {
		t.markAll() // the inputs naming it
	}
	if n.kind != 0 && !n.hasFlag(flagHandedOn) {
		if devtools.Available && t.highlights != nil && n.created && !t.highlights.owns(n) {
			t.appDeleted = true
		}
		t.deleted = append(t.deleted, n.id)
		if n.created && n.match != "" {
			t.matchGone = append(t.matchGone, matchGone{n, matchRoot(n)})
		}
	}
	if n.text != nil {
		n.text.release()
	}
	if n.web != nil {
		t.endEvals(n, ErrWebViewClosed)
		t.endFinds(n, ErrWebViewClosed)
	}
	if n.input != nil {
		n.input.measured.release()
		n.input.sized.release()
		if s := n.input.suggest; s != nil {
			s.unbind(n)
		}
	}
	for _, c := range n.children {
		t.discard(c)
	}
	if n.kind == 0 || n.hasFlag(flagHandedOn) {
		n.releaseMemory()
	}
	t.changed = true
}

// releaseMemory breaks child/payload links on a discarded node so any stray
// handle (such as an event closure or Ref) cannot retain an entire subtree.
func (n *node) releaseMemory() {
	clear(n.children)
	n.children = nil
	if n.flags&flagFlatOwned != 0 {
		clear(n.flat)
	}
	n.flat = nil
	n.flags &^= flagFlatOwned | flagFlatDirty | flagChildrenQueued | flagPeerQueued | flagClassKidsQueued | flagPaletteSub
	clear(n.sent.children)
	n.sent.children = nil
	n.parent = nil
	n.owner = nil
	n.dyn = nil
	n.lstyle = nil
	n.lstate = nil
	n.cls = nil
	n.passed = nil
	n.ink = nil
	n.h = &noHandlers
	n.text = nil
	if n.nodeExtra != &zeroExtra {
		if n.canvas != nil {
			n.canvas.drawing = nil
			n.canvas.effect = nil
		}
		n.nodeExtra = &zeroExtra
	}
}

// setChildren replaces a region's children with nodes already in it.
func (t *Tree) setChildren(region *node, children []*node) {
	old := region.children
	if slices.Equal(old, children) {
		return // nothing to lay out or send again
	}
	region.children = append(region.children[:0], children...)
	if len(children) < len(old) {
		clear(old[len(children):]) // still in the array, which would keep the views dropped
	}
	t.childrenChanged(region)
}

func (t *Tree) node(id NodeID) *node {
	if int(id) <= 0 || int(id) >= len(t.nodes) {
		return nil
	}
	if n := t.nodes[id]; n != nil && !n.deleted {
		return n
	}
	return nil
}

// Building elements.

// mount appends what el builds under cx to parent's children.
func (t *Tree) mount(cx *Scope, parent *node, el Node) {
	if end := cx.BeginWork(); end != nil {
		defer end()
	}
	t.checkTwins(el)
	switch el := el.(type) {
	case nil:
	case ptrMounter:
		el.mountPtr(t, cx, parent)
	case mounter:
		el.mountIn(t, cx, parent)
	case Group:
		for _, c := range el {
			t.mount(cx, parent, c)
		}
	case Dynamic:
		t.mountDynamic(cx, parent, el)
	case Show:
		t.mountShow(cx, parent, el)
	case Catch:
		t.mountCatch(cx, parent, el)
	case *Element:
		if el.t == t {
			t.place(el.n, parent, nil)
		}
	case regionMounter:
		el.mount(t, t.newRegion(parent, cx), cx)
	default:
		child := cx.Child()
		if devtools.Available && t.rt.dev != nil {
			t.rt.dev.component(child, el)
		}
		t.within(child, func() { t.mount(child, parent, el.Render(child)) })
	}
}

// ptrMounter is implemented by pointer element types (*View, *Text, *Icon) so
// pointer nodes mount directly without copying the struct.
type ptrMounter interface {
	mountPtr(t *Tree, cx *Scope, parent *node)
}

// mounter is an element the tree mounts: each element's own method,
// rather than a case here, links its mounting only into apps that make
// one.
type mounter interface {
	mountIn(t *Tree, cx *Scope, parent *node)
}

type regionMounter interface {
	mount(t *Tree, region *node, owner *Scope)
}

// bindStyle sets n's style, binding StyleFunc when there is one.
func (t *Tree) bindStyle(cx *Scope, n *node, base Style, fn func() Style) {
	t.bindStylePtr(cx, n, &base, fn)
}

func (t *Tree) bindStylePtr(cx *Scope, n *node, base *Style, fn func() Style) {
	n.setBase(t, base)
	if fn == nil {
		t.restyle(n)
		t.syncPosition(n)
		if safe, _, keyboard := n.base.envUses(); safe || keyboard {
			cx.renderEffect(func() {
				t.readEnv(cx, n, n.base)
				if t.restyle(n) {
					t.markLayout(n)
				}
			})
		}
		return
	}
	ran := false
	cx.renderEffect(func() {
		firstRun := !ran
		ran = true
		t.sscratch = fn()
		if n.dyn == nil && isZeroStyle(&t.sscratch) {
			if !firstRun && n.created && !n.deleted && n.env == nil {
				return
			}
			t.readEnv(cx, n, n.base)
			changed := t.restyle(n)
			t.syncPosition(n)
			if changed {
				t.markLayout(n)
			}
			return
		}
		if n.dyn != nil && n.created && !n.deleted {
			if sameStyle(&t.sscratch, n.dyn) {
				if n.env == nil {
					return
				}
			} else if n.text != nil && n.passed != nil && len(n.children) == 0 &&
				n.text.attachments == 0 && len(n.text.spans) == 0 &&
				n.cls == nil && n.env == nil && !n.hasFlag(flagPartsDirty) &&
				n.h.transitionEnd == nil && n.style.Transition.Duration == 0 &&
				n.style.Animated == nil && n.style.GroupStyle == nil &&
				n.base.GroupStyle == nil && n.dyn.GroupStyle == nil &&
				!n.base.hasStateStyles() && !n.dyn.hasStateStyles() &&
				!n.style.hasDeferredColorFields() && !t.sscratch.hasDeferredColorFields() &&
				!n.style.hasDeferredEffects() &&
				!n.passed.SelectionColor.IsDeferred() &&
				!n.passed.TextDecorationColor.IsDeferred() &&
				!n.passed.TextShadowColor.IsDeferred() &&
				!n.passed.PlaceholderColor.IsDeferred() &&
				n.style.Color != 0 && t.sscratch.Color != 0 {
				savedColor := t.sscratch.Color
				t.sscratch.Color = n.dyn.Color
				onlyColor := sameStyle(&t.sscratch, n.dyn)
				t.sscratch.Color = savedColor
				if onlyColor {
					n.dyn.Color = savedColor
					if !n.hasFlag(flagStyleOwned) {
						s := new(Style)
						*s = *n.style
						n.style = s
						n.flags |= flagStyleOwned
					}
					n.style.Color = savedColor
					// Other nodes can share the interned fields.
					fields := *n.passed
					fields.Color = savedColor
					fields.paletteColor = false
					n.passed = t.rt.internTextFields(fields)
					n.text.stale = true
					t.markTextResolve(n)
					return
				}
			}
		}
		if n.dyn == nil {
			n.dyn = new(Style)
		}
		t.sscratch.CursorImage = cloneCursorHeaders(t.sscratch.CursorImage)
		*n.dyn = t.sscratch
		t.readEnv(cx, n, n.base, n.dyn)
		changed := t.restyle(n)
		t.syncPosition(n)
		if changed {
			t.markLayout(n)
		}
	})
	if !ran {
		t.restyle(n)
		t.syncPosition(n)
	}
}

// hasNoActiveStates reports whether n (and its nearest matching group ancestor,
// when gs != nil) currently has no active interaction, accessibility, part, or
// data states, allowing restyle to skip copying Style and running withStates.
func (t *Tree) hasNoActiveStates(n *node, gs *GroupStyle) bool {
	if t.shownInteraction(n) != 0 {
		return false
	}
	p := n.props
	if p.Checked || p.Indeterminate || p.Selected || p.Disabled || p.Invalid || p.Busy || p.Expanded || p.Pressed {
		return false
	}
	if n.part.Checked || n.part.Indeterminate || n.part.Selected || n.part.Disabled || n.part.Invalid || len(n.part.Data) > 0 {
		return false
	}
	if n.nodeExtra != &zeroExtra {
		if n.input != nil && n.input.config.Disabled {
			return false
		}
		if n.native != nil {
			return false
		}
		if l := n.labels; l != nil && (l.disabled || l.invalid) {
			return false
		}
	}
	if gs != nil {
		for a := n.parent; a != nil; a = a.parent {
			if g := a.style.Group; g != "" && (gs.Name == "" || g == gs.Name) {
				return t.hasNoActiveStates(a, nil)
			}
		}
	}
	return true
}

// restyle merges n's style from its parts and states, which the next
// commit resolves and sends, and reports whether what layout reads of it
// changed: a color does not.
func (t *Tree) restyle(n *node) bool {
	t.queuePeerSiblings(n)
	t.markResolve(n)
	if n.h.transitionEnd != nil && n.created && !n.restyled {
		n.restyled = true
		t.ending = append(t.ending, n)
	}
	// Fast path: static view sharing its interned base style directly, or a
	// classed view with no inline style sharing its resolved normal class style.
	if n.dyn == nil && !n.hasFlag(flagBaseOwned) && n.env == nil &&
		(n.screen == nil || !n.screen.hidden && !n.screen.under && !n.screen.leaving) && len(t.suspended) == 0 && !n.hasParentSpacing() {
		var shared *Style
		switch {
		case n.cls == nil:
			if !n.base.hasZeroSentinel() && (!n.base.hasStateStyles() || ((n.nativeParent() == nil || !n.nativeParent().showsExpanded) && t.hasNoActiveStates(n, n.base.GroupStyle))) {
				shared = n.base
			}
		case n.base == &zeroStyle && !n.cls.related && n.cls.important == &zeroStyle && !n.cls.normal.hasZeroSentinel() &&
			(!n.cls.normal.hasStateStyles() || ((n.nativeParent() == nil || !n.nativeParent().showsExpanded) && t.hasNoActiveStates(n, n.cls.normal.GroupStyle))):
			shared = n.cls.normal
		case !n.cls.related && t.rt != nil:
			shared = t.rt.styles.resolveClassMerge(n.base, n.cls.normal, n.cls.important)
		}
		if shared != nil {
			if f := n.nativeParent(); f != nil && f.showsExpanded {
				p := n.labelProps()
				t.showTrigger(n, &p)
			}
			z, sticky := n.stackRank()
			was := n.style
			lines, overflow, pointer, visibility, display := was.NumberOfLines, was.TextOverflow, was.PointerEvents, was.Visibility, was.Display
			n.style = shared
			n.flags &^= flagStyleOwned
			n.covered = false
			return t.finishRestyle(n, z, sticky, lines, overflow, pointer, visibility, display)
		}
	}
	p := n.labelProps()
	p.Checked = p.Checked || n.part.Checked
	p.Indeterminate = p.Indeterminate || n.part.Indeterminate
	p.Selected = p.Selected || n.part.Selected
	p.Disabled = p.Disabled || n.part.Disabled
	p.Invalid = p.Invalid || n.part.Invalid
	t.showTrigger(n, &p)
	var own Style
	if n.dyn == nil {
		own = *n.base
	} else if n.base == &zeroStyle {
		own = *n.dyn
	} else {
		own = n.base.Merge(*n.dyn)
	}
	if p.Disabled {
		// A disabled view's own state styles wait, but disabled's; its
		// classes' variants, which merge next, still apply (NSH's
		// state_style).
		disabled := own.Disabled
		var none Style
		own.states().copyFrom(none.states())
		own.Disabled = disabled
	}
	merged := own
	if n.cls != nil || n.hasParentSpacing() {
		merged = n.withClasses(own)
	}
	z, sticky := n.stackRank()
	was := n.style
	lines, overflow, pointer, visibility, display := was.NumberOfLines, was.TextOverflow, was.PointerEvents, was.Visibility, was.Display
	if !merged.hasStateStyles() {
		t.sscratch = merged
	} else {
		var g shownStates
		if gs := merged.GroupStyle; gs != nil {
			g = t.groupState(n, gs.Name)
		}
		t.sscratch = merged.withStates(statesOf(t.shownInteraction(n), &p, n.part.Data), g)
	}
	if n.cls != nil && n.cls.related && n.cls.important != &zeroStyle {
		t.sscratch = mergeStyles(t.sscratch, *n.cls.important)
	}
	if t.sscratch.hasZeroSentinel() {
		t.sscratch = t.sscratch.unzeroed()
	}
	if p.Disabled {
		// The platform still follows the states a disabled view's own
		// styles wait for, which the event mask reads.
		orig := *n.base
		if n.dyn != nil {
			orig = orig.Merge(*n.dyn)
		}
		full := n.withClasses(orig)
		t.sscratch.Hover, t.sscratch.Focus, t.sscratch.Active, t.sscratch.FocusWithin = full.Hover, full.Focus, full.Active, full.FocusWithin
		t.sscratch.FocusVisible = full.FocusVisible
	}
	n.applyEnvStyle(&t.sscratch)
	n.covered = n.screen != nil && n.screen.hidden && t.sscratch.Display != DisplayNone
	if n.covered {
		t.sscratch.Display = DisplayNone
	}
	if n.screen != nil && (n.screen.under || n.screen.leaving) {
		// A page a push covers or a pop takes away shows until the motion ends without input.
		t.sscratch.PointerEvents = PointerEventsNone
	}
	if len(t.suspended) > 0 && t.suspendedIn(n) {
		t.sscratch.Display = DisplayNone
		n.covered = false
	}
	switch {
	case n.hasFlag(flagStyleOwned):
		*n.style = t.sscratch
	case !n.hasFlag(flagBaseOwned) && sameStyle(&t.sscratch, n.base):
		n.style = n.base
	case (n.dyn == nil || !n.created) && !n.hasFlag(flagBaseOwned):
		n.style = t.internStyle(&t.sscratch)
	default:
		s := new(Style)
		*s = t.sscratch
		n.style = s
		n.flags |= flagStyleOwned
	}
	return t.finishRestyle(n, z, sticky, lines, overflow, pointer, visibility, display)
}

func (t *Tree) finishRestyle(n *node, z int, sticky bool, lines int, overflow EllipsizeMode, pointer PointerEvents, visibility Visibility, display Display) bool {
	if n.style.NumberOfLines != lines || n.style.TextOverflow != overflow {
		if n.text != nil {
			n.text.stale = true
		}
	}
	if n.style.PointerEvents != pointer {
		t.pointerStyled, t.pointersMoved = true, true
	}
	if n.style.Visibility != visibility {
		// Hiding a view leaves its frame where it is, but not among the boxes the layout audit draws.
		t.framesMoved = true
	}
	if z2, sticky2 := n.stackRank(); z2 != z || sticky2 != sticky {
		if z2 != 0 || sticky2 {
			t.hasStacked = true
		}
		if parent := n.nativeParent(); parent != nil {
			t.reorder(parent)
			delete(t.cull.cols, parent)
		}
	}
	if n.style.Display != display {
		t.backPlaces = nil
		if len(t.keys) > 0 || len(t.typings) > 0 {
			// The bindings and typing fields of what it hides leave the keymap, and come back as it shows (keyActive, typingField).
			t.keysChanged = true
		}
	}
	if (n.style.Display != display || n.style.Visibility != visibility) && n.hasFlag(flagHasTooltip) {
		t.tooltipsDirty = true
	}
	if n.style.Display != display && (n.style.Display == DisplayOverlay || display == DisplayOverlay) {
		for _, c := range n.flatChildren() {
			c.lstyle = nil
		}
	}
	// Roots are placed by style the layout leaves out of theirs.
	if n.lstyle != nil && !n.isRoot && n.hoist == nil {
		t.lscratch = n.layoutStyle()
		if t.lscratch.Equal(n.lstyle) {
			return false
		}
	}
	n.lstyle = nil
	// Its edges may change where its frame does not, as a padding does.
	t.framesMoved = true
	// A style transition moves the frame its own change gives n, as CSS
	// transitions a changed width; a parent's resize alone does not.
	if n.created && !n.transit && n.style.Transition.Properties&TransitionLayout != 0 && n.style.Transition.Duration > 0 {
		n.transit = true
		t.transits = append(t.transits, n)
	}
	return true
}

// groupState returns the states of n's nearest group named name, or of
// any group when name is empty.
func (t *Tree) groupState(n *node, name string) shownStates {
	for a := n.parent; a != nil; a = a.parent {
		if g := a.style.Group; g != "" && (name == "" || g == name) {
			return t.sharedStates(a)
		}
	}
	return shownStates{}
}

// sharedStates returns the states n shows the views that follow it as their group or peer: its props with its part's and its input's.
func (t *Tree) sharedStates(n *node) shownStates {
	p := n.labelProps()
	p.Checked = p.Checked || n.part.Checked
	p.Indeterminate = p.Indeterminate || n.part.Indeterminate
	p.Selected = p.Selected || n.part.Selected
	p.Disabled = p.Disabled || n.part.Disabled || n.input != nil && n.input.config.Disabled
	p.Invalid = p.Invalid || n.part.Invalid
	return statesOf(t.shownInteraction(n), &p, n.part.Data)
}

// restyleExpanded restyles n, and the view that shows its expanded state,
// as it changed.
func (t *Tree) restyleExpanded(n *node) {
	nodes := []*node{n}
	if n.showsExpanded {
		nodes = append(nodes, n.flatChildren()...)
	}
	for _, k := range nodes {
		if t.restyle(k) {
			t.markLayout(k)
		}
		t.restyleGroup(k)
	}
}

// showTrigger gives n the expanded state of a trigger around it that
// shows it (View.ShowsExpanded), for its styles and the platform's prop.
// The trigger stays the control screen readers hear.
func (t *Tree) showTrigger(n *node, p *driver.ViewProps) {
	f := n.nativeParent()
	if f == nil || !f.showsExpanded {
		return
	}
	if !n.props.Expandable || n.props.Expanded != f.props.Expanded {
		np := n.ownProps()
		np.Expandable, np.Expanded = true, f.props.Expanded
		t.touch(n)
	}
	p.Expandable, p.Expanded = true, f.props.Expanded
}

// setState records an interaction state and restyles n if a state style
// depends on it, and the nodes inside it that follow it as their group.
func (t *Tree) setState(n *node, state uint8, on bool) {
	was := n.states
	if on {
		n.states |= state
	} else {
		n.states &^= state
	}
	if n.states == was {
		return
	}
	if n.style.Hover != nil || n.style.Focus != nil || n.style.FocusVisible != nil || n.style.Active != nil ||
		n.style.FocusWithin != nil {
		if t.restyle(n) {
			t.markLayout(n)
		}
	}
	t.restyleGroup(n)
}

// focusReported records what the platform says of the keyboard focus. A
// view taking it is the focus, in whatever order a move is reported: the
// blur of another view changes nothing, and the root taking it is none;
// an overlay, a root of its own, is a view that takes it.
func (t *Tree) focusReported(n *node, focused bool) {
	switch {
	case focused && n.isRoot && (n.hoist == nil || n.hoist.overlay == nil):
		n = nil
	case !focused && t.focus != n:
		return
	case !focused:
		n = nil
	}
	if n != nil {
		t.focusVisible = t.focusShows(n)
	}
	if t.focus != n {
		gone := t.focus
		noReveal := n != nil && t.focusNoReveal == n
		if n != nil {
			t.focusNoReveal = nil
		}
		t.focusByKeyboard = n != nil && t.keyboardMovesFocus()
		if t.focusByKeyboard && !noReveal {
			// A stop the keyboard reaches scrolls into view.
			t.reveals = append(t.reveals, reveal{n: n, opts: RevealOptions{Vertical: ScrollAlignNearest, Horizontal: ScrollAlignNearest}})
		}
		if n != nil {
			if n == t.modalFocus {
				// What a dialog focuses as it opens shows no tooltip, which would cover the dialog and take the first Escape.
				t.focusByKeyboard = false
			}
			t.modalFocus = nil
			t.dropFocusStart()
		}
		t.focus, t.blurredHidden, t.focusMoved = n, nil, true
		t.changed = true
		// Confined bindings and those yielding to text-sensitive menu items follow the focus.
		if t.focusKeys() {
			t.keysChanged = true
		}
		if gone != nil && gone.deleted {
			// The focused view went in this pass, before a commit noticed: its blur runs now, before the OnFocus of the view the platform reports, as a move between two views that stay runs them.
			t.blurRemoved(gone, true)
		}
	} else {
		if n != nil && t.focusNoReveal == n {
			t.focusNoReveal = nil
		}
		if n != nil && (t.focusVisibleOn == n) != t.focusVisible {
			t.focusMoved, t.changed = true, true
		}
	}
}

// inputModality records what the user gave the surface input with last,
// as the platform reports it before the focus moves it causes. A key
// typed while the focus does not show makes it show, as browsers do; a
// pointer leaves a focus that shows as it is, as only a move of the focus
// decides again.
func (t *Tree) inputModality(m uint32) {
	t.modality, t.modalFocus = m, nil
	if m == driver.ModalityPointer {
		t.dropFocusStart()
	}
	if m == driver.ModalityKeyboard && t.focus != nil && !t.focusVisible {
		t.focusVisible = true
		t.focusMoved, t.changed = true, true
	}
}

// focusShows reports whether the focus coming to n shows (focus-visible:),
// as CSS's :focus-visible decides: an input that edits always shows it,
// as it takes typing; when the system's keyboard cues setting is on every
// focus shows it; otherwise any view shows it when the keyboard moved the
// focus. Before any input it shows, as a browser's autofocus, except where
// the system hides keyboard cues until a key (KeyboardCuesOff, Windows'
// UISF_HIDEFOCUS start).
func (t *Tree) focusShows(n *node) bool {
	edits := n.kind == driver.KindInput && n.input != nil && !n.input.config.Readonly && !n.input.config.Disabled
	return edits || t.reported.KeyboardCues == driver.KeyboardCuesOn || t.keyboardMovesFocus()
}

// keyboardMovesFocus reports whether the focus moving now is the
// keyboard's, by the surface's last input: keyboard input shows it, pointer
// input does not, and before any input it counts unless the system hides
// keyboard cues until a key (KeyboardCuesOff). focus-visible: (focusShows)
// and the tooltips the focus shows (updateFocusHint) follow it, the
// tooltips with no exception for an input that edits, so a click into a
// field leaves its tooltip to the pointer.
func (t *Tree) keyboardMovesFocus() bool {
	if t.modality == 0 {
		return t.reported.KeyboardCues != driver.KeyboardCuesOff
	}
	return t.modality == driver.ModalityKeyboard
}

// keyboardCuesChanged re-evaluates whether the currently focused view shows
// focus-visible: when Environment.KeyboardCues changes, without waiting for
// focus to move.
func (t *Tree) keyboardCuesChanged() {
	if t.focus == nil {
		return
	}
	shows := t.focusShows(t.focus)
	if shows != t.focusVisible {
		t.focusVisible = shows
		t.focusMoved = true
		t.changed = true
	}
}

// updateFocusHint shows the tooltip of the view the keyboard moved the
// focus onto or into, the nearest around the focus that has one, and
// hides the one it showed before, once the commit is out.
func (t *Tree) updateFocusHint() {
	var tip *node
	if t.focusByKeyboard {
		for n := t.focus; n != nil; n = n.parent {
			if n.tip != nil {
				tip = n
				break
			}
		}
	}
	old := t.focusHint
	if tip == old {
		return
	}
	t.focusHint = tip
	if old != nil && !old.deleted && old.tip != nil {
		t.after(old, func() { old.tip.focus(false) })
	}
	if tip != nil {
		t.after(tip, func() { tip.tip.focus(true) })
	}
}

// updateFocusVisible puts stateFocusVisible on the focus while it shows
// and takes it off the node that had it, and restyles the parts that show
// the focus when it starts or stops showing.
func (t *Tree) updateFocusVisible() {
	target := t.focus
	if !t.focusVisible || target != nil && target.deleted {
		target = nil
	}
	old := t.focusVisibleOn
	if target == old {
		return
	}
	t.focusVisibleOn = target
	if old != nil && !old.deleted {
		t.setState(old, stateFocusVisible, false)
	}
	if target != nil {
		t.setState(target, stateFocusVisible, true)
	}
	if (old == nil) != (target == nil) {
		parts := t.focusParts[:0]
		for _, p := range t.focusParts {
			if p.deleted || !p.part.Focused {
				continue
			}
			parts = append(parts, p)
			if t.restyle(p) {
				t.markLayout(p)
			}
			t.restyleGroup(p)
		}
		clear(t.focusParts[len(parts):])
		t.focusParts = parts
	}
}

// partStates sets n's part states, keeping the nodes whose part shows the
// focus.
func (t *Tree) partStates(n *node, p PartStates) {
	if v := n.drop; v != nil {
		v.data = p.Data
		p.Data = v.partData()
	}
	if p.Focused && !n.part.Focused && !slices.Contains(t.focusParts, n) {
		t.focusParts = append(t.focusParts, n)
	} else if !p.Focused && n.part.Focused {
		t.forgetFocusPart(n)
	}
	if !p.Checked && !p.Indeterminate && !p.Selected && !p.Disabled && !p.Invalid && !p.Focused && !p.Hovered && len(p.Data) == 0 {
		if n.nodeExtra != &zeroExtra {
			n.nodeExtra.part = PartStates{}
		}
		return
	}
	n.ownExtra().part = p
}

// forgetFocusPart takes n out of the nodes whose part shows the focus,
// as its part stops showing it or it is deleted, so the list keeps no
// removed subtree.
func (t *Tree) forgetFocusPart(n *node) {
	if i := slices.Index(t.focusParts, n); i >= 0 {
		t.focusParts = slices.Delete(t.focusParts, i, i+1)
	}
}

// shownInteraction is n's interaction states with those its part shows:
// a part hovered or focused shows those states as its control does.
func (t *Tree) shownInteraction(n *node) uint8 {
	s := n.states
	if n.part.Hovered {
		s |= stateHovered
	}
	if n.part.Focused {
		if t.focusVisibleOn != nil {
			s |= stateFocused | stateFocusVisible
		} else {
			s |= stateFocused
		}
	}
	return s
}

// updateFocusWithin puts stateFocusWithin on the focus and the nodes
// around it, and takes it off those it left: the two chains are walked
// and nothing else. The nodes around are parents in the core's tree,
// where an overlay is the child of the view the app put it in, so the
// focus in a popup is within the view holding its trigger, as in a React
// portal.
func (t *Tree) updateFocusWithin() {
	t.focusMoved = false
	if t.focus != nil && t.focus.deleted {
		t.blurRemoved(t.focus, false)
		t.focus, t.blurredHidden = nil, nil
		if t.focusKeys() {
			t.keysChanged = true
		}
	}
	old := t.focusChain
	var chain []*node
	for n := t.focus; n != nil; n = n.parent {
		chain = append(chain, n)
	}
	t.focusChain = chain
	for _, n := range old {
		if !n.deleted && !slices.Contains(chain, n) {
			t.setState(n, stateFocusWithin, false)
			t.focusCrossed(n, n.h.focusOut)
		}
	}
	for _, n := range chain {
		if !slices.Contains(old, n) {
			t.focusCrossed(n, n.h.focusIn)
		}
		t.setState(n, stateFocusWithin, true)
	}
}

// blurRemoved ends the focus of n, the focused view, which left the tree: the platform's blur for it finds no view (node), so its OnBlur runs here, once. From the commit (updateFocusWithin) it is posted to run after it, as OnFocusOut is on the views around it that stay; when the platform reports the next focus first (now), it runs at once, before that view's OnFocus. Its own owner usually went with it, a Show's branch or a list's row, so it runs under the nearest owner around it still there, or the tree's root for content discarded out of the tree, such as a Holder's.
func (t *Tree) blurRemoved(n *node, now bool) {
	n.states &^= stateFocused
	blur := n.h.blur
	if blur == nil {
		return
	}
	o := t.root
	for p := n; p != nil; p = p.parent {
		if p.owner != nil && !p.owner.Disposed() {
			o = p.owner
			break
		}
	}
	switch {
	case o.Disposed():
	case now:
		t.within(o, blur)
	default:
		o.Post(blur)
	}
}

// focusCrossed runs fn, a view's OnFocusIn or OnFocusOut, after the commit
// that saw the focus cross it.
func (t *Tree) focusCrossed(n *node, fn func()) {
	if fn != nil {
		n.owner.Post(fn)
	}
}

// updatePointerEvents works out what each node mounts of the pointer
// events of the styles around it, as CSS's none inherits: a node that is
// none by its own value or the nearest above mounts box-none when a node
// inside it takes the pointer, none at the top of what it blocks, and
// nothing below that.
func (t *Tree) updatePointerEvents() {
	t.pointersMoved = false
	if !t.pointerStyled || t.view == nil {
		return
	}
	var mark func(n *node, none bool) bool
	mark = func(n *node, none bool) bool {
		if n.hoist != nil && n.hoist.closing || n.screen != nil && (n.screen.under || n.screen.leaving) {
			n.pointerNone, n.pointerTarget = true, false
			return false
		}
		own := cmpOr(n.style.PointerEvents, n.ownPointer)
		switch own {
		case PointerEventsNone:
			none = true
		case 0:
		default:
			none = false
		}
		n.pointerNone = none
		// The box values are the view's alone: what is in it inherits auto.
		target := own != 0 && own != PointerEventsNone
		for _, k := range n.children {
			if mark(k, none) {
				target = true
			}
		}
		n.pointerTarget = target
		return target
	}
	var apply func(n *node, covered bool)
	apply = func(n *node, covered bool) {
		if n.hoist != nil && n.hoist.closing || n.screen != nil && (n.screen.under || n.screen.leaving) {
			if n.props.PointerEvents != PointerEventsNone {
				n.ownProps().PointerEvents = PointerEventsNone
				t.touch(n)
			}
			for _, k := range n.children {
				if k.headerView && k.props.PointerEvents != PointerEventsNone {
					k.ownProps().PointerEvents = PointerEventsNone
					t.touch(k)
				}
			}
			return
		}
		v := cmpOr(n.style.PointerEvents, n.ownPointer)
		switch {
		case n.pointerNone && n.pointerTarget:
			v, covered = PointerEventsBoxNone, false
		case n.pointerNone && covered:
			v = PointerEventsAuto
		case n.pointerNone:
			v, covered = PointerEventsNone, true
		case v == PointerEventsOn:
			v = PointerEventsAuto
		}
		if n.props.PointerEvents != v {
			n.ownProps().PointerEvents = v
			t.touch(n)
		}
		for _, k := range n.children {
			apply(k, covered)
		}
	}
	mark(t.view, false)
	apply(t.view, false)
}

// restyleGroup restyles the nodes inside group n that follow its states.
func (t *Tree) restyleGroup(n *node) {
	t.queuePeerSiblings(n)
	t.queueRelations(n)
	if n.style.Group == "" {
		return
	}
	t.restyleFollowers(n)
}

// restyleFollowers restyles the nodes inside n that follow a group's
// states.
func (t *Tree) restyleFollowers(n *node) {
	var walk func(c *node)
	walk = func(c *node) {
		for _, k := range c.children {
			if k.style.GroupStyle != nil {
				if t.restyle(k) {
					t.markLayout(k)
				}
			}
			walk(k)
		}
		if c.text != nil {
			for _, sp := range c.text.spans {
				if sp.attach != nil {
					walk(sp.attach)
				}
			}
		}
	}
	walk(n)
}

func (t *Tree) bindBool(cx *Scope, n *node, fn func() bool, dst *bool) {
	if fn == nil {
		return
	}
	cx.renderEffect(func() {
		*dst = fn()
		if t.restyle(n) {
			t.markLayout(n)
		}
		t.restyleGroup(n)
	})
}

func (t *Tree) mountView(cx *Scope, parent *node, v *View) {
	n := t.newNode(driver.KindView, parent, cx)
	t.bindClasses(cx, n, v.Class, v.ClassFunc)
	t.bindStylePtr(cx, n, &v.Style, v.StyleFunc)
	t.setViewParts(n, v)
	t.bindActiveDescendant(cx, n, v.ActiveDescendant, v.ActiveDescendantFunc)
	t.bindControls(cx, n, v.Controls, v.ControlsFunc)
	t.bindAccessibility(cx, n, a11y{labelFunc: v.LabelFunc, hintFunc: v.HintFunc, descriptionFunc: v.AccessibilityDescriptionFunc, value: v.AccessibilityValue, expanded: v.Expanded, expandable: v.Expandable,
		hidden: v.AccessibilityElementsHidden, actions: v.AccessibilityActions, actionsFunc: v.AccessibilityActionsFunc, accessible: v.Accessible,
		important: v.ImportantForAccessibility})
	t.bindKeyShortcuts(cx, n, v.KeyShortcuts, v.KeyShortcutsFunc)
	if v.TestIDFunc != nil {
		t.bindAccessibilityText(cx, n, &n.ownProps().TestID, v.TestIDFunc)
	}
	t.bindSelectionActions(cx, n, v.SelectionActions, v.SelectionActionsFunc)
	if v.Disabled != nil {
		t.bindBool(cx, n, v.Disabled, &n.ownProps().Disabled)
	}
	if files := v.Desktop.DragFiles; files != nil {
		cx.renderEffect(func() { t.setDragFiles(n, files()) })
	}
	if v.Follow != nil {
		t.bindFollow(cx, n, v)
	}
	if v.ScrollTarget != nil {
		t.bindScrollTarget(cx, n, v.ScrollTarget)
	}
	t.bindFocusable(cx, n, v.Focusable)
	if v.Selected != nil {
		t.bindBool(cx, n, v.Selected, &n.ownProps().Selected)
	}
	if v.SelectionItem != nil {
		t.bindBool(cx, n, v.SelectionItem, &n.ownProps().SelectionItem)
	}
	if v.Checked != nil {
		t.bindBool(cx, n, v.Checked, &n.ownProps().Checked)
	}
	if v.Indeterminate != nil {
		t.bindBool(cx, n, v.Indeterminate, &n.ownProps().Indeterminate)
	}
	if v.Pressed != nil {
		t.bindBool(cx, n, v.Pressed, &n.ownProps().Pressed)
	}
	if v.Busy != nil {
		t.bindBool(cx, n, v.Busy, &n.ownProps().Busy)
	}
	if v.Invalid != nil {
		t.bindBool(cx, n, v.Invalid, &n.ownProps().Invalid)
	}
	if hitSlop := v.HitSlopFunc; hitSlop != nil {
		p := n.ownProps()
		cx.renderEffect(func() {
			if e := hitSlop(); e != p.HitSlop {
				p.HitSlop = e
				t.queueParentOverflow(n)
				t.touch(n)
			}
		})
	}
	if level := v.AccessibilityLevel; level != nil {
		p := n.ownProps()
		cx.renderEffect(func() {
			if l := level(); l != p.Level {
				p.Level = l
				t.touch(n)
			}
		})
	}
	if current := v.AccessibilityCurrent; current != nil {
		p := n.ownProps()
		cx.renderEffect(func() {
			if c := current(); c != p.Current {
				p.Current = c
				t.touch(n)
			}
		})
	}
	if pos := v.AccessibilityPosition; pos != nil {
		p := n.ownProps()
		cx.renderEffect(func() {
			if at := pos(); at != p.Position {
				p.Position = at
				t.touch(n)
			}
		})
	}
	if href := v.Web.href(n.owner); href != "" || n.props.Href != "" {
		n.ownProps().Href = href
	}
	if v.Web.HrefFunc != nil {
		web := v.Web
		t.bindAccessibilityText(cx, n, &n.ownProps().Href, func() string { return web.href(n.owner) })
	}
	if partStates := v.PartStates; partStates != nil {
		cx.renderEffect(func() {
			t.partStates(n, partStates())
			if t.restyle(n) {
				t.markLayout(n)
			}
			t.restyleGroup(n)
		})
	}
	t.rebind(n, boundValues{pan: v.PanValues, pinch: v.PinchValue, rotation: v.RotationValue})
	for _, c := range v.Children {
		t.mount(cx, n, c)
	}
	if v.Tooltip != nil {
		t.mountTooltip(cx, n, v.Tooltip)
	}
	if menu := v.IOS.Menu; menu != nil {
		t.bindViewMenu(cx, n, menu)
	}
	if menu := v.IOS.ContextMenu; menu != nil {
		t.bindViewContextMenu(cx, n, menu)
	}
}

// liveRegion is the live region of a view or text with role and live: a status is a polite one unless it says otherwise, as ARIA's status is.
func liveRegion(role Role, live LiveRegion) LiveRegion {
	if live == LiveRegionNone && role == RoleStatus {
		return LiveRegionPolite
	}
	return live
}

// setViewParts sets the parts of view n that v gives as values: its
// handlers and props, before the accessibility and states bound over
// them.
func (t *Tree) setViewParts(n *node, v *View) {
	if v.DragValue != nil || v.OnDrop != nil || n.drop != nil {
		t.setViewDrag(n, v)
	}
	t.setLabels(n, v.LabelFor, v.LabelledBy)
	t.setDescribedBy(n, v.DescribedBy)
	n.ownPointer, n.showsExpanded = v.PointerEvents, v.ShowsExpanded
	t.pointersMoved = t.pointerStyled
	n.setHandlers(handlers{focusIn: v.OnFocusIn, focusOut: v.OnFocusOut, press: v.OnPress, longPress: v.OnLongPress, pressDown: v.OnPressDown, pressUp: v.OnPressUp,
		mouseEnter: v.OnMouseEnter, mouseLeave: v.OnMouseLeave, mouseMove: v.OnMouseMove, pointerDelta: v.OnPointerDelta, pointerUnlock: v.OnPointerUnlock,
		mouseDown: v.OnMouseDown, mouseUp: v.OnMouseUp, auxClick: v.OnAuxClick,
		textSelection: v.OnTextSelection, selectionAction: v.OnSelectionAction,
		layout: v.OnLayout, contextMenu: v.OnContextMenu, touch: v.OnTouch, touchCapture: v.OnTouchCapture,
		pan: v.OnPan, pinch: v.OnPinch, rotation: v.OnRotation, wheel: v.OnWheel,
		fileEnter: v.OnFileDragEnter, fileLeave: v.OnFileDragLeave, fileDrop: v.OnFileDrop, dragFilesEnd: v.Desktop.OnDragFilesEnd,
		valueEnter: v.Desktop.OnValueDragEnter, valueMove: v.Desktop.OnValueDragMove, valueLeave: v.Desktop.OnValueDragLeave, valueDrop: v.Desktop.OnValueDrop,
		focus: v.OnFocus, blur: v.OnBlur, keyDown: v.OnKeyDown, keyUp: v.OnKeyUp, transitionEnd: v.OnTransitionEnd,
		action: v.OnAccessibilityAction})
	if v.Responder != nil || n.nodeExtra != &zeroExtra {
		n.ownExtra().responder = v.Responder
	}
	if v.Responder == nil && t.touches.responder == n {
		t.releaseResponder()
	}
	if v.MatchID != "" || n.nodeExtra != &zeroExtra {
		n.ownExtra().match = v.MatchID
	}
	if v.YieldsToControls != n.yields {
		n.ownExtra().yields = v.YieldsToControls
		if v.YieldsToControls && !slices.Contains(t.yielding, n) {
			t.yielding = append(t.yielding, n)
		}
	}
	if v.KeyContext != "" {
		if c, err := parseKeyContext(v.KeyContext); err != nil {
			logging.Warnf("%v", err)
		} else {
			n.ownExtra().keyContext = c
		}
	} else if n.nodeExtra != &zeroExtra {
		n.ownExtra().keyContext = nil
	}
	var dropValueTypes *[]string
	if v.Desktop.OnValueDrop != nil && len(v.Desktop.DropValueTypes) > 0 {
		types := slices.Clone(v.Desktop.DropValueTypes)
		dropValueTypes = &types
	}
	var loadDragFile *func(context.Context, string) error
	if load := v.IOS.LoadDragFile; load != nil {
		loadDragFile = &load
	}
	n.setProps(driver.ViewProps{Role: v.Role, Label: v.Label, Hint: v.Hint, Description: v.AccessibilityDescription,
		LiveRegion: liveRegion(v.Role, v.LiveRegion), Orientation: v.AccessibilityOrientation, TestID: v.TestID, MultiSelectable: v.MultiSelectable, WindowDrag: v.Desktop.WindowDrag, TouchResponder: v.Responder != nil && len(v.Responder.Claims) > 0, SelectionArea: v.Selectable, PointerEvents: v.PointerEvents, HitSlop: v.HitSlop,
		DelayLongPress: v.DelayLongPress, NoFocus: v.NoFocus, FocusScope: v.FocusScope, Ripple: v.Android.Ripple,
		PanActivation: v.PanActivation, PanScrollHandoff: v.PanScrollHandoff, WheelActivation: v.WheelActivation, TouchPassive: v.TouchPassive, DragFilesMove: v.Desktop.DragFilesMove,
		AcceptsValueDrop: v.Desktop.OnValueDrop != nil, DropValueActions: driver.DragActions(v.Desktop.DropValueActions), DropValueTypes: dropValueTypes, LoadDragFile: loadDragFile})
	if v.IOS.BackdropMaterial != 0 || v.Android.Elevation != 0 || n.nodeExtra != &zeroExtra {
		ex := n.ownExtra()
		ex.material, ex.elevation = v.IOS.BackdropMaterial, v.Android.Elevation
	}
	if v.EdgeBar.Scroll != nil {
		bar := v.EdgeBar
		n.ownExtra().edgeBar = &bar
		t.edgeBars = append(t.edgeBars, n)
	}
	_, panClaim := v.Responder.panClaim()
	n.noScrollAnchor = v.NoScrollAnchor
	n.panning = v.OnPan != nil || v.PanValues != (AnimatedXY{}) || panClaim
	if f := n.nativeParent(); f != nil && f.showsExpanded {
		t.showTrigger(n, n.ownProps())
	}
	n.pinching, n.rotating = v.OnPinch != nil || v.PinchValue != nil, v.OnRotation != nil || v.RotationValue != nil
	setSelectionBlock(n, v.SelectionBlock, v.SelectionBlockFunc)
	t.setRef(n, v.Ref)
}

func (t *Tree) mountText(cx *Scope, parent *node, v *Text) {
	n := t.newNode(driver.KindText, parent, cx)
	t.setLabels(n, v.LabelFor, v.LabelledBy)
	t.bindClasses(cx, n, v.Class, v.ClassFunc)
	t.bindStylePtr(cx, n, &v.Style, v.StyleFunc)
	n.setHandlers(handlers{press: v.OnPress, longPress: v.OnLongPress, contextMenu: v.OnContextMenu, layout: v.OnLayout})
	role := v.Role
	if role == RoleNone {
		role = RoleText
	}
	n.setProps(driver.ViewProps{Role: role, Label: v.Label, Hint: v.Hint, LiveRegion: liveRegion(v.Role, v.LiveRegion), TestID: v.TestID,
		Selectable: v.Selectable, ContinuesText: v.ContinuesText, PointerEvents: v.PointerEvents})
	n.ownPointer = v.PointerEvents
	t.bindAccessibility(cx, n, a11y{labelFunc: v.LabelFunc, hintFunc: v.HintFunc, important: v.ImportantForAccessibility})
	if v.TestIDFunc != nil {
		t.bindAccessibilityText(cx, n, &n.ownProps().TestID, v.TestIDFunc)
	}
	if levelFn := v.AccessibilityLevel; levelFn != nil {
		p := n.ownProps()
		cx.renderEffect(func() {
			if level := levelFn(); level != p.Level {
				p.Level = level
				t.touch(n)
			}
		})
	}
	setSelectionBlock(n, v.SelectionBlock, v.SelectionBlockFunc)
	t.setRef(n, v.Ref)
	n.text = &textNode{content: v.Content, maxLines: int32(v.MaxLines), ellipsize: v.EllipsizeMode,
		noScale: v.NoFontScaling, maxScale: v.MaxFontSizeMultiplier,
		fit: v.AdjustsFontSizeToFit, minScale: max(v.MinimumFontScale, 0.1), lines: v.OnTextLayout, stale: true,
		selectable: v.Selectable, ownPress: v.OnPress != nil, minWidth: -1}
	hasSpanMenus := false
	if len(v.Spans) > 0 {
		n.text.spans = make([]spanNode, 0, len(v.Spans))
	}
	for i := range v.Spans {
		sp := &v.Spans[i]
		if sp.Attachment != nil {
			w := t.newNode(driver.KindView, n, cx)
			w.ownExtra().attach = &attachNode{}
			outOfFlow(w)
			t.setClasses(w, sp.Class)
			t.bindStyle(cx, w, sp.Style, sp.StyleFunc)
			t.mount(cx, w, sp.Attachment)
			n.text.spans = append(n.text.spans, spanNode{content: sp.Content, copyItem: driver.CloneClipboardItem(sp.CopyItem), testID: sp.TestID, attach: w})
			n.text.attachments++
			t.hasAttachments = true
		} else {
			if !tailwindEnabled || sp.Class == "" {
				n.text.spans = appendTextSpan(n.text.spans, sp, sp.Content, nil)
			} else {
				style, cls := t.spanStyle(n, sp.Class, sp.Style)
				n.text.spans = appendTextSpanWithStyle(n.text.spans, sp, sp.Content, &style, cls)
			}
			t.listenForSpan(cx, n, &n.text.spans[len(n.text.spans)-1])
		}
		if contentFn := sp.ContentFunc; contentFn != nil {
			cx.renderEffect(func() {
				if s := contentFn(); s != n.text.spans[i].content {
					n.text.spans[i].content = s
					n.text.stale = true
					t.markResolve(n) // which lays it out unless it measures as before
				}
			})
		}
		if styleFn := sp.StyleFunc; styleFn != nil && sp.Attachment == nil {
			resolveStyle := styleFn
			if !isZeroStyle(&sp.Style) {
				baseStyle := sp.Style
				resolveStyle = func() Style { return baseStyle.Merge(styleFn()) }
			}
			cx.renderEffect(func() {
				s := resolveStyle()
				if c := n.text.spans[i].cls; c != nil {
					// The classes go under what StyleFunc gives.
					c.base = s
					var env classEnv
					Untracked(n.owner, func() bool { env = t.classEnv(n); return true })
					s = c.resolve(&env)
				}
				if !sameStyle(&s, &n.text.spans[i].style) {
					n.text.spans[i].style = s
					n.text.stale = true
					t.markResolve(n)
					t.listenForSpan(cx, n, &n.text.spans[i])
				}
			})
		}
		if sp.IOS.ContextMenu != nil && sp.Attachment == nil && cx.Env().hostUntracked() == OSIOS && confinement(n.owner) == nil {
			hasSpanMenus = true
			cx.renderEffect(func() {
				prev := n.text.spans[i].menu
				next := t.resolveSpanMenu(cx, n, &n.text.spans[i])
				if n.text.resolved && !sameMenuExact(prev, next) {
					n.text.stale = true
					t.markResolve(n)
				}
			})
		}
	}
	if hasSpanMenus {
		cx.Cleanup(func() { t.forgetSpanMenus(n.text) })
	}
	t.followSpanClasses(n)
	if spansFn := v.SpansFunc; spansFn != nil {
		if cx.Env().hostUntracked() == OSIOS && confinement(n.owner) == nil {
			cx.Cleanup(func() { t.forgetSpanMenus(n.text) })
		}
		cx.renderEffect(func() {
			spans := spansFn()
			for i := range spans {
				sp := &spans[i]
				if sp.StyleFunc != nil {
					if isZeroStyle(&sp.Style) {
						sp.Style = sp.StyleFunc()
					} else {
						sp.Style = sp.Style.Merge(sp.StyleFunc())
					}
				}
			}
			same := len(spans) == len(n.text.spans) && n.text.resolved
			for i := 0; same && i < len(spans); i++ {
				sp := &spans[i]
				old := &n.text.spans[i]
				own := &old.style
				if old.cls != nil {
					own = &old.cls.base
				}
				if old.attach != nil || sp.Attachment != nil {
					same = sp.Content == old.content && sameAttachment(old, sp)
					continue
				}
				same = sp.Content == old.content && (old.cls == nil) == (sp.Class == "") &&
					(old.cls == nil || old.cls.list.class == sp.Class) && sameStyle(&sp.Style, own) &&
					(sp.OnPress == nil) == (old.press == nil) &&
					(sp.OnLongPress == nil) == (old.long == nil) &&
					(sp.OnContextMenu == nil) == (old.contextMenu == nil) &&
					(sp.IOS.ContextMenu == nil) == (old.iosMenu == nil) &&
					(sp.OnMouseEnter == nil) == (old.enter == nil) &&
					(sp.OnMouseLeave == nil) == (old.leave == nil) &&
					(sp.Tooltip == nil) == (old.tip == nil)
			}
			if same {
				// The handlers and tooltips cannot be compared: the latest take them.
				menuChanged := false
				for i := range spans {
					sp := &spans[i]
					if sp.Attachment == nil {
						old := &n.text.spans[i]
						old.press, old.long, old.contextMenu, old.iosMenu, old.enter, old.leave, old.tip = sp.OnPress, sp.OnLongPress, sp.OnContextMenu, sp.IOS.ContextMenu, sp.OnMouseEnter, sp.OnMouseLeave, sp.Tooltip
						prev := old.menu
						next := t.resolveSpanMenu(cx, n, old)
						menuChanged = menuChanged || !sameMenuExact(prev, next)
						t.listenForSpan(cx, n, old)
					}
				}
				if menuChanged {
					n.text.stale = true
					t.markResolve(n)
				}
				return
			}
			hadCtx := n.text.hasSpanContextMenu()
			// Each attachment the spans still hold keeps its view, whatever text lies around it and wherever it moves; the others go, and the new ones are made, each in a scope of its own.
			var olds []spanNode
			for i := range n.text.spans {
				if n.text.spans[i].attach != nil {
					olds = append(olds, n.text.spans[i])
				}
			}
			t.forgetSpanMenus(n.text)
			kept := make([]bool, len(olds))
			moved := false // the attachments' views, or their order, changed
			k := 0         // the attachments so far
			clear(n.text.spans)
			if cap(n.text.spans) < len(spans) {
				n.text.spans = make([]spanNode, 0, len(spans))
			} else {
				n.text.spans = n.text.spans[:0]
			}
			for i := range spans {
				sp := &spans[i]
				if sp.Attachment == nil {
					if !tailwindEnabled || sp.Class == "" {
						n.text.spans = appendTextSpan(n.text.spans, sp, sp.Content, nil)
					} else {
						style, cls := t.spanStyle(n, sp.Class, sp.Style)
						n.text.spans = appendTextSpanWithStyle(n.text.spans, sp, sp.Content, &style, cls)
					}
					sn := &n.text.spans[len(n.text.spans)-1]
					t.resolveSpanMenu(cx, n, sn)
					t.listenForSpan(cx, n, sn)
					continue
				}
				j := keptAttachment(olds, kept, sp)
				if j >= 0 {
					kept[j] = true
					old := olds[j]
					old.content = sp.Content
					old.copyItem = driver.CloneClipboardItem(sp.CopyItem)
					n.text.spans = append(n.text.spans, old)
				} else {
					s := &Scope{}
					cx.adopt(s)
					w := t.newNode(driver.KindView, n, s)
					w.ownExtra().attach = &attachNode{}
					outOfFlow(w)
					t.setClasses(w, sp.Class)
					t.bindStyle(s, w, sp.Style, nil)
					t.within(s, func() { t.mount(s, w, sp.Attachment) })
					made := *sp
					n.text.spans = append(n.text.spans, spanNode{content: sp.Content, copyItem: driver.CloneClipboardItem(sp.CopyItem), testID: sp.TestID, attach: w, made: &made, scope: s})
				}
				moved = moved || k >= len(olds) || j != k
				k++
			}
			moved = moved || k != len(olds)
			for j, old := range olds {
				if !kept[j] {
					if old.scope != nil {
						old.scope.Dispose()
					}
					t.discard(old.attach)
				}
			}
			n.text.attachments = int32(k)
			if k > 0 {
				t.hasAttachments = true
			}
			if moved {
				n.children = slices.DeleteFunc(n.children, func(c *node) bool { return c.deleted })
				t.childrenChanged(n)
				if k > 0 {
					// New or reordered attachment views need placeAttachments even when the
					// shaped text and placeholder sizes match the previous commit.
					n.text.resent = true
					t.mark(n)
				}
			}
			t.followSpanClasses(n)
			if n.created && hadCtx != n.text.hasSpanContextMenu() {
				t.mark(n)
			}
			n.text.stale = true
			t.markResolve(n)
		})
	}
	if contentFn := v.ContentFunc; contentFn != nil {
		cx.renderEffect(func() {
			if s := contentFn(); s != n.text.content || !n.text.resolved {
				n.text.content = s
				n.text.stale = true
				t.markTextResolve(n) // which lays it out unless it measures as before
			}
		})
	}
}

// keptAttachment returns the index of the first attachment of olds not yet kept that span sp holds with the same classes and style, or -1.
func keptAttachment(olds []spanNode, kept []bool, sp *Span) int {
	for j := range olds {
		if !kept[j] && sameAttachment(&olds[j], sp) {
			return j
		}
	}
	return -1
}

// sameAttachment reports whether span sp is an attachment the view of attachment old was made of, with the same classes and style.
func sameAttachment(old *spanNode, sp *Span) bool {
	return old.made != nil && sp.Attachment != nil && sameNode(old.made.Attachment, sp.Attachment) &&
		old.made.Class == sp.Class && sameStyle(&old.made.Style, &sp.Style)
}

// sameNode reports whether a and b are the same node: the same pointer, or equal values of a type that compares. Other nodes, a Func among them, cannot be told apart and are never the same.
func sameNode(a, b Node) bool {
	if a == nil || b == nil || reflect.TypeOf(a) != reflect.TypeOf(b) || !reflect.ValueOf(a).Comparable() {
		return false
	}
	return a == b
}

// bindInputTheme keeps input n's theme colors, as cx's palette has them.
func (t *Tree) bindInputTheme(cx *Scope, n *node) {
	cx.renderEffect(func() {
		p, in := cx.Palette(), n.input
		if n.deleted || p.Selection == in.themeSelection && p.Accent == in.themeCaret {
			return
		}
		in.themeSelection, in.themeCaret = p.Selection, p.Accent
		t.markResolve(n)
	})
}

// inputSourced is v's OnFocus and OnBlur, selecting its InputSource as the
// field takes the focus and restoring it as the field loses it.
func (t *Tree) inputSourced(v Input) (focus, blur func()) {
	focus, blur = v.OnFocus, v.OnBlur
	if v.InputSource == "" {
		return focus, blur
	}
	return func() {
			t.selectInputSource(v.InputSource)
			if v.OnFocus != nil {
				v.OnFocus()
			}
		}, func() {
			if !v.KeepInputSource {
				t.selectInputSource("")
			}
			if v.OnBlur != nil {
				v.OnBlur()
			}
		}
}

// bindInputConfig has dst, a part of input n's config that changes no layout, follow fn.
func bindInputConfig[T comparable](t *Tree, cx *Scope, n *node, fn func() T, dst *T) {
	if fn == nil {
		return
	}
	cx.renderEffect(func() {
		if v := fn(); v != *dst {
			*dst = v
			t.touch(n)
		}
	})
}

func (t *Tree) mountInput(cx *Scope, parent *node, v Input) {
	n := t.newNode(driver.KindInput, parent, cx)
	t.setLabels(n, nil, v.LabelledBy)
	activeFn, controlsFn := v.ActiveDescendantFunc, v.ControlsFunc
	if v.Suggest != nil {
		if v.ActiveDescendant == nil && activeFn == nil {
			activeFn = v.Suggest.ActiveDescendant
		}
		if len(v.Controls) == 0 && controlsFn == nil {
			controlsFn = v.Suggest.Controls
		}
	}
	t.bindActiveDescendant(cx, n, v.ActiveDescendant, activeFn)
	t.bindControls(cx, n, v.Controls, controlsFn)
	t.setClasses(n, v.Class)
	t.bindStyle(cx, n, v.Style, v.StyleFunc)
	focus, blur := t.inputSourced(v)
	menu := v.OnContextMenu
	if menu == nil {
		menu = inputContextMenuKey.Use(cx)
	}
	n.setHandlers(handlers{change: v.OnChange, submit: v.OnSubmit, layout: v.OnLayout, focus: focus, blur: blur, contextMenu: menu, action: v.OnAccessibilityAction})
	n.setProps(driver.ViewProps{Role: cmpOr(v.Role, RoleTextField), Label: v.Label, Description: v.AccessibilityDescription, TestID: v.TestID})
	if v.Invalid != nil {
		t.bindBool(cx, n, v.Invalid, &n.ownProps().Invalid)
	}
	t.bindAccessibility(cx, n, a11y{labelFunc: v.LabelFunc, descriptionFunc: v.AccessibilityDescriptionFunc, value: v.AccessibilityValue, actions: v.AccessibilityActions, actionsFunc: v.AccessibilityActionsFunc, expanded: v.Expanded})
	if v.AccessibilityDocument != nil && !v.Masked {
		cx.renderEffect(func() {
			doc := v.AccessibilityDocument().native()
			if !n.props.Document.Equal(&doc) {
				n.ownProps().Document = &doc
				t.touch(n)
			}
		})
	}
	t.setRef(n, v.Ref)
	in := &inputNode{valueFn: v.Value, value: v.DefaultValue, autoFocus: v.AutoFocus, accessory: v.InputAccessoryViewID,
		selection: v.OnSelectionChange, keyPress: v.OnKeyPress, composition: v.OnCompositionChange,
		contentSize: v.OnContentSizeChange, caret: v.OnCaretMove, paste: v.OnPaste, editAction: v.OnEditAction, textCommand: v.OnTextCommand,
		caretDrag: v.OnCaretDrag, noScale: v.NoFontScaling, maxScale: v.MaxFontSizeMultiplier,
		ownBar: v.Bar, hideIndicator: v.HideIndicator, onScroll: v.OnScroll}
	in.config = driver.InputConfig{Placeholder: v.Placeholder, Masked: v.Masked, Readonly: v.Readonly, KeyboardType: v.KeyboardType,
		Multiline: v.Multiline, MaxLength: max(v.MaxLength, 0), SubmitBehavior: v.SubmitBehavior, ReturnKey: v.ReturnKeyType,
		AutoCapitalize: v.AutoCapitalize, NoAutoCorrect: v.NoAutoCorrect, AutoComplete: v.AutoComplete,
		KeyboardAppearance: v.IOS.KeyboardAppearance, HideCaret: v.HideCaret, HideIndicator: v.Multiline && v.HideIndicator,
		PasteBehavior: v.PasteBehavior, ReportTextCommands: v.OnTextCommand != nil, ReportCaretDrag: v.OnCaretDrag != nil}
	n.ownExtra().input = in
	in.setContinueLists(v.ContinueLists)
	in.suggest = v.Suggest
	if in.suggest != nil {
		in.suggest.bind(t, n)
		in.suggest.sync(in.value)
		if in.selection == nil {
			in.selection = func(TextRange) {}
		}
		if in.caret == nil {
			in.caret = func(CaretEvent) {}
		}
		if in.composition == nil {
			in.composition = func(Composition) {}
		}
	}
	t.bindInputTheme(cx, n)
	t.bindBool(cx, n, v.Disabled, &in.config.Disabled)
	if v.PlaceholderFunc != nil {
		cx.renderEffect(func() {
			if p := v.PlaceholderFunc(); p != in.config.Placeholder {
				in.config.Placeholder = p
				t.markResolve(n) // a field fits it
				t.mark(n)
			}
		})
	}
	if v.Value != nil {
		cx.renderEffect(func() {
			in.value = v.Value()
			if s := in.suggest; s != nil {
				value := in.value
				cx.Untrack(func() { s.sync(value) })
			}
			t.markResolve(n) // a multiline field measures it
		})
	}
	if v.CompositionBox != nil {
		cx.renderEffect(func() {
			if b := v.CompositionBox(); b != in.config.CompositionBox {
				in.config.CompositionBox = b
				t.touch(n)
			}
		})
	}
	bindInputConfig(t, cx, n, v.MaskedFunc, &in.config.Masked)
	bindInputConfig(t, cx, n, v.ReadonlyFunc, &in.config.Readonly)
	bindInputConfig(t, cx, n, v.KeyboardTypeFunc, &in.config.KeyboardType)
	bindInputConfig(t, cx, n, v.ReturnKeyTypeFunc, &in.config.ReturnKey)
	bindInputConfig(t, cx, n, v.SubmitBehaviorFunc, &in.config.SubmitBehavior)
	if v.SelectedRange != nil {
		// After the value, which the commit sends before its commands.
		cx.renderEffect(func() {
			r := v.SelectedRange()
			t.selectText(n, r)
			t.changed = true
		})
	}
	t.refreshBar(n)
}

func (t *Tree) mountScroll(cx *Scope, parent *node, v Scroll) {
	n := t.newNode(driver.KindScroll, parent, cx)
	t.setClasses(n, v.Class)
	style := v.Style
	if v.NoShrink {
		style = Style{FlexShrink: NoShrink}.Merge(style)
	}
	t.bindStyle(cx, n, style, v.StyleFunc)
	h := handlers{layout: v.OnLayout}
	if on := v.OnScroll; on != nil {
		h.scroll = func(p Point) { on(n.scrollEvent(p)) }
	}
	n.setHandlers(h)
	if v.Tooltip != nil {
		t.mountTooltip(cx, n, v.Tooltip)
	}
	n.setProps(driver.ViewProps{Role: v.Role, Label: v.Label, TestID: v.TestID})
	if v.LabelFunc != nil {
		t.bindAccessibilityText(cx, n, &n.ownProps().Label, v.LabelFunc)
	}
	if v.Busy != nil {
		t.bindBool(cx, n, v.Busy, &n.ownProps().Busy)
	}
	t.setRef(n, v.Ref)
	t.scrolls = append(t.scrolls, n)
	sc := &scrollNode{config: driver.ScrollConfig{Horizontal: v.Horizontal, HideIndicator: v.HideIndicator}, effects: v.EdgeEffects,
		ownBar: v.Bar, hideIndicator: v.HideIndicator, flexContent: v.FlexContent, anchorPastStart: v.AnchorContentPastStart}
	sc.Epoch = &t.pageEpoch
	n.ownExtra().scroll = sc
	t.bindScrollSpec(cx, n, scrollSpec{behavior: v.Behavior, behaviorFunc: v.BehaviorFunc, offset: v.ContentOffset,
		refreshing: v.Refreshing, onRefresh: v.OnRefresh, onScroll: v.OnScroll, throttle: v.ScrollEventThrottle,
		onDragStart: v.OnScrollDragStart, onDragEnd: v.OnScrollDragEnd,
		onMomentum: v.OnMomentumStart, onMomentumEnd: v.OnMomentumEnd, onScrollEnd: v.OnScrollEnd,
		virtualRange: v.VirtualRange, onVirtualScroll: v.OnVirtualScroll,
		minZoom: v.MinZoomScale, maxZoom: v.MaxZoomScale, zoom: v.ZoomScale, zoomFunc: v.ZoomScaleFunc,
		noBouncesZoom: v.NoBouncesZoom, noPinch: v.NoPinchZoom, centerContent: v.CenterContent})
	t.rebind(n, boundValues{scroll: v.OffsetValues, pull: v.PullValue})
	if v.AnchorContent {
		t.anchoredScrolls = append(t.anchoredScrolls, n)
	}
	for _, c := range v.Children {
		t.mount(cx, n, c)
	}
	t.refreshBar(n)
}

func (t *Tree) setRef(n *node, r *Ref) {
	if r != nil {
		r.t, r.n = t, n
		n.ref = r
	}
}

// branch builds what fn returns in region under a new scope of owner's.
func (t *Tree) branch(owner *Scope, region *node, fn func(cx *Scope) Node) *Scope {
	s := &Scope{}
	owner.adopt(s)
	if fn != nil {
		t.within(s, func() { t.mount(s, region, fn(s)) })
	}
	return s
}

func (t *Tree) mountDynamic(cx *Scope, parent *node, d Dynamic) {
	region := t.newRegion(parent, cx)
	var b *Scope
	var old []*node
	cx.renderEffect(func() {
		if b != nil {
			// What ran before goes once what replaces it took its views,
			// or with nothing replacing it if this run fails.
			old = append(old[:0], region.children...)
			clear(region.children)
			region.children = region.children[:0]
			t.childrenChanged(region)
			defer func() {
				for _, c := range old {
					t.discard(c)
				}
				clear(old)
				old = old[:0]
			}()
		}
		b = &Scope{}
		cx.current().adopt(b)
		// fn's own reads are tracked; what it returns mounts untracked.
		rt := t.rt
		prevOwner := rt.owner
		rt.owner = b
		var el Node
		rt.guard(b, func() { el = d(b) })
		rt.owner = prevOwner
		t.within(b, func() { t.mount(b, region, el) })
		t.handOn(region, old)
	})
}

func (t *Tree) mountShow(cx *Scope, parent *node, s Show) {
	region := t.newRegion(parent, cx)
	when := NewMemo(cx, s.When)
	var b *Scope
	cx.renderEffect(func() {
		on := when.Get()
		if b != nil {
			t.clear(region)
		}
		if on {
			b = t.branch(cx.current(), region, s.Then)
		} else {
			b = t.branch(cx.current(), region, s.Else)
		}
	})
}

func (t *Tree) mountCatch(cx *Scope, parent *node, c Catch) {
	region := t.newRegion(parent, cx)
	failure := NewSignalFunc[error](cx, nil, nil)
	reset := func() { failure.Set(nil) }
	var b *Scope
	cx.renderEffect(func() {
		err := failure.Get()
		if b != nil {
			t.clear(region)
		}
		b = &Scope{}
		cx.current().adopt(b)
		if err == nil {
			b.catch = func(err error) { failure.Set(err) }
			t.within(b, func() { t.mount(b, region, c.Try(b)) })
		} else if c.Fallback != nil {
			t.within(b, func() { t.mount(b, region, c.Fallback(b, err, reset)) })
		}
	})
}

// Events.

// disabledInTree reports whether n or any of its ancestors is disabled.
func (n *node) disabledInTree() bool {
	for p := n; p != nil; p = p.parent {
		if p.labelProps().Disabled {
			return true
		}
	}
	return false
}

// Dispatch handles a platform event.
func (t *Tree) Dispatch(ev driver.Event) {
	if devtools.Available {
		if f := t.follower; f != nil {
			f.Event(ev)
		}
	}
	if ev.Kind >= driver.EventWindowClose && t.surfaceEvent(ev) {
		return
	}
	if t.dropCancelledPress(ev) {
		return
	}
	t.followPresses(ev)
	switch ev.Kind {
	case driver.EventKeyDown:
		t.keyDown(ev)
		return
	case driver.EventKeyUp:
		t.keyUp(ev)
		return
	case driver.EventMouseDown:
		if ev.Button != driver.MouseButtonNone {
			t.mouseButton(ev, true)
		}
		return
	case driver.EventMouseUp:
		t.mouseButton(ev, false)
		return
	case driver.EventAuxClick:
		t.queueAuxClick(ev)
		return
	case driver.EventPointerDelta, driver.EventPointerUnlocked:
		t.pointerLockEvent(ev)
		return
	case driver.EventTouch:
		t.touched(ev)
		return
	case driver.EventViewDrag:
		t.nativeViewDrag(ev)
		return
	case driver.EventInputModality:
		t.inputModality(ev.Count)
		return
	case driver.EventBack:
		if h := t.previewing; h != nil && ev.ID != 0 && ev.ID == t.previewed {
			// The gesture moved the handler's views: it takes the moving one away.
			t.previewing, t.previewed = nil, 0
			if !h.owner.Disposed() && t.activeBackHandler() == h {
				t.within(h.owner, h.previewed)
				t.changed = true
				return
			}
		}
		t.previewing, t.previewed = nil, 0
		if t.backProgress != nil {
			if ev.ID == 0 && ev.Phase == driver.GestureEnded {
				t.finishBackProgress()
			} else {
				t.cancelBackProgress()
			}
		}
		n := t.node(ev.ID)
		// Escape on a view of an overlay is that overlay's, a confined owner's only while the focus is within it.
		var overlay *node
		for p := n; p != nil && overlay == nil; p = p.parent {
			if p.h.cancel != nil && t.focusWithin(confinement(p.owner)) {
				overlay = p
			}
		}
		switch {
		case t.drag != nil:
			// Escape cancels a drag first, with or without a preview.
			t.finishViewDrag(false)
		case n != nil && n.screen != nil:
			if t.nav != nil {
				t.nav.backFrom(t, n)
			}
		case overlay != nil:
			t.within(overlay.owner, overlay.h.cancel)
		default:
			if !t.back(ev.Text == "escape", t.node(driver.NodeID(ev.Count))) && ev.Text != "escape" {
				t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemBackUnhandled})
			}
		}
		t.cancelPageGesture()
		t.peek(nil, nil)
		// The browser took an entry back for it, which a back the app
		// refused gets again.
		t.historyAgain = true
		t.changed = true
		return
	case driver.EventForward:
		if t.forward() {
			t.changed = true
		}
		return
	case driver.EventSwipeNav:
		t.dispatchSwipeNav(ev)
		return
	case driver.EventBackCancelled:
		t.cancelPageGesture()
		t.previewing, t.previewed = nil, 0
		t.cancelBackProgress()
		t.peek(nil, nil)
		return
	case driver.EventBackProgress:
		t.backProgressed(ev)
		return
	case driver.EventBackStarted:
		moving, uncovered, scrim, modal := t.backPreview(ev)
		t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemBackPreview, ID: moving, Uncovered: uncovered, Scrim: scrim, Count: uint32(modal)})
		t.changed = true
		return
	case driver.EventScreenHeader:
		if n := t.node(ev.ID); n != nil && n.screen != nil && !n.screen.discarded {
			t.invalidatePageOrigins()
			t.screenHeader(n, Points(ev.Value), ev.Size.Width)
		}
		return
	case driver.EventScreenInsets:
		if n := t.node(ev.ID); n != nil && n.screen != nil && !n.screen.discarded {
			t.invalidatePageOrigins()
			if r := n.screen.reported.GetUntracked(); r == nil || *r != ev.Insets {
				in := ev.Insets
				t.within(n.owner, func() { n.screen.reported.Set(&in) })
			}
		}
		return
	case driver.EventScreenSearch:
		if n := t.node(ev.ID); n != nil && n.screen != nil && !n.screen.popped && !n.screen.leaving && !n.screen.under {
			t.screenSearch(n, ev)
		}
		return
	case driver.EventRequestClose, driver.EventModalSize, driver.EventModalShown:
		if n := t.node(ev.ID); n != nil && n.hoist != nil && n.hoist.modal != nil && t.modalOps != nil {
			t.modalOps.modalEvent(t, n, ev)
		}
		return
	case driver.EventModalDismissed:
		if t.lateDismissals[ev.ID] {
			// The fallback released this modal before its report came (awaitDismissal): the report has nothing left to do.
			delete(t.lateDismissals, ev.ID)
			return
		}
		if t.modalOps != nil {
			if n := t.node(ev.ID); n != nil && n.hoist != nil && n.hoist.modal != nil {
				t.modalOps.modalEvent(t, n, ev)
			} else {
				t.modalOps.finishDismissal(t, ev.ID)
			}
		}
		return
	case driver.EventAlert:
		t.answerAlert(ev.Count, ev.Index, ev.Text, ev.Finished)
		return
	case driver.EventUpdate:
		if state, ok := ev.Data.(*driver.UpdaterState); ok && state != nil {
			t.rt.updater.Set(reportedUpdaterState(*state, t.rt.updater.GetUntracked()))
			return
		}
		if update, ok := ev.Data.(*driver.Update); ok && update != nil {
			state := t.rt.updater.GetUntracked()
			if update.Err == "" && !ev.Finished {
				state.Releases = updateReleases(update)
			}
			t.rt.updater.Set(state)
		}
		t.answer(ev)
		return
	case driver.EventClipboard, driver.EventOpenURL, driver.EventPick, driver.EventFiles, driver.EventWebCookies, driver.EventDiskSpace:
		t.answer(ev)
		return
	case driver.EventSavePreflight:
		t.answerSavePreflight(ev)
		return
	case driver.EventMenuClosed:
		t.popupClosed(ev.Count, true)
		return
	case driver.EventSensor:
		t.sensorEvent(ev)
		return
	case driver.EventSpeech:
		t.rt.speechEvent(ev)
		return
	case driver.EventDiscovery:
		t.discoveryEvent(ev)
		return
	case driver.EventAuthSession:
		t.authEvent(ev)
		return
	case driver.EventMediaCommand:
		t.rt.mediaCommand(ev)
		return
	case driver.EventAudio:
		if e, _ := ev.Data.(*driver.AudioEvent); e != nil && e.Phase == driver.AudioLatency {
			t.answer(ev)
		} else {
			t.rt.audioEvent(ev)
		}
		return
	case driver.EventSpeak:
		t.speakEvent(ev)
		return
	case driver.EventImageInfo:
		t.answerImageInfo(ev)
		return
	case driver.EventKey:
		t.pressKey(ev.Count)
		return
	case driver.EventMenu:
		t.chooseMenu(ev.Count)
		return
	case driver.EventDockMenu:
		t.chooseDockMenu(ev)
		return
	case driver.EventAnimation:
		t.animationEvent(ev)
		return
	}
	n := t.node(ev.ID)
	if n == nil || t.inDiscardedScreen(n) {
		return
	}
	if t.inInactiveScreen(n) && ev.Kind != driver.EventBlur &&
		ev.Kind != driver.EventLoadStart && ev.Kind != driver.EventProgress &&
		ev.Kind != driver.EventLoad && ev.Kind != driver.EventLoadEnd && ev.Kind != driver.EventError {
		return
	}
	switch ev.Kind {
	case driver.EventPressDown, driver.EventPressUp, driver.EventPress, driver.EventLongPress, driver.EventContextMenu,
		driver.EventAccessibilityAction, driver.EventSelectionAction:
		// The user's own input on n lets its owner move the focus until the commit after it (mayMoveFocus).
		t.activated = n.owner
	}
	if n.web != nil && t.webDispatch != nil && ev.Kind != driver.EventFocus && ev.Kind != driver.EventBlur {
		t.webDispatch(t, n, ev)
		return
	}
	if t.dispatchPictureInPicture(n, ev) {
		return
	}
	if n.video != nil && t.dispatchVideo(n, ev) {
		return
	}
	if n.native != nil && t.dispatchNative(n, ev) {
		return
	}
	if n.shader != nil && t.dispatchShader(n, ev) {
		return
	}
	if n.fx != nil && t.dispatchFx(n, ev) {
		return
	}
	if n.image != nil && (n.image.sent.Source.Pixels != nil || n.image.sent.Source.Offscreen != nil) {
		switch ev.Kind {
		case driver.EventLoadStart, driver.EventProgress, driver.EventLoad, driver.EventError, driver.EventLoadEnd:
			// Pixels and offscreen drawings load nothing: a backend that shows them through a PNG of its own reports no loads, nor does one of an earlier source.
			return
		}
	}
	h := n.h
	call := func(fn func()) {
		if fn != nil {
			t.within(n.owner, fn)
		}
	}
	press := func(fn func(PressEvent)) {
		if fn != nil {
			e := pressOf(ev)
			e.Keyboard = t.modality == driver.ModalityKeyboard
			e.Carried = !e.Keyboard && t.pressCarried(n)
			t.within(n.owner, func() { fn(e) })
		}
	}
	mouse := func(fn func(MouseEvent)) {
		if fn != nil {
			t.within(n.owner, func() { fn(mouseOf(ev)) })
		}
	}
	switch ev.Kind {
	case driver.EventPress:
		t.setState(n, statePressed, false)
		if n.disabledInTree() {
			break
		}
		// A span's own press, else the text's.
		if tn := n.text; tn != nil && len(tn.spans) > 0 {
			if sp := tn.spanAt(ev.Index); sp != nil && sp.press != nil {
				press(sp.press)
				break
			}
		}
		if devtools.Available && t.record != nil && h.press != nil {
			t.devFlushScrolls()
			t.devRecordPress(n)
		}
		press(h.press)
		t.pressLabel(n, ev)
	case driver.EventLongPress:
		if n.disabledInTree() {
			break
		}
		if tn := n.text; tn != nil && len(tn.spans) > 0 {
			if sp := tn.spanAt(ev.Index); sp != nil && sp.long != nil {
				press(sp.long)
				break
			}
		}
		press(h.longPress)
	case driver.EventAccessibilityAction:
		if h.canvasAction != nil && n.canvas != nil {
			if t.canvasNodeAccepts(n, ev.CanvasNode, ev.Text) {
				ae := CanvasActionEvent{
					NodeID:   ev.CanvasNode,
					Action:   ev.Text,
					Value:    ev.Value,
					HasValue: ev.HasValue,
				}
				t.within(n.owner, func() { h.canvasAction(ae) })
			}
			break
		}
		if p := n.labelProps(); h.action != nil && !p.Disabled && p.HasAction(ev.Text) {
			t.within(n.owner, func() { h.action(ev.Text) })
		}
	case driver.EventPressDown:
		t.setState(n, statePressed, !n.labelProps().Disabled)
		press(h.pressDown)
		if n.tip != nil {
			call(n.tip.hide)
		}
		if tip := n.text.spanTip(); tip != nil {
			call(tip.hide)
		}
	case driver.EventPressUp:
		t.setState(n, statePressed, false)
		press(h.pressUp)
	case driver.EventMouseEnter:
		t.setState(n, stateHovered, true)
		mouse(h.mouseEnter)
		if n.tip != nil {
			t.hoverTip(n, true)
		}
	case driver.EventMouseLeave:
		t.setState(n, stateHovered, false)
		mouse(h.mouseLeave)
		if n.tip != nil {
			t.hoverTip(n, false)
		}
		if n.text != nil {
			t.hoverSpan(n, ev, true)
		}
	case driver.EventMouseMove:
		mouse(h.mouseMove)
		if n.text != nil {
			t.hoverSpan(n, ev, false)
		}
	case driver.EventFocus:
		t.setState(n, stateFocused, true)
		t.focusReported(n, true)
		if in := n.input; in != nil && in.suggest != nil {
			s := in.suggest
			t.within(n.owner, func() { s.focus(true) })
		}
		call(h.focus)
	case driver.EventBlur:
		t.setState(n, stateFocused, false)
		t.focusReported(n, false)
		if in := n.input; in != nil && in.suggest != nil {
			s := in.suggest
			t.within(n.owner, func() { s.focus(false) })
		}
		call(h.blur)
	case driver.EventChangeText:
		in := n.input
		if in == nil {
			return
		}
		text, rebased := in.rebase(ev)
		if devtools.Available && t.record != nil && text != in.value {
			t.devFlushScrolls()
			t.devRecordEdit(n, in.value, text)
		}
		if !rebased {
			text = in.continued(text)
		}
		unheard := rebased && text == in.value
		in.shown, in.value, in.count = ev.Text, text, ev.Count
		if unheard {
			// The user edited what the app has taken out already. The field gets the app's value again.
			t.markResolve(n)
			return
		}
		if s := in.suggest; s != nil {
			// The app's OnOpen and OnClose run in it.
			t.within(n.owner, func() { s.changed(text) })
		}
		if h.change != nil {
			t.within(n.owner, func() { h.change(text) })
		}
		// A controlled field the app did not follow goes back to its value.
		if in.valueFn != nil {
			if v := Untracked(t.root, in.valueFn); v != in.value {
				in.value = v
				if s := in.suggest; s != nil {
					t.within(n.owner, func() { s.sync(v) })
				}
			}
		}
		t.markResolve(n)
	case driver.EventSubmitEditing:
		if h.submit != nil {
			text := ev.Text
			if in := n.input; in != nil && in.valueFn != nil {
				// The field may still show what the app has replaced.
				text = in.value
			}
			t.within(n.owner, func() { h.submit(text) })
		}
	case driver.EventSelectionChange:
		if in := n.input; in != nil {
			r := TextRange{Start: ev.Index, End: int(ev.Count)}
			if s := in.selected(r); s != r || ev.Shown == nil {
				r = s
			} else {
				r = placed(*ev.Shown, in.value, r)
				in.at = r
			}
			if s := in.suggest; s != nil {
				t.within(n.owner, func() { s.selectionChanged(r) })
			}
			if in.selection != nil {
				t.within(n.owner, func() { in.selection(r) })
			}
		}
		if h.textSelection != nil {
			var ranges []SelectedText
			if ev.Ranges != nil {
				ranges = make([]SelectedText, len(ev.Ranges))
				for i, r := range ev.Ranges {
					ranges[i] = SelectedText{Start: r.Start, End: r.End}
					if n := t.node(r.ID); n != nil {
						ranges[i].Ref = n.ref
					}
				}
			}
			var md, htmlOut string
			if selectionFormatEnabled {
				md, htmlOut = t.formatTextSelection(n, ev.Text, ev.Ranges)
			}
			var box, focus Bounds
			if geometry := ev.SelectionGeometry; geometry != nil {
				box, focus = geometry.Range, geometry.Focus
			} else {
				box, focus = t.selectionRangeBounds(n, ev.Ranges, ev.SelectionFocus)
			}
			if box.Size == (Size{}) {
				box = Bounds{Origin: ev.Point, Size: ev.Size}
			}
			t.within(n.owner, func() {
				h.textSelection(TextSelection{
					Text:        ev.Text,
					Markdown:    md,
					HTML:        htmlOut,
					Bounds:      box,
					FocusBounds: focus,
					Ranges:      ranges,
				})
			})
		}
	case driver.EventSelectionAction:
		if h.selectionAction != nil && n.props.HasSelectionAction(ev.Text) {
			t.within(n.owner, func() { h.selectionAction(ev.Text) })
		}
	case driver.EventKeyPress:
		if in := n.input; in != nil && in.keyPress != nil {
			t.within(n.owner, func() { in.keyPress(ev.Text) })
		}
	case driver.EventCompositionChange:
		if in := n.input; in != nil {
			wasComposing := in.composing
			in.composing = !ev.Finished
			if ev.Finished && in.rebased != nil {
				// The value composesRebased kept back goes now.
				t.markResolve(n)
			}
			if ev.Finished && wasComposing && in.composedSize {
				// Re-report the settled content size once a composition ends,
				// even when the committed or cancelled text measures the same
				// as the composition did.
				t.markResolve(n)
			}
			c := Composition{
				Composing:    !ev.Finished,
				Text:         ev.Text,
				Selection:    ev.CompositionSelection,
				HasSelection: ev.HasCompositionSelection,
				Clauses:      ev.Clauses,
			}
			if ev.Finished {
				c.Text, c.Selection, c.HasSelection, c.Clauses = "", TextRange{}, false, nil
			} else if c.HasSelection {
				n16 := driver.UTF16Len(c.Text)
				start := min(max(c.Selection.Start, 0), n16)
				end := min(max(c.Selection.End, 0), n16)
				if start > end {
					start, end = end, start
				}
				c.Selection = TextRange{Start: start, End: end}
			}
			if in.suggest != nil || in.composition != nil {
				t.within(n.owner, func() {
					if s := in.suggest; s != nil {
						s.compose(c.Composing)
					}
					if in.composition != nil {
						in.composition(c)
					}
				})
			}
		}
	case driver.EventCaretMove:
		if in := n.input; in != nil && in.caret != nil {
			b := Bounds{Origin: ev.Point, Size: ev.Size}
			page := b
			o := t.surfaceBounds(n).Origin
			page.Origin = Point{X: o.X + b.Origin.X, Y: o.Y + b.Origin.Y}
			e := CaretEvent{Frame: b, Page: page}
			t.within(n.owner, func() {
				if s := in.suggest; s != nil {
					s.caretMoved(e)
				}
				in.caret(e)
			})
		}
	case driver.EventPaste:
		if in := n.input; in != nil && in.paste != nil {
			if p, ok := ev.Data.(*PasteEvent); ok {
				t.within(n.owner, func() { in.paste(*p) })
			}
		}
	case driver.EventEditAction:
		if in := n.input; in != nil && in.editAction != nil {
			t.activated = n.owner
			fn := in.editAction
			act := EditAction(ev.Count)
			t.within(n.owner, func() { fn(act) })
		}
	case driver.EventTextCommand:
		if in := n.input; in != nil && in.textCommand != nil {
			t.activated = n.owner
			fn := in.textCommand
			cmd := ev.Text
			t.within(n.owner, func() { fn(cmd) })
		}
	case driver.EventCaretDrag:
		if in := n.input; in != nil && in.caretDrag != nil {
			t.activated = n.owner
			fn := in.caretDrag
			d := CaretDrag{Phase: ev.Phase, Offset: ev.Point}
			t.within(n.owner, func() { fn(d) })
		}
	case driver.EventPan:
		if devtools.Available && t.devDrawn != nil {
			t.devDrawnGesture(ev)
		}
		if ev.Phase == GestureBegan {
			t.panActivated(n)
		}
		if h.pan != nil {
			if ev.Phase == GestureBegan {
				t.setState(n, statePressed, false) // the pan took the press
			}
			t.within(n.owner, func() {
				h.pan(PanEvent{Phase: ev.Phase, Translation: ev.Point, Velocity: ev.Velocity, Position: ev.Position, PagePosition: ev.PagePosition, ScreenPosition: ev.ScreenPosition, Values: ev.Values, Pointer: ev.Pointer})
			})
		}
		if ev.Phase == GestureEnded || ev.Phase == GestureCancelled {
			t.panFinished(n, ev.Phase)
		}
	case driver.EventPinch, driver.EventRotation:
		if devtools.Available && t.devDrawn != nil {
			t.devDrawnGesture(ev)
		}
		fn := h.pinch
		if ev.Kind == driver.EventRotation {
			fn = h.rotation
		}
		if fn != nil {
			t.within(n.owner, func() {
				fn(GestureEvent{Phase: ev.Phase, Value: ev.Value, Velocity: float32(ev.Velocity.X), Position: ev.Point})
			})
		}
	case driver.EventWheel:
		t.wheel(n, ev)
	case driver.EventContextMenu:
		t.dispatchContextMenu(n, ev)
	case driver.EventPressOutside:
		if n.hoist != nil && t.overlayOps != nil {
			t.overlayOps.pressOutside(t, n, ev.Point)
		}
	case driver.EventGPU:
		if n.gpu != nil && n.gpu.onEvent != nil && !n.gpu.surf.disposed {
			t.within(n.owner, func() { n.gpu.onEvent(ev.Data) })
		}
	case driver.EventFileDragEnter:
		call(h.fileEnter)
	case driver.EventFileDragLeave:
		call(h.fileLeave)
	case driver.EventFileDrop:
		if h.fileDrop != nil && !n.labelProps().Disabled {
			t.within(n.owner, func() { h.fileDrop(ev.URIs) })
		}
	case driver.EventDragFilesEnd:
		if h.dragFilesEnd != nil {
			end := h.dragFilesEnd
			t.within(n.owner, func() { end(DragOperation(ev.Index)) })
		}
	case driver.EventValueDragEnter:
		if h.valueEnter != nil && !n.labelProps().Disabled {
			dropEv := t.valueDropEvent(ev, true)
			t.within(n.owner, func() { h.valueEnter(dropEv) })
		}
	case driver.EventValueDragMove:
		if h.valueMove != nil && !n.labelProps().Disabled {
			dropEv := t.valueDropEvent(ev, true)
			t.within(n.owner, func() { h.valueMove(dropEv) })
		}
	case driver.EventValueDragLeave:
		if h.valueLeave != nil {
			dropEv := t.valueDropEvent(ev, false)
			t.within(n.owner, func() { h.valueLeave(dropEv) })
		}
	case driver.EventValueDrop:
		if h.valueDrop != nil && !n.labelProps().Disabled {
			dropEv := t.valueDropEvent(ev, true)
			t.within(n.owner, func() { h.valueDrop(dropEv) })
		}
	case driver.EventLoadStart:
		call(h.loadStart)
	case driver.EventLoadEnd:
		call(h.loadEnd)
	case driver.EventProgress:
		t.rt.sawNonVideoProgress = true
		if h.progress != nil {
			t.within(n.owner, func() { h.progress(ev.Loaded, ev.Total) })
		}
	case driver.EventLoad:
		if h.load != nil {
			t.within(n.owner, func() { h.load(ev.Size) })
		}
	case driver.EventError:
		if h.loadError != nil {
			t.within(n.owner, func() { h.loadError(errors.New(ev.Text)) })
		}
	case driver.EventScrollDragStart, driver.EventScrollDragEnd, driver.EventMomentumStart, driver.EventMomentumEnd,
		driver.EventScrollEnd, driver.EventRefresh:
		if n.scroll != nil && ev.Kind == driver.EventScrollEnd {
			sc := n.scroll
			if sc.appDragging {
				// An app-owned drag (BeginScrollDrag, e.g. base.Scrollbar) drives
				// the scroll view with instant ScrollTo calls while the thumb is
				// held; suppress platform scroll-end reports until EndScrollDrag.
				return
			}
			if sc.hasAppDragEnd {
				diff := int32(ev.Count - sc.appDragEndSeq)
				if diff >= 0 {
					sc.hasAppDragEnd = false
				}
				if diff <= 0 {
					// Suppress the deferred platform scroll-end from an instant
					// ScrollTo issued just before EndScrollDrag (e.g. Escape).
					return
				}
			}
		}
		if devtools.Available && t.record != nil && ev.Kind == driver.EventScrollEnd {
			t.devFlushScrolls()
		}
		if n.scroll != nil {
			t.flushPendingScrollForPhase(n, ev.Kind)
			t.invalidatePageOrigins()
			t.scrolled(n, ev)
			if devtools.Available && t.devDrawn != nil && ev.Kind == driver.EventScrollEnd {
				t.devDrawnScrollEnd(n)
			}
			t.dispatchScroll(n, ev)
		}
	case driver.EventKeyScroll:
		if n.scroll != nil {
			t.keyScrolled(n, driver.KeyMove{Kind: ev.Index, Delta: ev.Value}, ev.Finished)
		}
	case driver.EventVirtualScroll:
		if n.scroll != nil {
			t.dispatchScroll(n, ev)
		}
	case driver.EventScroll:
		if devtools.Available && t.record != nil && n.scroll != nil {
			t.devRecordScroll(n, ev.Point)
		}
		if n.scroll != nil {
			t.invalidatePageOrigins()
			if ev.Value > 0 {
				n.scroll.zoom = ev.Value
			}
			t.scrolled(n, ev)
			if devtools.Available && t.devDrawn != nil {
				t.devDrawnScroll(n, ev.Point)
			}
			if t.overlayOps != nil {
				t.overlayOps.followAnchoredOverlays(t)
			}
			if t.auditRead != nil && t.auditRead() {
				t.framesMoved, t.changed = true, true
			}
			if len(t.watches) > 0 || len(t.boundsWatches) > 0 {
				t.changed = true
			}
		} else if in := n.input; in != nil && in.config.Multiline {
			in.scroll.Report(ev.Point, ev.Count)
			if in.value != "" && ev.Size.Height > 0 {
				in.platformScroll = ev.Size
			}
			if len(t.watches) > 0 || len(t.boundsWatches) > 0 {
				t.changed = true
			}
			if in.onScroll != nil {
				in.reportHandOn = false
				e := t.inputScrollEvent(n, ev.Point)
				t.within(n.owner, func() { in.onScroll(e) })
			}
		}
		if h.scroll != nil {
			if n.scroll != nil {
				t.reportScroll(n, ev.Point)
			} else {
				t.within(n.owner, func() { h.scroll(ev.Point) })
			}
		}
	}
}

// textSpan returns the node of span sp, no attachment, showing content
// styled style.
func appendTextSpan(dst []spanNode, sp *Span, content string, cls *spanClasses) []spanNode {
	return appendTextSpanWithStyle(dst, sp, content, &sp.Style, cls)
}

func appendTextSpanWithStyle(dst []spanNode, sp *Span, content string, style *Style, cls *spanClasses) []spanNode {
	idx := len(dst)
	dst = append(dst, spanNode{
		content:     content,
		testID:      sp.TestID,
		press:       sp.OnPress,
		long:        sp.OnLongPress,
		contextMenu: sp.OnContextMenu,
		iosMenu:     sp.IOS.ContextMenu,
		enter:       sp.OnMouseEnter,
		leave:       sp.OnMouseLeave,
		tip:         sp.Tooltip,
		cls:         cls,
	})
	dst[idx].style = *style
	return dst
}

func (tn *textNode) hasSpanContextMenu() bool {
	if tn == nil {
		return false
	}
	for i := range tn.spans {
		if tn.spans[i].attach == nil && tn.spans[i].contextMenu != nil {
			return true
		}
	}
	return false
}

// spanMouse is where the mouse is on the spans of a text.
type spanMouse struct {
	// hovered is the index of the span the mouse is on plus one, 0 while
	// it is on none, and leave what that span took as its OnMouseLeave
	// then, which hears the mouse leave it whatever spans replaced it
	// since.
	hovered int
	leave   func(MouseEvent)
	// tip shows the spans' tooltips, made for the first.
	tip *spanTooltip
}

// followsMouse reports whether the span hears the mouse on its
// characters: for its hover style, its handlers or its tooltip.
func (sp *spanNode) followsMouse() bool {
	return sp.attach == nil && (sp.style.Hover != nil || sp.enter != nil || sp.leave != nil || sp.tip != nil)
}

// listenForSpan has text n listen to what span sp takes: its presses,
// which come with the offset of the span, and the mouse on it, which n
// follows itself (hoverSpan), with the tooltip host its tooltip needs.
func (t *Tree) listenForSpan(cx *Scope, n *node, sp *spanNode) {
	changed := false
	if sp.press != nil && n.h.press == nil {
		n.ownHandlers().press = func(PressEvent) {}
		changed = true
	}
	if sp.long != nil && n.h.longPress == nil {
		n.ownHandlers().longPress = func(PressEvent) {}
		changed = true
	}
	if sp.followsMouse() {
		if n.h.mouseMove == nil {
			h := n.ownHandlers()
			h.mouseMove, h.mouseLeave = func(MouseEvent) {}, func(MouseEvent) {}
			changed = true
		}
		m := n.text.mouse
		if m == nil {
			m = &spanMouse{}
			n.text.mouse = m
		}
		if sp.tip != nil && m.tip == nil {
			m.tip = t.mountSpanTooltip(cx, n)
			changed = true
		}
	}
	if changed && n.created {
		t.mark(n)
	}
}

// hoverSpan moves the mouse of text n onto the span under ev's point, or
// off its spans when off is set: the span it leaves and the one it
// enters restyle and hear it, and the tooltip follows.
func (t *Tree) hoverSpan(n *node, ev driver.Event, off bool) {
	tn, m := n.text, n.text.mouse
	if m == nil {
		return
	}
	k, line := -1, Bounds{}
	if !off {
		k, line = tn.spanUnder(ev.Point)
	}
	if k+1 == m.hovered {
		return
	}
	restyle := func(i int) {
		if i >= 0 && i < len(tn.spans) && tn.spans[i].style.Hover != nil {
			tn.stale = true
			t.markResolve(n)
		}
	}
	e := mouseOf(ev)
	restyle(m.hovered - 1)
	leave := m.leave
	m.hovered, m.leave = k+1, nil
	if m.tip != nil {
		m.tip.hide()
	}
	if leave != nil {
		t.within(n.owner, func() { leave(e) })
	}
	if k < 0 || k >= len(tn.spans) {
		return
	}
	sp := &tn.spans[k]
	restyle(k)
	m.leave = sp.leave
	if enter := sp.enter; enter != nil {
		t.within(n.owner, func() { enter(e) })
	}
	if sp.tip != nil && m.tip != nil {
		b := t.surfaceBounds(n)
		line.Origin.X += b.Origin.X
		line.Origin.Y += b.Origin.Y
		m.tip.show(sp.tip, line)
	}
}

// spanTip returns the tooltip host of the text's spans, nil without
// one or without a text.
func (tn *textNode) spanTip() *spanTooltip {
	if tn == nil || tn.mouse == nil {
		return nil
	}
	return tn.mouse.tip
}

// spanUnder returns the index of the span following the mouse whose
// characters lie under p, a point in the text's view, with the box of
// the line of it there, in the view; -1 off them.
func (tn *textNode) spanUnder(p Point) (int, Bounds) {
	if tn.layout == nil {
		return -1, Bounds{}
	}
	p.X -= tn.shownBox.Origin.X
	p.Y -= tn.shownBox.Origin.Y
	text := tn.text.Text
	// The caret nearest p stands at either edge of the character under it.
	at := driver.UTF16Offset(text, driver.HitTest(tn.layout, p).Offset)
	end := 0
	for k := range tn.spans {
		sp := &tn.spans[k]
		start := end
		end = sp.end
		if sp.hidden || at < start || at > end || !sp.followsMouse() {
			continue
		}
		for _, b := range driver.RangeRects(tn.layout, driver.UTF16Units(text, start), driver.UTF16Units(text, end), nil) {
			if b.Contains(p) {
				b.Origin.X += tn.shownBox.Origin.X
				b.Origin.Y += tn.shownBox.Origin.Y
				return k, b
			}
		}
	}
	return -1, Bounds{}
}

// spanAt returns the span holding byte offset i of the text.
func (tn *textNode) spanAt(i int) *spanNode {
	if i < 0 {
		return nil
	}
	for k := range tn.spans {
		sp := &tn.spans[k]
		if i < sp.end {
			if sp.hidden {
				return nil
			}
			return sp
		}
	}
	return nil
}

// HitTest returns the innermost pressable view along the frontmost reachable
// pointer path at p in surface points, for platforms that draw their own views.
func (t *Tree) HitTest(p Point) NodeID {
	id, _ := t.pressHit(p)
	return id
}

// KeyDown dispatches EventKeyDown ev to its view's OnKeyDown, as Dispatch does, and reports whether the handler consumed the key, for the platform that waits to know whether the keymap and the view still take it (Engine.DispatchKeyDown).
func (t *Tree) KeyDown(ev driver.Event) bool {
	if devtools.Available {
		if f := t.follower; f != nil {
			f.Event(ev)
		}
	}
	return t.keyDown(ev)
}

// Wheel runs OnWheel of view ev.ID for EventWheel ev, as Dispatch does, and reports whether it used the event, for a platform that passes a declined one on to the scroll views around the view (engine.Engine.DispatchWheel). A view gone or without OnWheel declines it.
func (t *Tree) Wheel(ev driver.Event) bool {
	if devtools.Available {
		if f := t.follower; f != nil {
			f.Event(ev)
		}
	}
	n := t.node(ev.ID)
	if n == nil || t.inInactiveScreen(n) {
		return false
	}
	return t.wheel(n, ev)
}

// wheel runs n's OnWheel for EventWheel ev and reports whether it used it.
func (t *Tree) wheel(n *node, ev driver.Event) bool {
	fn := n.h.wheel
	if fn == nil {
		return false
	}
	e := WheelEvent{Position: ev.Point, Delta: ev.Delta, Modifiers: ev.Modifiers, Touchpad: ev.Precise, Phase: ev.Phase, Velocity: ev.Velocity}
	return t.within2(n, func() bool { return fn(e) })
}

// dispatchContextMenu delivers EventContextMenu ev to n (checking any hit span
// first), or a key's to the nearest view around it that listens, and, whenever a
// handler calls ContextMenuEvent.Decline, continues out
// through enabled enclosing views with OnContextMenu up to any hoist boundary.
func (t *Tree) dispatchContextMenu(n *node, ev driver.Event) {
	var anchor Bounds
	if in := n.input; in != nil {
		in.edits = EditAction(ev.Count)
		anchor = inputContextMenuAnchor(t.surfaceBounds(n), ev.Page, ev.Bounds)
	}
	if n.disabledInTree() {
		return
	}
	if ev.Keyboard {
		// The menu's focus shows, whatever gave n its own.
		t.inputModality(driver.ModalityKeyboard)
		if n.input == nil {
			n, ev.Page, anchor = t.keyContextMenu(n, ev.Bounds)
			ev.Point, ev.Index = n.surfacePoint(ev.Page), -1
			if n.disabledInTree() {
				return
			}
		}
	}
	declined := false
	if tn := n.text; tn != nil && len(tn.spans) > 0 {
		if sp := tn.spanAt(ev.Index); sp != nil && sp.contextMenu != nil {
			e := contextMenuOf(ev, ev.Point, Bounds{}, &declined)
			t.within(n.owner, func() { sp.contextMenu(e) })
			if !declined {
				return
			}
			if !n.alive() || n.disabledInTree() {
				return
			}
		}
	}
	if fn := n.h.contextMenu; fn != nil {
		declined = false
		e := contextMenuOf(ev, ev.Point, anchor, &declined)
		t.within(n.owner, func() { fn(e) })
		if !declined {
			return
		}
	} else if !declined && !ev.Keyboard {
		return
	}
	if n.hoist != nil {
		return
	}
	for p := n.nativeParent(); p != nil; p = p.nativeParent() {
		if !p.alive() {
			return
		}
		if !p.disabledInTree() && p.h.contextMenu != nil {
			declined = false
			e := contextMenuOf(ev, p.surfacePoint(ev.Page), anchor, &declined)
			fn := p.h.contextMenu
			t.within(p.owner, func() { fn(e) })
			if !declined {
				return
			}
		}
		if p.hoist != nil {
			return
		}
	}
}

func (t *Tree) keyDown(ev driver.Event) bool {
	if !ev.Repeat {
		t.holdKey(ev.Text, ev.KeyCode, 1)
	}
	t.observeKeyCode(ev.KeyCode, ev.Text)
	n := t.node(ev.ID)
	if n != nil && t.inInactiveScreen(n) {
		return false
	}
	if n != nil && n.kind == driver.KindInput {
		return t.passKeyDown(n, ev)
	}
	if n == nil || n.h.keyDown == nil {
		return false
	}
	fn, e := n.h.keyDown, KeyEvent{Key: ev.Text, Code: ev.KeyCode, Modifiers: ev.Modifiers, Repeat: ev.Repeat, IsComposing: ev.Composing}
	return t.within2(n, func() bool { return fn(e) })
}

// passKeyDown offers a key that focused input n passes on
// (driver.InputPassesKey) to the views around it that hear keys, from the
// nearest out, until one's OnKeyDown consumes it, and reports whether one
// did. Those it reaches hear the key come up (passKeyUp).
func (t *Tree) passKeyDown(n *node, ev driver.Event) bool {
	multiline := n.input != nil && n.input.config.Multiline
	if !driver.InputPassesKey(ev.Text, ev.Modifiers, multiline, ev.Composing) {
		return false
	}
	e := KeyEvent{Key: ev.Text, Code: ev.KeyCode, Modifiers: ev.Modifiers, Repeat: ev.Repeat, IsComposing: ev.Composing}
	var heard []*node
	consumed := false
	for p := n.parent; p != nil && !consumed; p = p.parent {
		if !p.alive() || p.h.keyDown == nil && p.h.keyUp == nil {
			continue
		}
		heard = append(heard, p)
		if fn := p.h.keyDown; fn != nil {
			consumed = t.within2(p, func() bool { return fn(e) })
		}
	}
	if !ev.Repeat {
		if t.passedKeys == nil {
			t.passedKeys = map[string][]*node{}
		}
		t.passedKeys[ev.Text] = heard
	}
	return consumed
}

// passKeyUp runs OnKeyUp of the views around an input that heard key go
// down (passKeyDown).
func (t *Tree) passKeyUp(ev driver.Event) {
	heard := t.passedKeys[ev.Text]
	delete(t.passedKeys, ev.Text)
	e := KeyEvent{Key: ev.Text, Code: ev.KeyCode, Modifiers: ev.Modifiers, IsComposing: ev.Composing}
	for _, p := range heard {
		if fn := p.h.keyUp; fn != nil && p.alive() {
			t.within(p.owner, func() { fn(e) })
		}
	}
}

// keyUp counts EventKeyUp ev's key as up and runs OnKeyUp of the view its down went to, a view gone or ID 0 hearing nothing.
func (t *Tree) keyUp(ev driver.Event) {
	t.holdKey(ev.Text, ev.KeyCode, -1)
	n := t.node(ev.ID)
	if n != nil && t.inInactiveScreen(n) {
		return
	}
	if n != nil && n.kind == driver.KindInput {
		t.passKeyUp(ev)
		return
	}
	if n == nil || n.h.keyUp == nil {
		return
	}
	fn, e := n.h.keyUp, KeyEvent{Key: ev.Text, Code: ev.KeyCode, Modifiers: ev.Modifiers, IsComposing: ev.Composing}
	t.within(n.owner, func() { fn(e) })
}

// mouseButton records ev's button going down or coming up and runs OnMouseDown or OnMouseUp of view ev.ID, a view gone or ID 0 hearing nothing.
func (t *Tree) valueDropEvent(ev driver.Event, includePayload bool) ValueDropEvent {
	out := ValueDropEvent{
		Type:         ev.Text,
		Position:     ev.Point,
		PagePosition: ev.Page,
	}
	if p, ok := ev.Data.(*driver.ValueDragPayload); ok && p != nil {
		out.SessionID = DragSessionID(p.SessionID)
		out.Actions = DragActions(p.Actions)
		out.Operation = DragOperation(p.Operation)
		if includePayload {
			if len(p.Data) > 0 {
				out.Data = bytes.Clone(p.Data)
			}
			if out.SessionID != 0 {
				if sess := t.rt.dragSessions[out.SessionID]; sess != nil {
					out.Value = sess.value
					if out.Data == nil && len(sess.data) > 0 {
						out.Data = bytes.Clone(sess.data)
					}
					if out.Actions == 0 {
						out.Actions = sess.actions
					}
				}
			}
		}
	} else if includePayload {
		if b, ok := ev.Data.([]byte); ok && len(b) > 0 {
			out.Data = bytes.Clone(b)
		}
	}
	return out
}

func (t *Tree) mouseButton(ev driver.Event, down bool) {
	t.holdMouseButton(ev.Button, down)
	n := t.node(ev.ID)
	if n == nil || t.inInactiveScreen(n) {
		return
	}
	t.activated = n.owner
	fn := n.h.mouseUp
	if down {
		fn = n.h.mouseDown
	}
	if fn == nil {
		return
	}
	e := mouseButtonOf(ev, down)
	t.within(n.owner, func() { fn(e) })
}

// PressAt dispatches ev as a press on the nearest pressable or input view
// along the frontmost reachable pointer path at ev.Page, in surface points,
// with its Point in that view.
func (t *Tree) PressAt(ev driver.Event) {
	if id, local := t.pressHit(ev.Page); id != 0 {
		ev.Kind, ev.ID, ev.Point = driver.EventPress, id, local
		t.Dispatch(ev)
	}
}

// pressHit resolves the frontmost reachable leaf at p and walks up its native
// ancestor chain for the nearest pressable or input target, respecting
// PointerEvents, opacity, sibling occlusion, and modal/hoist boundaries.
func (t *Tree) pressHit(p Point) (NodeID, Point) {
	if t.view == nil {
		return 0, Point{}
	}
	for n := t.hitLeafAt(p); n != nil; n = n.nativeParent() {
		if !t.labelActive(n) {
			return 0, Point{}
		}
		if n.props.PointerEvents != PointerEventsBoxNone && (n.h.press != nil || n.kind == driver.KindInput) {
			return n.id, n.surfacePoint(p)
		}
		if n.hoist != nil {
			return 0, Point{}
		}
	}
	return 0, Point{}
}

// hitWith returns the innermost view at p in n's parent that ok accepts,
// and p in it.
func hitWith(n *node, p Point, ok func(*node) bool) (NodeID, Point) {
	local, mapped := driver.IntoView(n.frame, n.pointerMatrix(), p)
	if !mapped {
		return 0, Point{}
	}
	self, inside := driver.ReachView(n.frame.Size, n.props, n.sent.overflow, n.sent.transformed, n.sent.viewStyle.ClipPath(), local)
	if n.style.Display == DisplayNone || n.style.Visibility == VisibilityHidden || n.hidden ||
		(n.kind != driver.KindModal && n.sent.viewStyle != nil && n.sent.viewStyle.Opacity <= 0) ||
		!self && !inside || (n.attach != nil && n.attach.cut) {
		return 0, Point{}
	}
	at := local
	if n.scroll != nil {
		local.X += n.scroll.Offset.X
		local.Y += n.scroll.Offset.Y
	}
	if inside {
		kids := n.nativeChildren()
		for _, kid := range slices.Backward(kids) {
			if id, in := hitWith(kid, local, ok); id != 0 {
				return id, in
			}
		}
	}
	if self && ok(n) {
		return n.id, at
	}
	return 0, Point{}
}

// command queues a command item for n after the next commit's changes.
func (t *Tree) command(kind driver.ItemKind, n *node) {
	if kind == driver.ItemFocus {
		t.focusAsked = n
	}
	t.commands = append(t.commands, driver.MountItem{Kind: kind, ID: n.id})
	t.changed = true
}

// outOfFlow drops what n's parent cached of its native children while n was made, before it was marked as an attachment or a header view: styling it, as peer classes and its parent's spacing do, may already have read them.
func outOfFlow(n *node) {
	if p := n.nativeParent(); p != nil {
		p.invalidateFlat()
	}
}

// verticalFlowContainer reports whether native layout container p lays flow children out top to bottom in a single column, where height-estimated placeholder rows match the positions real rows take.
func verticalFlowContainer(p *node) bool {
	if p == nil || p.style == nil {
		return false
	}
	if p.scroll != nil && p.scroll.config.Horizontal {
		return false
	}
	s := p.style
	if s.Display == DisplayGrid {
		return false
	}
	if s.Display == DisplayBlock {
		return true
	}
	if s.Wrap == Wrap || s.Wrap == WrapReverse {
		return false
	}
	d := s.Direction
	if d == 0 && s.RowByDefault {
		return false
	}
	return d == 0 || d == Column
}

// verticalFlowParent reports whether n's layout parent lays flow children out top to bottom in a single column, where height-estimated placeholder rows match the positions real rows take.
func (n *node) verticalFlowParent() bool {
	return verticalFlowContainer(n.nativeParent())
}

// verticalFlowChildren reports whether n (a region or native container) places its children inside a single-column vertical flow container.
func (n *node) verticalFlowChildren() bool {
	if n == nil || n.deleted {
		return false
	}
	if n.kind != 0 {
		return verticalFlowContainer(n)
	}
	return verticalFlowContainer(n.nativeParent())
}

// rowOutOfFlow reports whether a built row places any direct native child out of normal flow, where vertical in-flow placeholder height estimates cannot match the row's real position.
func (n *node) rowOutOfFlow() bool {
	if n == nil || n.deleted {
		return false
	}
	if n.kind != 0 {
		return n.style != nil && (n.style.Position == Absolute || n.style.Position == Fixed)
	}
	for _, k := range n.flatChildren() {
		if !k.deleted && k.kind != 0 && k.style != nil && (k.style.Position == Absolute || k.style.Position == Fixed) {
			return true
		}
	}
	return false
}

// hasOutOfFlowRow reports whether any built row in region n places direct native children out of normal flow.
func (n *node) hasOutOfFlowRow() bool {
	for _, c := range n.children {
		if !c.deleted && c.placeholderRow() == nil && c.rowOutOfFlow() {
			return true
		}
	}
	return false
}

// flatChildren returns the views laid out as n's children: its children
// and those of its regions, without the overlays and modals it hoists.
func (n *node) flatChildren() []*node {
	if n.flags&flagFlatDirty != 0 || n.flat == nil {
		if len(n.children) == 0 {
			if n.flags&flagFlatOwned != 0 {
				clear(n.flat)
				n.flat = nil
				n.flags &^= flagFlatOwned
			} else {
				n.flat = nil
			}
			n.flags &^= flagFlatDirty
			return nil
		}
		plain := true
		for _, c := range n.children {
			if c.kind == 0 || c.headerView || c.inputBar ||
				(c.nodeExtra != &zeroExtra && (c.hoist != nil || c.attach != nil || c.accessory != nil || c.pip != nil)) {
				plain = false
				break
			}
		}
		if plain {
			if n.flags&flagFlatOwned != 0 {
				clear(n.flat)
				n.flags &^= flagFlatOwned
			}
			n.flat = n.children
			n.flags &^= flagFlatDirty
			return n.flat
		}
		var old []*node
		if n.flags&flagFlatOwned != 0 {
			old = n.flat
		}
		buf := old[:0]
		if cap(buf) == 0 {
			if total := nativeCount(n.children); total > 0 {
				buf = make([]*node, 0, total)
			}
		}
		out := appendNative(buf, n.children)
		if len(out) < len(old) {
			clear(old[len(out):])
		}
		n.flat = out
		n.flags = (n.flags | flagFlatOwned) &^ flagFlatDirty
	}
	return n.flat
}

func nativeCount(children []*node) int {
	total := 0
	for _, c := range children {
		switch {
		case c.kind == 0:
			total += nativeCount(c.children)
		case (c.nodeExtra == &zeroExtra || (c.hoist == nil && c.attach == nil && c.accessory == nil && c.pip == nil)) && !c.headerView && !c.inputBar:
			total++
		}
	}
	return total
}

func appendNative(out []*node, children []*node) []*node {
	for _, c := range children {
		switch {
		case c.kind == 0:
			out = appendNative(out, c.children)
		case (c.nodeExtra == &zeroExtra || (c.hoist == nil && c.attach == nil && c.accessory == nil && c.pip == nil)) && !c.headerView && !c.inputBar:
			out = append(out, c)
		}
	}
	return out
}

// nativeChildren returns n's native children: the views it lays out, a
// text's attachments, a multiline input's scrollbar host, then the overlays and modals it hosts, last on top.
func (n *node) nativeChildren() []*node {
	return n.nativeChildrenWith(true)
}

// treeChildren returns n's native children in the tree's order, which Tab and screen readers follow: not the order a ZIndex stacks them in, and a list's in the order they read in (inTreeOrder), whichever order they were made in.
func (n *node) treeChildren() []*node {
	kids := n.nativeChildrenWith(false)
	if n.list != nil {
		return n.list.inTreeOrder(kids)
	}
	return kids
}

func (n *node) nativeChildrenWith(mayStack bool) []*node {
	attached := n.text != nil && n.text.attachments > 0
	inputBar := n.input != nil && n.input.barHost != nil && !n.input.barHost.deleted
	flat := n.flatChildren()
	if mayStack {
		flat = stacked(flat)
	}
	if len(n.hosted) == 0 && !attached && !inputBar {
		return flat
	}
	out := append([]*node(nil), flat...)
	if attached {
		for _, sp := range n.text.spans {
			if sp.attach != nil {
				out = append(out, sp.attach)
			}
		}
	}
	if inputBar {
		out = append(out, n.input.barHost)
	}
	for _, h := range n.hosted {
		if !h.deleted {
			out = append(out, h)
		}
	}
	return out
}

// stackRank orders a view among its siblings: by ZIndex, a sticky view
// above the others of its ZIndex.
func (n *node) stackRank() (int, bool) {
	return n.style.ZIndex, n.style.Position == Sticky
}

// stacked returns kids in the order they stack, lowest first: by their
// stack ranks, the order they came in among equals. It returns kids
// itself when that is their order.
func stacked(kids []*node) []*node {
	if len(kids) <= 1 {
		return kids
	}
	sorted := true
	a, as := kids[0].stackRank()
	for i := 1; i < len(kids); i++ {
		b, bs := kids[i].stackRank()
		if !(a < b || a == b && (!as || bs)) {
			sorted = false
			break
		}
		a, as = b, bs
	}
	if sorted {
		return kids
	}
	out := slices.Clone(kids)
	slices.SortStableFunc(out, func(x, y *node) int {
		a, as := x.stackRank()
		b, bs := y.stackRank()
		if a != b {
			return cmp.Compare(a, b)
		}
		switch {
		case as == bs:
			return 0
		case as:
			return 1
		}
		return -1
	})
	return out
}

// takesPresses reports whether n's handlers hear presses.
func (n *node) takesPresses() bool {
	h := n.h
	return h.press != nil || h.longPress != nil || h.pressDown != nil || h.pressUp != nil || n.labelTarget() != nil
}

func (n *node) events() driver.EventMask {
	h, s := n.h, n.style
	if h == &noHandlers && n.cls == nil && n.nodeExtra == &zeroExtra &&
		!n.panning && !n.pinching && !n.rotating && !n.props.Focusable && n.props.DragFiles == nil &&
		n.kind != driver.KindInput && n.kind != driver.KindWeb && !n.text.hasSpanContextMenu() &&
		s.Group == "" && s.Hover == nil && s.Focus == nil && s.FocusVisible == nil && s.Active == nil {
		return 0
	}
	var m driver.EventMask
	bit := func(k driver.EventKind, on bool) {
		if on {
			m |= 1 << k
		}
	}
	// Groups, peers and relational selectors report the states other views follow. own is what n's classes read of n's states after matching; inherited is what selectors of views around n may read of it.
	var own, inherited uint16
	if c := n.cls; c != nil && c.related {
		own = c.list.watch
		inherited = c.watch &^ own
	}
	group := s.Group != ""
	peer := n.peerMarked()
	// Style tracking must not turn a plain view into a press target or Tab stop. Only a view with press handlers requests presses for its own, group or peer active styles, or for the pressed state a relational selector reads of it.
	watched := own | inherited
	pressStyled := (s.Active != nil || group || peer || watched&classPressed != 0) && n.takesPresses()
	bit(driver.EventPress, h.press != nil || n.labelTarget() != nil)
	bit(driver.EventLongPress, h.longPress != nil)
	// A press hides the tooltip of a view that takes presses.
	bit(driver.EventPressDown, h.pressDown != nil || pressStyled || (n.tip != nil || n.text.spanTip() != nil) && h.press != nil)
	bit(driver.EventPressUp, h.pressUp != nil || pressStyled)
	bit(driver.EventMouseEnter, h.mouseEnter != nil || s.Hover != nil || group || peer || n.tip != nil || watched&classHovered != 0)
	bit(driver.EventMouseLeave, h.mouseLeave != nil || s.Hover != nil || group || peer || n.tip != nil || watched&classHovered != 0)
	bit(driver.EventMouseMove, h.mouseMove != nil)
	// One bit says the view hears mouse buttons, going down and up: EventMouseUp has none.
	bit(driver.EventMouseDown, h.mouseDown != nil || h.mouseUp != nil)
	bit(driver.EventAuxClick, h.auxClick != nil && !n.props.Disabled)
	bit(driver.EventTouch, n.hearsTouches())
	bit(driver.EventViewDrag, n.drop != nil && n.drop.value != nil && !n.props.Disabled)
	// The focus of any view that can take it is reported, for the core's
	// own focus (focusReported).
	focusable := n.kind == driver.KindInput || n.kind == driver.KindWeb || n.takesPresses() || n.props.Focusable
	focusStyled := s.Focus != nil || s.FocusVisible != nil || peer || watched&(classFocused|classFocusVisible|classFocusWithin) != 0
	bit(driver.EventFocus, h.focus != nil || focusStyled || focusable)
	bit(driver.EventBlur, h.blur != nil || focusStyled || focusable)
	// One bit says the view hears keys, going down and up: EventKeyUp has none.
	bit(driver.EventKeyDown, h.keyDown != nil || h.keyUp != nil)
	bit(driver.EventSubmitEditing, h.submit != nil)
	bit(driver.EventScroll, h.scroll != nil)
	bit(driver.EventPressOutside, h.pressOutside != nil && (n.hoist == nil || !n.hoist.closing))
	bit(driver.EventContextMenu, h.contextMenu != nil || n.text.hasSpanContextMenu())
	bit(driver.EventLoadStart, h.loadStart != nil)
	bit(driver.EventProgress, h.progress != nil)
	bit(driver.EventLoad, h.load != nil)
	bit(driver.EventError, h.loadError != nil)
	bit(driver.EventLoadEnd, h.loadEnd != nil)
	bit(driver.EventChangeText, n.kind == driver.KindInput)
	bit(driver.EventSelectionChange, h.textSelection != nil)
	if in := n.input; in != nil {
		bit(driver.EventScroll, in.config.Multiline)
		bit(driver.EventSelectionChange, in.selection != nil)
		bit(driver.EventKeyPress, in.keyPress != nil)
		bit(driver.EventCompositionChange, in.composition != nil || in.contentSize != nil || in.valueFn != nil)
		bit(driver.EventCaretMove, in.caret != nil)
		bit(driver.EventPaste, in.paste != nil)
	}
	bit(driver.EventPan, n.panning)
	bit(driver.EventPinch, n.pinching)
	bit(driver.EventRotation, n.rotating)
	bit(driver.EventWheel, h.wheel != nil)
	bit(driver.EventFileDragEnter, h.fileEnter != nil)
	bit(driver.EventFileDragLeave, h.fileLeave != nil)
	bit(driver.EventFileDrop, h.fileDrop != nil)
	bit(driver.EventDragFilesEnd, n.props.DragFiles != nil)
	bit(driver.EventAccessibilityAction, h.action != nil || h.canvasAction != nil)
	if n.native != nil {
		bit(driver.EventNative, n.native.event != nil)
		bit(driver.EventNativeSize, true)
		bit(driver.EventError, n.native.onError != nil)
	}
	if n.shader != nil {
		bit(driver.EventError, n.shader.onError != nil)
	}
	if n.fx != nil {
		bit(driver.EventError, n.fx.onError != nil)
	}
	if n.web != nil {
		m |= n.web.events()
	}
	if n.pip != nil {
		bit(driver.EventNative, true)
	}
	if n.video != nil {
		m &^= maskOf(driver.EventLoadStart, driver.EventProgress, driver.EventLoad, driver.EventError)
		m |= n.video.events()
	}
	if n.scroll != nil {
		m |= n.scroll.events()
	}
	if n.list != nil && n.list.st.watchesScrollOwnership() {
		m |= maskOf(driver.EventScrollDragStart, driver.EventScrollDragEnd, driver.EventMomentumStart, driver.EventScrollEnd)
	}
	return m
}

func maskOf(kinds ...driver.EventKind) driver.EventMask {
	var m driver.EventMask
	for _, k := range kinds {
		m |= 1 << k
	}
	return m
}

// bindFocusable makes n a Tab stop while focusable, when set, returns true.
func (t *Tree) bindFocusable(cx *Scope, n *node, focusable func() bool) {
	if focusable == nil {
		return
	}
	p := n.ownProps()
	cx.renderEffect(func() {
		p.Focusable = focusable()
		p.NoFocus = !p.Focusable
		t.restyle(n)
	})
}
