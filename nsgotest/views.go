package nsgotest

import "github.com/nsgo-dev/nsgo/internal/driver"

// The types of the view model, which mirrors what the platforms mount.

// Shader is what a view's shader draws: its role, the program's lanes and
// the nodes that drive them, the pictures it reads and a transition's
// state.
type Shader struct {
	Role  ShaderRole
	WGSL  bool
	Lanes []float64
	// Images are what the program's image0At to image3At read, in order,
	// as the view was sent them: an image of Pixels carries the copy's
	// Version and Rect.
	Images             []driver.ImageSource
	Nodes              []ShaderNode
	Pictures           Pictures
	Overflow           float64
	Running, Backwards bool
}

type (
	// ShaderRole is what a shader draws: a fill, an effect, a transition,
	// the screen or a change of pages.
	ShaderRole = driver.ShaderRole
	// ShaderNode binds a lane of a shader's uniforms to an animated node.
	ShaderNode = driver.ShaderNode
	// Channel is what a shader lane reads of a node: its number or a
	// channel of its color.
	Channel = driver.Channel
	// Pictures is a set of the pictures a shader reads.
	Pictures = driver.Pictures
	// AnimatedProp is a view property an animated node drives.
	AnimatedProp = driver.AnimatedProp
	// SelectedRange is what one text of a selection area has selected, by its node and UTF-16 offsets, as Event.Ranges reports it.
	SelectedRange = driver.SelectedRange
	// EventKind is what a platform reports about a view.
	EventKind = driver.EventKind
	// EventMask is a set of event kinds.
	EventMask = driver.EventMask
	// ScrollEdge is a scroll view's edge effect at one of its sides: the
	// effect, how far its bars reach and the bars.
	ScrollEdge = driver.ScrollEdge
	// TextStyle is resolved text style: nothing in it is unset.
	TextStyle = driver.TextStyle
	// TextSpan styles a byte range of a text over its style.
	TextSpan = driver.TextSpan
	// TextBackground is what a span draws behind its characters.
	TextBackground = driver.TextBackground
	// VideoHeaders is the snapshot of a video's HTTP request headers.
	VideoHeaders = driver.VideoHeaders
	// GPUDeviceLostReason describes why a simulated GPU device was lost.
	GPUDeviceLostReason = driver.GPUDeviceLostReason
	// CustomCursor describes an image-based pointer cursor on desktops and the web.
	CustomCursor = driver.CustomCursor
	// WebSource is what a web view shows: a URL or HTML.
	WebSource = driver.WebSource
)

const (
	PropOpacity       = driver.PropOpacity
	PropTranslateX    = driver.PropTranslateX
	PropTranslateY    = driver.PropTranslateY
	PropScale         = driver.PropScale
	PropScaleX        = driver.PropScaleX
	PropScaleY        = driver.PropScaleY
	PropRotate        = driver.PropRotate
	PropBackground    = driver.PropBackground
	PropBorderColor   = driver.PropBorderColor
	PropShadowColor   = driver.PropShadowColor
	PropShadowRadius  = driver.PropShadowRadius
	PropShadowOpacity = driver.PropShadowOpacity
	PropTextColor     = driver.PropTextColor
	PropRotateX       = driver.PropRotateX
	PropRotateY       = driver.PropRotateY
	PropCount         = driver.PropCount
)

