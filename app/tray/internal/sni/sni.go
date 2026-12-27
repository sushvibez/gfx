// Package sni puts an icon into the panel of a Linux desktop and shows
// notifications, over D-Bus: StatusNotifierItem with com.canonical.dbusmenu
// for its menu, and org.freedesktop.Notifications. It is given a connection
// and does not look for one, so that it is tested on any system against a bus
// of the test's own.
package sni

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	itemPath  = dbus.ObjectPath("/StatusNotifierItem")
	menuPath  = dbus.ObjectPath("/MenuBar")
	itemIface = "org.kde.StatusNotifierItem"
	menuIface = "com.canonical.dbusmenu"
	propIface = "org.freedesktop.DBus.Properties"

	watcher     = "org.kde.StatusNotifierWatcher"
	watcherPath = dbus.ObjectPath("/StatusNotifierWatcher")

	notices     = "org.freedesktop.Notifications"
	noticesPath = dbus.ObjectPath("/org/freedesktop/Notifications")

	patience = 5 * time.Second // for an answer
)

// Look is how the icon looks.
type Look struct {
	ID, Name, Tip string
	Icons         []image.Image
}

// Entry is a line of the menu.
type Entry struct {
	Text                         string
	Separator, Disabled, Checked bool
	Run                          func()
}

// Notice is a notification.
type Notice struct {
	Title, Text string
	Click       func()
	Silent      bool
}

// Calls is what the desktop asks for. Do gets everything that is to run.
type Calls struct {
	Open func()
	Menu func() []Entry
	Do   func(func())
}

// Item is the icon on a bus.
type Item struct {
	conn  *dbus.Conn
	calls Calls
	quit  chan struct{}

	mu       sync.Mutex
	look     Look
	has      bool // a panel shows it
	menu     []Entry
	first    int32 // the id of menu[0]
	runs     map[int32]func()
	revision uint32

	say    sync.Mutex // held while a notice is being shown
	able   map[string]bool
	clicks map[uint32]func() // of the notices that are there
}

// New puts the icon on a connection that has said Hello.
func New(conn *dbus.Conn, look Look, calls Calls) (*Item, error) {
	i := &Item{conn: conn, look: look, calls: calls, quit: make(chan struct{}), clicks: map[uint32]func(){}, runs: map[int32]func(){}, first: 1, revision: 1}
	for _, x := range []struct {
		path  dbus.ObjectPath
		iface string
		table map[string]any
	}{
		{itemPath, itemIface, map[string]any{
			"Activate":                  func(int32, int32) *dbus.Error { i.do(calls.Open); return nil },
			"SecondaryActivate":         func(int32, int32) *dbus.Error { return nil },
			"ContextMenu":               func(int32, int32) *dbus.Error { return nil },
			"Scroll":                    func(int32, string) *dbus.Error { return nil },
			"ProvideXdgActivationToken": func(string) *dbus.Error { return nil },
		}},
		{menuPath, menuIface, map[string]any{
			"GetLayout":          i.getLayout,
			"GetGroupProperties": i.getGroup,
			"GetProperty":        i.getProperty,
			"Event":              i.event,
			"EventGroup":         i.eventGroup,
			"AboutToShow":        func(int32) (bool, *dbus.Error) { return i.renew(), nil },
			"AboutToShowGroup": func([]int32) ([]int32, []int32, *dbus.Error) {
				if i.renew() {
					return []int32{0}, nil, nil
				}
				return nil, nil, nil
			},
		}},
		{itemPath, propIface, properties(i.itemProps)},
		{menuPath, propIface, properties(i.menuProps)},
		{itemPath, "org.freedesktop.DBus.Introspectable", introspect(itemXML)},
		{menuPath, "org.freedesktop.DBus.Introspectable", introspect(menuXML)},
	} {
		if err := conn.ExportMethodTable(x.table, x.path, x.iface); err != nil {
			return nil, err
		}
	}
	signals := make(chan *dbus.Signal, 64)
	conn.Signal(signals)
	for _, m := range [][]dbus.MatchOption{
		{dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, watcher)},
		{dbus.WithMatchInterface(watcher), dbus.WithMatchObjectPath(watcherPath)},
		{dbus.WithMatchInterface(notices), dbus.WithMatchObjectPath(noticesPath)},
	} {
		ctx, stop := context.WithTimeout(context.Background(), patience)
		err := conn.AddMatchSignalContext(ctx, m...)
		stop()
		if err != nil {
			return nil, err
		}
	}
	i.register()
	go i.listen(signals)
	return i, nil
}

func (i *Item) do(f func()) {
	if f != nil {
		i.calls.Do(f)
	}
}

