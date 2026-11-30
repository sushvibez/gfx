package gml

import (
	"strings"
	"unicode"
)

// Type and member metadata for strict validation (strict.go, roadmap
// UI-17). knownTypes is every element type the builder handles;
// TestStrictKnownTypesCoverBuilder keeps it in step with the type names
// the package's code compares against. typeMeta lists members for the
// types whose attributes are checked, Qt's names, each type naming its
// base; a known type without metadata is open.

// typeInfo is one type's members.
type typeInfo struct {
	base    string
	props   string // space-separated
	signals string
}

func (t *typeInfo) fill(m *members) {
	for depth := 0; t != nil && depth < 16; depth++ {
		if t.props == openMarker {
			m.open = true
		}
		for _, p := range strings.Fields(t.props) {
			m.props[p] = true
		}
		for _, s := range strings.Fields(t.signals) {
			m.signals[s] = true
		}
		if t.base == "" {
			return
		}
		t = typeMeta[t.base]
	}
}

// builtinType returns a known type's metadata (an open one for a known
// type without), or nil for an unknown name.
func builtinType(name string) *typeInfo {
	if name == "" || !unicode.IsUpper(rune(name[0])) {
		return nil // abstractButton: a shared base, not a type
	}
	if t, ok := typeMeta[name]; ok {
		return t
	}
	if knownTypes[name] {
		return &typeInfo{props: openMarker}
	}
	return nil
}

// openMarker in props makes a type open (strict.go's members.open).
const openMarker = "\x00open"

var knownTypes = setOf(`
Action ActionGroup AnchorAnimation AnchorChanges AngleDirection AnimatedImage ApplicationWindow AreaSeries
Bar3DSeries BarSeries BarSet Bars3D Behavior Binding Blend BorderImage Box BrightnessContrast BusyIndicator
Button ButtonGroup Canvas CaptureSession CheckBox ColorAnimation ColorField ColorOverlay Colorize Column
ColumnLayout ComboBox Component ConicalGradient Connections Container Control CumulativeDirection
CustomMaterial CustomParticle Cylinder DayOfWeekRow DefaultMaterial DelayButton DelegateChoice
DelegateChooser Desaturate Dial Dialog DialogButtonBox DirectionalBlur DirectionalLight Displace
DoubleValidator DragHandler Drawer DropArea DropShadow Emitter FastBlur FileDialog Flickable Flow
FocusScope FolderDialog FontLoader Frame FrameAnimation GammaAdjust GaussianBlur Glow Gradient
GradientStop GraphsView Grid GridLayout GridView GroupBox HorizontalHeaderView HoverHandler
HueSaturation Image ImageParticle InnerShadow Instantiator IntValidator Item ItemDelegate ItemParticle
ItemSelectionModel Label LevelAdjust LineSeries LinearGradient ListElement ListModel ListView Loader
Map MapCircle MapItemView MapPolygon MapPolyline MapQuickItem MaskedBlur MediaDevices MediaPlayer Menu
MenuBar MenuBarItem MenuItem MenuSeparator MeshInstance Model MonthGrid MouseArea MultiEffect Node
Node3D NumberAnimation NumberAnimator NumberField OpacityAnimator OpacityMask OrthographicCamera Page
PageIndicator Pane ParallelAnimation ParentChange ParticleSystem Path PathAngleArc PathArc
PathAttribute PathCubic PathLine PathMove PathPercent PathPolyline PathQuad PathSvg PathView
PauseAnimation PdfDocument PdfMultiPageView PdfPageView PdfScrollablePageView PerspectiveCamera
PinchHandler Plugin PluginParameter PointDirection PointHandler PointLight PointerHandler Popup
PrincipledMaterial ProgressBar PropertyAction PropertyAnimation PropertyChanges RadialBlur
RadialGradient RadioButton RangeSlider Rectangle RecursiveBlur RegExpValidator
RegularExpressionValidator Repeater Rotation RotationAnimation RotationAnimator RoundButton Row
RowLayout Scale ScaleAnimator Scatter3D Scatter3DSeries ScatterSeries Scene3D ScriptAction ScrollBar
ScrollIndicator ScrollView SequentialAnimation Settings ShaderEffect ShaderEffectSource Shape
ShapePath Shortcut Slider SmoothedAnimation Spacer Sphere SpinBox SplineSeries SplitView SpotLight
SpringAnimation StackLayout StackView StateChangeScript Surface3D Surface3DSeries SwipeDelegate
SwipeView Switch SystemPalette TabBar TabButton TableModel TableModelColumn TableView TapHandler
TargetDirection Text TextArea TextEdit TextField TextInput ThresholdMask Timer ToolBar ToolButton
ToolSeparator ToolTip TrailEmitter Translate TreeView Trigger Tumbler UniformAnimator VideoOutput View3D
Viewport3D WheelHandler Window XAnimator YAnimator ZoomBlur
QtObject State Transition
Age Attractor Friction Gravity GroupGoal PointAttractor SpriteGoal Turbulence Wander
` +
	// Read through the attribute that holds them, not dispatched by type
	// name: chart axes and themes, the 3D environment, media objects, 3D
	// data proxies, the Tumbler style's view.
	`ValueAxis BarCategoryAxis GraphsTheme SceneEnvironment AudioOutput Camera ImageCapture
ItemModelScatterDataProxy ItemModelSurfaceDataProxy ItemModelBarDataProxy TumblerView
`)