const (
	EventPress                 = driver.EventPress
	EventPressDown             = driver.EventPressDown
	EventPressUp               = driver.EventPressUp
	EventLongPress             = driver.EventLongPress
	EventMouseEnter            = driver.EventMouseEnter
	EventMouseLeave            = driver.EventMouseLeave
	EventMouseDown             = driver.EventMouseDown
	EventMouseUp               = driver.EventMouseUp
	EventFocus                 = driver.EventFocus
	EventBlur                  = driver.EventBlur
	EventChangeText            = driver.EventChangeText
	EventSubmitEditing         = driver.EventSubmitEditing
	EventScroll                = driver.EventScroll
	EventLoadStart             = driver.EventLoadStart
	EventProgress              = driver.EventProgress
	EventLoad                  = driver.EventLoad
	EventFirstFrame            = driver.EventFirstFrame
	EventError                 = driver.EventError
	EventLoadEnd               = driver.EventLoadEnd
	EventPressOutside          = driver.EventPressOutside
	EventBack                  = driver.EventBack
	EventBackStarted           = driver.EventBackStarted
	EventBackProgress          = driver.EventBackProgress
	EventBackCancelled         = driver.EventBackCancelled
	EventAlert                 = driver.EventAlert
	EventClipboard             = driver.EventClipboard
	EventContextMenu           = driver.EventContextMenu
	EventKey                   = driver.EventKey
	EventKeyDown               = driver.EventKeyDown
	EventKeyUp                 = driver.EventKeyUp
	EventPan                   = driver.EventPan
	EventPinch                 = driver.EventPinch
	EventWheel                 = driver.EventWheel
	EventRotation              = driver.EventRotation
	EventMenu                  = driver.EventMenu
	EventDockMenu              = driver.EventDockMenu
	EventMessage               = driver.EventMessage
	EventNavigationStateChange = driver.EventNavigationStateChange
	EventEnd                   = driver.EventEnd
	EventBuffer                = driver.EventBuffer
	EventFileDragEnter         = driver.EventFileDragEnter
	EventFileDragLeave         = driver.EventFileDragLeave
	EventFileDrop              = driver.EventFileDrop
	EventDragFilesEnd          = driver.EventDragFilesEnd
	EventValueDragEnter        = driver.EventValueDragEnter
	EventValueDragMove         = driver.EventValueDragMove
	EventValueDragLeave        = driver.EventValueDragLeave
	EventValueDrop             = driver.EventValueDrop
	EventDragSessionEnd        = driver.EventDragSessionEnd
	EventNative                = driver.EventNative
	EventNativeSize            = driver.EventNativeSize
	EventAnimation             = driver.EventAnimation
	EventScrollDragStart       = driver.EventScrollDragStart
	EventScrollDragEnd         = driver.EventScrollDragEnd
	EventMomentumStart         = driver.EventMomentumStart
	EventMomentumEnd           = driver.EventMomentumEnd
	EventRefresh               = driver.EventRefresh
	EventImageInfo             = driver.EventImageInfo
	EventSelectionChange       = driver.EventSelectionChange
	EventKeyPress              = driver.EventKeyPress
	EventCompositionChange     = driver.EventCompositionChange
	EventAccessibilityAction   = driver.EventAccessibilityAction
	EventRequestClose          = driver.EventRequestClose
	EventModalSize             = driver.EventModalSize
	EventModalShown            = driver.EventModalShown
	EventModalDismissed        = driver.EventModalDismissed
	EventScreenInsets          = driver.EventScreenInsets
	EventMouseMove             = driver.EventMouseMove
	EventTouch                 = driver.EventTouch
	EventCaretMove             = driver.EventCaretMove
	EventPaste                 = driver.EventPaste
	EventEditAction            = driver.EventEditAction
	EventSelectionAction       = driver.EventSelectionAction
	EventCaretDrag             = driver.EventCaretDrag
)

const (
	ShaderFill             = driver.ShaderFill
	ShaderEffect           = driver.ShaderEffect
	ShaderTransition       = driver.ShaderTransition
	ShaderScreen           = driver.ShaderScreen
	ShaderScreenTransition = driver.ShaderScreenTransition
	ShaderNav              = driver.ShaderNav
	PictureContent         = driver.PictureContent
	PictureBackdrop        = driver.PictureBackdrop
	PictureFrom            = driver.PictureFrom
	PictureTo              = driver.PictureTo
)

const (
	GPULostUnknown          = driver.GPULostUnknown
	GPULostReset            = driver.GPULostReset
	GPULostDestroyed        = driver.GPULostDestroyed
	GPULostOutOfMemory      = driver.GPULostOutOfMemory
	GPULostDeviceRemoved    = driver.GPULostDeviceRemoved
	GPULostContextLost      = driver.GPULostContextLost
	GPULostSurfaceDestroyed = driver.GPULostSurfaceDestroyed
)