func (i *Item) listen(signals chan *dbus.Signal) {
	for {
		select {
		case <-i.quit:
			return
		case s, ok := <-signals:
			if !ok {
				i.mu.Lock()
				i.has = false
				i.mu.Unlock()
				return
			}
			switch s.Name {
			case "org.freedesktop.DBus.NameOwnerChanged":
				var name, before, after string
				if dbus.Store(s.Body, &name, &before, &after) == nil && name == watcher {
					i.register() // another panel, or none any more
				}
			case watcher + ".StatusNotifierHostRegistered", watcher + ".StatusNotifierHostUnregistered":
				i.look4()
			case notices + ".ActionInvoked":
				var id uint32
				var key string
				if dbus.Store(s.Body, &id, &key) == nil {
					i.say.Lock()
					f := i.clicks[id]
					i.say.Unlock()
					i.do(f)
				}
			case notices + ".NotificationClosed":
				var id, why uint32
				if dbus.Store(s.Body, &id, &why) == nil {
					i.say.Lock()
					delete(i.clicks, id)
					i.say.Unlock()
				}
			}
		}
	}
}

func (i *Item) call(dest string, path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	ctx, stop := context.WithTimeout(context.Background(), patience)
	defer stop()
	return i.conn.Object(dest, path).CallWithContext(ctx, method, 0, args...)
}

// register tells the desktop's list of icons of this one.
func (i *Item) register() {
	if i.call(watcher, watcherPath, watcher+".RegisterStatusNotifierItem", i.conn.Names()[0]).Err != nil {
		i.mu.Lock()
		i.has = false
		i.mu.Unlock()
		return
	}
	i.look4()
}

// look4 asks whether something shows the icons on that list.
func (i *Item) look4() {
	var v dbus.Variant
	err := i.call(watcher, watcherPath, propIface+".Get", watcher, "IsStatusNotifierHostRegistered").Store(&v)
	has, _ := v.Value().(bool)
	i.mu.Lock()
	i.has = err == nil && has
	i.mu.Unlock()
}

// Shown reports whether a panel shows the icon.
func (i *Item) Shown() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.has
}

// SetLook changes the picture and the tip.
func (i *Item) SetLook(l Look) {
	i.mu.Lock()
	icons := !slices.Equal(l.Icons, i.look.Icons)
	i.look = l
	i.mu.Unlock()
	if icons {
		_ = i.conn.Emit(itemPath, itemIface+".NewIcon")
	}
	_ = i.conn.Emit(itemPath, itemIface+".NewToolTip")
}

// Close takes the icon and the notices away. The connection stays.
func (i *Item) Close() {
	close(i.quit)
	i.say.Lock()
	for id := range i.clicks {
		_ = i.call(notices, noticesPath, notices+".CloseNotification", id).Err
	}
	i.say.Unlock()
	_ = i.conn.Emit(itemPath, itemIface+".NewStatus", "Passive")
}

// ---- properties -----------------------------------------------------------------

func properties(all func() map[string]any) map[string]any {
	return map[string]any{
		"Get": func(_, name string) (dbus.Variant, *dbus.Error) {
			v, ok := all()[name]
			if !ok {
				return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{name})
			}
			return dbus.MakeVariant(v), nil
		},
		"GetAll": func(string) (map[string]dbus.Variant, *dbus.Error) { return variants(all()), nil },
		"Set": func(_, name string, _ dbus.Variant) *dbus.Error {
			return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{name})
		},
	}
}

func variants(m map[string]any) map[string]dbus.Variant {
	out := make(map[string]dbus.Variant, len(m))
	for k, v := range m {
		out[k] = dbus.MakeVariant(v)
	}
	return out
}

type pixmap struct {
	W, H int32
	Data []byte
}

type toolTip struct {
	Icon        string
	Pixmaps     []pixmap
	Title, Text string
}

func (i *Item) itemProps() map[string]any {
	i.mu.Lock()
	l := i.look
	i.mu.Unlock()
	pics := []pixmap{}
	for _, img := range l.Icons {
		pics = append(pics, argb(img))
	}
	return map[string]any{
		"Category": "ApplicationStatus", "Id": l.ID, "Title": l.Name, "Status": "Active", "WindowId": int32(0),
		"IconName": "", "IconThemePath": "", "IconPixmap": pics, "OverlayIconName": "", "OverlayIconPixmap": []pixmap{},
		"AttentionIconName": "", "AttentionIconPixmap": []pixmap{}, "AttentionMovieName": "",
		"ToolTip": toolTip{Pixmaps: []pixmap{}, Title: l.Tip}, "ItemIsMenu": false, "Menu": menuPath,
	}
}