func setOf(s string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Fields(s) {
		m[f] = true
	}
	return m
}

// Shared member lists.
const (
	itemProps = `x y z width height implicitWidth implicitHeight visible opacity enabled clip
		rotation scale transformOrigin transform states state transitions anchors parent children
		childrenRect data resources focus activeFocus activeFocusOnTab antialiasing smooth layer
		baselineOffset containmentMask visibleChildren`
	controlProps = `padding leftPadding rightPadding topPadding bottomPadding horizontalPadding
		verticalPadding leftInset rightInset topInset bottomInset horizontalInset verticalInset spacing
		font locale mirrored hovered hoverEnabled focusPolicy focusReason visualFocus wheelEnabled
		background contentItem availableWidth availableHeight implicitBackgroundWidth
		implicitBackgroundHeight implicitContentWidth implicitContentHeight palette`
	textProps = `text color font horizontalAlignment verticalAlignment wrapMode elide
		maximumLineCount lineHeight lineHeightMode textFormat style styleColor fontSizeMode
		minimumPixelSize minimumPointSize leftPadding rightPadding topPadding bottomPadding padding
		contentWidth contentHeight paintedWidth paintedHeight lineCount truncated hoveredLink baseUrl
		renderType renderTypeQuality linkColor effectiveHorizontalAlignment advance`
	inputProps = `text color font horizontalAlignment verticalAlignment wrapMode readOnly
		selectByMouse selectedText selectionStart selectionEnd selectionColor selectedTextColor
		cursorPosition cursorVisible cursorDelegate cursorRectangle activeFocusOnPress persistentSelection
		contentWidth contentHeight length mouseSelectionMode overwriteMode preeditText canPaste canUndo
		canRedo renderType leftPadding rightPadding topPadding bottomPadding padding inputMethodHints
		inputMethodComposing effectiveHorizontalAlignment`
	positionerProps = `spacing add move populate padding leftPadding rightPadding topPadding
		bottomPadding layoutDirection effectiveLayoutDirection`
)

var typeMeta = map[string]*typeInfo{
	"QtObject": {props: `objectName`},
	"Item":     {base: "QtObject", props: itemProps},
	"Rectangle": {base: "Item", props: `color border gradient radius topLeftRadius topRightRadius
		bottomLeftRadius bottomRightRadius`},
	"Text": {base: "Item", props: textProps, signals: `linkActivated linkHovered lineLaidOut`},
	"Image": {base: "Item", props: `source fillMode sourceSize status progress asynchronous cache
		mipmap mirror mirrorVertically horizontalAlignment verticalAlignment paintedWidth paintedHeight
		autoTransform currentFrame frameCount retainWhileLoading sourceClipRect`},
	"MouseArea": {base: "Item", props: `acceptedButtons containsMouse containsPress cursorShape drag
		hoverEnabled mouseX mouseY pressAndHoldInterval pressed pressedButtons preventStealing
		propagateComposedEvents scrollGestureEnabled`,
		signals: `canceled clicked doubleClicked entered exited positionChanged pressAndHold pressed
		released wheel`},
	"Column":       {base: "Item", props: positionerProps, signals: `positioningComplete`},
	"Row":          {base: "Item", props: positionerProps, signals: `positioningComplete`},
	"Flow":         {base: "Item", props: positionerProps + ` flow`, signals: `positioningComplete`},
	"Grid":         {base: "Item", props: positionerProps + ` columns rows rowSpacing columnSpacing flow horizontalItemAlignment verticalItemAlignment effectiveHorizontalItemAlignment`, signals: `positioningComplete`},
	"RowLayout":    {base: "Item", props: `spacing layoutDirection uniformCellSizes`},
	"ColumnLayout": {base: "Item", props: `spacing layoutDirection uniformCellSizes`},
	"GridLayout": {base: "Item", props: `columns rows rowSpacing columnSpacing flow layoutDirection
		uniformCellHeights uniformCellWidths`},
	"Repeater": {base: "Item", props: `model delegate count`, signals: `itemAdded itemRemoved`},
	"Flickable": {base: "Item", props: `contentWidth contentHeight contentX contentY contentItem
		interactive boundsBehavior boundsMovement flickableDirection flickDeceleration
		maximumFlickVelocity pressDelay moving movingHorizontally movingVertically flicking
		flickingHorizontally flickingVertically dragging draggingHorizontally draggingVertically
		atXBeginning atXEnd atYBeginning atYEnd originX originY visibleArea leftMargin rightMargin
		topMargin bottomMargin pixelAligned synchronousDrag rebound horizontalVelocity verticalVelocity
		acceptedButtons`,
		signals: `movementStarted movementEnded flickStarted flickEnded dragStarted dragEnded`},
	"ListView": {base: "Flickable", props: `model delegate count currentIndex currentItem highlight
		highlightItem highlightFollowsCurrentItem highlightMoveDuration highlightMoveVelocity
		highlightRangeMode preferredHighlightBegin preferredHighlightEnd highlightResizeDuration
		highlightResizeVelocity orientation spacing section currentSection header footer headerItem
		footerItem headerPositioning footerPositioning cacheBuffer keyNavigationEnabled
		keyNavigationWraps snapMode reuseItems add addDisplaced remove removeDisplaced move
		moveDisplaced populate displaced layoutDirection verticalLayoutDirection
		effectiveLayoutDirection delegateModelAccess`},
	"Timer":      {base: "QtObject", props: `interval running repeat triggeredOnStart`, signals: `triggered`},
	"Control":    {base: "Item", props: controlProps},
	"Label":      {base: "Text", props: `background palette leftInset rightInset topInset bottomInset implicitBackgroundWidth implicitBackgroundHeight`},
	"Pane":       {base: "Control", props: `contentWidth contentHeight contentChildren contentData`},
	"Frame":      {base: "Pane"},
	"GroupBox":   {base: "Frame", props: `title label implicitLabelWidth implicitLabelHeight`},
	"Page":       {base: "Pane", props: `title header footer implicitHeaderWidth implicitHeaderHeight implicitFooterWidth implicitFooterHeight`},
	"ToolBar":    {base: "Pane", props: `position`},
	"ScrollView": {base: "Pane", props: `effectiveScrollBarWidth effectiveScrollBarHeight`},
	"abstractButton": {base: "Control", props: `text checkable checked autoExclusive autoRepeat
		autoRepeatDelay autoRepeatInterval down pressed display icon action indicator pressX pressY
		implicitIndicatorWidth implicitIndicatorHeight`,
		signals: `clicked pressed released toggled canceled doubleClicked pressAndHold`},
	"Button":       {base: "abstractButton", props: `flat highlighted`},
	"RoundButton":  {base: "Button", props: `radius`},
	"ToolButton":   {base: "Button"},
	"DelayButton":  {base: "abstractButton", props: `delay progress transition`, signals: `activated`},
	"CheckBox":     {base: "abstractButton", props: `checkState tristate nextCheckState`},
	"RadioButton":  {base: "abstractButton"},
	"Switch":       {base: "abstractButton", props: `position visualPosition`},
	"ItemDelegate": {base: "abstractButton", props: `highlighted`},
	"TabButton":    {base: "abstractButton"},
	"MenuItem":     {base: "abstractButton", props: `highlighted menu subMenu arrow`, signals: `triggered`},
	"Slider": {base: "Control", props: `from to value stepSize snapMode orientation live pressed
		position visualPosition handle touchDragThreshold implicitHandleWidth implicitHandleHeight
		horizontal vertical`, signals: `moved`},
	"ProgressBar":   {base: "Control", props: `from to value indeterminate position visualPosition`},
	"BusyIndicator": {base: "Control", props: `running`},
	"SpinBox": {base: "Control", props: `from to value stepSize editable live textFromValue
		valueFromText validator wrap up down displayText inputMethodHints inputMethodComposing`,
		signals: `valueModified`},
	"ComboBox": {base: "Control", props: `model textRole valueRole currentIndex currentText
		currentValue displayText count delegate indicator popup editable editText flat down pressed
		highlightedIndex acceptableInput validator inputMethodHints inputMethodComposing
		selectTextByMouse implicitContentWidthPolicy implicitIndicatorWidth implicitIndicatorHeight`,
		signals: `activated highlighted accepted`},
	"TextInput": {base: "Item", props: inputProps + ` echoMode passwordCharacter maximumLength
		validator inputMask displayText acceptableInput autoScroll passwordMaskDelay`,
		signals: `accepted editingFinished textEdited`},
	"TextField": {base: "TextInput", props: `placeholderText placeholderTextColor background hovered
		hoverEnabled leftInset rightInset topInset bottomInset implicitBackgroundWidth
		implicitBackgroundHeight palette focusReason`,
		signals: `pressAndHold pressed released`},
	"TextEdit": {base: "Item", props: inputProps + ` textFormat selectByKeyboard textMargin
		tabStopDistance paintedWidth paintedHeight lineCount baseUrl textDocument hoveredLink`,
		signals: `editingFinished linkActivated linkHovered`},
	"TextArea": {base: "TextEdit", props: `placeholderText placeholderTextColor background hovered
		hoverEnabled leftInset rightInset topInset bottomInset implicitBackgroundWidth
		implicitBackgroundHeight palette focusReason`,
		signals: `pressAndHold pressed released`},
}