func rgba(img image.Image) *image.NRGBA {
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

// argb is a picture as the panel wants it: alpha, red, green, blue.
func argb(img image.Image) pixmap {
	p := rgba(img)
	data := make([]byte, len(p.Pix))
	for k := 0; k < len(data); k += 4 {
		data[k], data[k+1], data[k+2], data[k+3] = p.Pix[k+3], p.Pix[k], p.Pix[k+1], p.Pix[k+2]
	}
	return pixmap{int32(p.Rect.Dx()), int32(p.Rect.Dy()), data}
}

// ---- the menu -------------------------------------------------------------------

func (i *Item) menuProps() map[string]any {
	return map[string]any{"Version": uint32(3), "TextDirection": "ltr", "Status": "normal", "IconThemePath": []string{}}
}

func same(a, b Entry) bool {
	return a.Text == b.Text && a.Separator == b.Separator && a.Disabled == b.Disabled && a.Checked == b.Checked
}

// renew asks for the menu and reports whether it looks different. A line has
// its number for itself: a click on a menu that has changed meanwhile still
// means the line that the user saw.
func (i *Item) renew() bool {
	var now []Entry
	if i.calls.Menu != nil {
		now = i.calls.Menu()
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	changed := !slices.EqualFunc(now, i.menu, same)
	if changed {
		old := i.first
		i.first += int32(len(i.menu))
		for id := range i.runs { // those of the menu before the last one
			if id < old {
				delete(i.runs, id)
			}
		}
		i.revision++
	}
	i.menu = now
	for n, e := range now {
		i.runs[i.first+int32(n)] = e.Run
	}
	return changed
}

// MenuChanged tells the panel to ask for the menu again.
func (i *Item) MenuChanged() {
	if i.renew() {
		i.mu.Lock()
		r := i.revision
		i.mu.Unlock()
		_ = i.conn.Emit(menuPath, menuIface+".LayoutUpdated", r, int32(0))
	}
}

type layout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

func props(e Entry) map[string]dbus.Variant {
	if e.Separator {
		return variants(map[string]any{"type": "separator"})
	}
	m := map[string]any{"label": strings.ReplaceAll(e.Text, "_", "__")} // a single one underlines
	if e.Disabled {
		m["enabled"] = false
	}
	if e.Checked {
		m["toggle-type"], m["toggle-state"] = "checkmark", int32(1)
	}
	return variants(m)
}

var rootProps = variants(map[string]any{"children-display": "submenu"})

func (i *Item) getLayout(parent, depth int32, _ []string) (uint32, layout, *dbus.Error) {
	if parent == 0 {
		i.renew()
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if parent != 0 {
		if n := int(parent - i.first); n >= 0 && n < len(i.menu) {
			return i.revision, layout{parent, props(i.menu[n]), []dbus.Variant{}}, nil
		}
		return 0, layout{}, dbus.NewError("com.canonical.dbusmenu.Error", []any{"no such item"})
	}
	root := layout{0, rootProps, []dbus.Variant{}}
	if depth != 0 {
		for n, e := range i.menu {
			root.Children = append(root.Children, dbus.MakeVariant(layout{i.first + int32(n), props(e), []dbus.Variant{}}))
		}
	}
	return i.revision, root, nil
}

type itemWithProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

func (i *Item) getGroup(ids []int32, _ []string) ([]itemWithProps, *dbus.Error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	out := []itemWithProps{}
	if len(ids) == 0 || slices.Contains(ids, 0) {
		out = append(out, itemWithProps{0, rootProps})
	}
	for n, e := range i.menu {
		if id := i.first + int32(n); len(ids) == 0 || slices.Contains(ids, id) {
			out = append(out, itemWithProps{id, props(e)})
		}
	}
	return out, nil
}

func (i *Item) getProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	list, _ := i.getGroup([]int32{id}, nil)
	for _, x := range list {
		if v, ok := x.Props[name]; ok {
			return v, nil
		}
	}
	return dbus.Variant{}, dbus.NewError("com.canonical.dbusmenu.Error", []any{"no such property"})
}

func (i *Item) event(id int32, kind string, _ dbus.Variant, _ uint32) *dbus.Error {
	if kind == "clicked" {
		i.mu.Lock()
		f := i.runs[id]
		i.mu.Unlock()
		i.do(f)
	}
	return nil
}

type menuEvent struct {
	ID   int32
	Kind string
	Data dbus.Variant
	Time uint32
}

func (i *Item) eventGroup(list []menuEvent) ([]int32, *dbus.Error) {
	for _, e := range list {
		_ = i.event(e.ID, e.Kind, e.Data, e.Time)
	}
	return []int32{}, nil
}

// ---- notices --------------------------------------------------------------------

type imageData struct {
	W, H, Stride   int32
	Alpha          bool
	Bits, Channels int32
	Data           []byte
}

var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// Notify shows a notice.
func (i *Item) Notify(n Notice) error {
	i.say.Lock() // a click cannot come before its notice's number is known
	defer i.say.Unlock()
	if i.able == nil {
		var list []string
		if err := i.call(notices, noticesPath, notices+".GetCapabilities").Store(&list); err != nil {
			return errors.Join(errors.New("tray: this desktop shows no notifications"), err)
		}
		i.able = map[string]bool{}
		for _, x := range list {
			i.able[x] = true
		}
	}
	i.mu.Lock()
	l := i.look
	i.mu.Unlock()
	text := n.Text
	if i.able["body-markup"] {
		text = escape.Replace(text)
	}
	actions := []string{}
	if n.Click != nil && i.able["actions"] {
		actions = []string{"default", "Open"}
	}
	hints := map[string]any{"desktop-entry": l.ID}
	if n.Silent {
		hints["suppress-sound"] = true
	}
	if len(l.Icons) > 0 {
		best := l.Icons[0]
		for _, x := range l.Icons {
			if x.Bounds().Dx() > best.Bounds().Dx() {
				best = x
			}
		}
		p := rgba(best)
		hints["image-data"] = imageData{int32(p.Rect.Dx()), int32(p.Rect.Dy()), int32(p.Stride), true, 8, 4, p.Pix}
	}
	var id uint32
	err := i.call(notices, noticesPath, notices+".Notify", l.Name, uint32(0), "", n.Title, text, actions, variants(hints), int32(-1)).Store(&id)
	if err != nil {
		return err
	}
	i.clicks[id] = n.Click
	return nil
}

// ---- what there is, for programs that ask ------------------------------------------

func introspect(xml string) map[string]any {
	return map[string]any{"Introspect": func() (string, *dbus.Error) { return xml, nil }}
}

const (
	xmlHead = `<!DOCTYPE node PUBLIC "-//freedesktop//DTD D-BUS Object Introspection 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/introspect.dtd">
<node>
<interface name="org.freedesktop.DBus.Properties">
<method name="Get"><arg type="s" direction="in"/><arg type="s" direction="in"/><arg type="v" direction="out"/></method>
<method name="GetAll"><arg type="s" direction="in"/><arg type="a{sv}" direction="out"/></method>
</interface>
`
	itemXML = xmlHead + `<interface name="org.kde.StatusNotifierItem">
<property name="Category" type="s" access="read"/><property name="Id" type="s" access="read"/>
<property name="Title" type="s" access="read"/><property name="Status" type="s" access="read"/>
<property name="WindowId" type="i" access="read"/><property name="IconName" type="s" access="read"/>
<property name="IconPixmap" type="a(iiay)" access="read"/><property name="ToolTip" type="(sa(iiay)ss)" access="read"/>
<property name="ItemIsMenu" type="b" access="read"/><property name="Menu" type="o" access="read"/>
<method name="Activate"><arg type="i" direction="in"/><arg type="i" direction="in"/></method>
<method name="SecondaryActivate"><arg type="i" direction="in"/><arg type="i" direction="in"/></method>
<method name="ContextMenu"><arg type="i" direction="in"/><arg type="i" direction="in"/></method>
<method name="Scroll"><arg type="i" direction="in"/><arg type="s" direction="in"/></method>
<signal name="NewIcon"/><signal name="NewToolTip"/><signal name="NewStatus"><arg type="s"/></signal>
</interface>
</node>`
	menuXML = xmlHead + `<interface name="com.canonical.dbusmenu">
<property name="Version" type="u" access="read"/><property name="TextDirection" type="s" access="read"/>
<property name="Status" type="s" access="read"/><property name="IconThemePath" type="as" access="read"/>
<method name="GetLayout"><arg type="i" direction="in"/><arg type="i" direction="in"/><arg type="as" direction="in"/><arg type="u" direction="out"/><arg type="(ia{sv}av)" direction="out"/></method>
<method name="GetGroupProperties"><arg type="ai" direction="in"/><arg type="as" direction="in"/><arg type="a(ia{sv})" direction="out"/></method>
<method name="GetProperty"><arg type="i" direction="in"/><arg type="s" direction="in"/><arg type="v" direction="out"/></method>
<method name="Event"><arg type="i" direction="in"/><arg type="s" direction="in"/><arg type="v" direction="in"/><arg type="u" direction="in"/></method>
<method name="EventGroup"><arg type="a(isvu)" direction="in"/><arg type="ai" direction="out"/></method>
<method name="AboutToShow"><arg type="i" direction="in"/><arg type="b" direction="out"/></method>
<method name="AboutToShowGroup"><arg type="ai" direction="in"/><arg type="ai" direction="out"/><arg type="ai" direction="out"/></method>
<signal name="LayoutUpdated"><arg type="u"/><arg type="i"/></signal>
</interface>
</node>`
)
