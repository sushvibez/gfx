package sni

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// desktop is a bus with a panel and a notification service on it, as far as
// an icon can see.
type desktop struct {
	t      *testing.T
	c      net.Conn
	out    chan []byte
	mu     sync.Mutex
	serial uint32
	wait   map[uint32]chan *dbus.Message
	watch  bool // there is a list of icons
	panel  bool // and something that shows them
	able   []string

	registered chan string
	notified   chan []any
	closed     chan uint32
	signals    chan *dbus.Message
}

func newDesktop(t *testing.T) (*desktop, *dbus.Conn) {
	here, there := net.Pipe()
	d := &desktop{t: t, c: there, out: make(chan []byte, 64), serial: 100, wait: map[uint32]chan *dbus.Message{},
		watch: true, panel: true, able: []string{"actions", "body", "body-markup"},
		registered: make(chan string, 8), notified: make(chan []any, 8), closed: make(chan uint32, 8), signals: make(chan *dbus.Message, 8)}
	go d.serve()
	conn, err := dbus.NewConn(here)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(); there.Close() })
	if err := conn.Auth([]dbus.Auth{dbus.AuthAnonymous()}); err != nil {
		t.Fatal(err)
	}
	if err := conn.Hello(); err != nil {
		t.Fatal(err)
	}
	return d, conn
}

func (d *desktop) serve() {
	r := bufio.NewReader(d.c)
	_, _ = r.ReadByte()
	for begun := false; !begun; {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		switch line = strings.TrimSpace(line); {
		case line == "AUTH":
			_, _ = d.c.Write([]byte("REJECTED ANONYMOUS\r\n"))
		case strings.HasPrefix(line, "AUTH ANONYMOUS"):
			_, _ = d.c.Write([]byte("OK 0123456789abcdef0123456789abcdef\r\n"))
		case line == "BEGIN":
			begun = true
		default:
			_, _ = d.c.Write([]byte("ERROR\r\n"))
		}
	}
	go func() {
		for b := range d.out {
			if _, err := d.c.Write(b); err != nil {
				return
			}
		}
	}()
	for {
		m, err := dbus.DecodeMessage(r)
		if err != nil {
			return
		}
		d.take(m)
	}
}

func text(m *dbus.Message, f dbus.HeaderField) string {
	s, _ := m.Headers[f].Value().(string)
	return s
}

func (d *desktop) next() uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.serial++
	return d.serial
}

func (d *desktop) take(m *dbus.Message) {
	switch m.Type {
	case dbus.TypeSignal:
		d.signals <- m
		return
	case dbus.TypeMethodReply, dbus.TypeError:
		to, _ := m.Headers[dbus.FieldReplySerial].Value().(uint32)
		d.mu.Lock()
		c := d.wait[to]
		d.mu.Unlock()
		if c != nil {
			c <- m
		}
		return
	}
	d.mu.Lock()
	watch, panel, able := d.watch, d.panel, d.able
	d.mu.Unlock()
	name := text(m, dbus.FieldInterface) + "." + text(m, dbus.FieldMember)
	switch {
	case name == "org.freedesktop.DBus.Hello":
		d.reply(m, ":1.7")
	case name == watcher+".RegisterStatusNotifierItem" && watch:
		d.registered <- m.Body[0].(string)
		d.reply(m)
	case name == propIface+".Get" && watch:
		d.reply(m, dbus.MakeVariant(panel))
	case name == notices+".GetCapabilities" && able != nil:
		d.reply(m, able)
	case name == notices+".Notify" && able != nil:
		d.reply(m, uint32(41+len(d.notified)))
		d.notified <- m.Body
	case name == notices+".CloseNotification":
		d.closed <- m.Body[0].(uint32)
		d.reply(m)
	case name == "org.freedesktop.DBus.AddMatch":
		d.reply(m)
	default:
		d.send(dbus.TypeError, map[dbus.HeaderField]dbus.Variant{dbus.FieldReplySerial: dbus.MakeVariant(m.Serial()),
			dbus.FieldErrorName: dbus.MakeVariant("org.freedesktop.DBus.Error.ServiceUnknown")}, name)
	}
}

func (d *desktop) send(kind dbus.Type, h map[dbus.HeaderField]dbus.Variant, body ...any) {
	d.sendAs(d.next(), kind, h, body...)
}

// sendAs writes the serial into the header itself: the library gives one
// only to messages that it sends.
func (d *desktop) sendAs(n uint32, kind dbus.Type, h map[dbus.HeaderField]dbus.Variant, body ...any) {
	h[dbus.FieldSender] = dbus.MakeVariant("org.freedesktop.DBus")
	if len(body) > 0 {
		h[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(body...))
	}
	var b bytes.Buffer
	if err := (&dbus.Message{Type: kind, Headers: h, Body: body}).EncodeTo(&b, binary.LittleEndian); err != nil {
		d.t.Error(err)
		return
	}
	binary.LittleEndian.PutUint32(b.Bytes()[8:], n)
	d.out <- b.Bytes()
}

func (d *desktop) reply(m *dbus.Message, body ...any) {
	d.send(dbus.TypeMethodReply, map[dbus.HeaderField]dbus.Variant{dbus.FieldReplySerial: dbus.MakeVariant(m.Serial())}, body...)
}

func (d *desktop) signal(path dbus.ObjectPath, iface, member string, body ...any) {
	d.send(dbus.TypeSignal, map[dbus.HeaderField]dbus.Variant{dbus.FieldPath: dbus.MakeVariant(path),
		dbus.FieldInterface: dbus.MakeVariant(iface), dbus.FieldMember: dbus.MakeVariant(member)}, body...)
}

// call is the panel asking the icon.
func (d *desktop) call(path dbus.ObjectPath, iface, member string, body ...any) []any {
	d.t.Helper()
	h := map[dbus.HeaderField]dbus.Variant{dbus.FieldPath: dbus.MakeVariant(path), dbus.FieldInterface: dbus.MakeVariant(iface),
		dbus.FieldMember: dbus.MakeVariant(member), dbus.FieldDestination: dbus.MakeVariant(":1.7")}
	c := make(chan *dbus.Message, 1)
	n := d.next()
	d.mu.Lock()
	d.wait[n] = c
	d.mu.Unlock()
	d.sendAs(n, dbus.TypeMethodCall, h, body...)
	m := get(d.t, c, member)
	if m.Type == dbus.TypeError {
		d.t.Fatalf("%s: %v", member, m.Body)
	}
	return m.Body
}

func get[T any](t *testing.T, c chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not come", what)
		panic("")
	}
}

func dot(px int, c color.Color) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, px, px))
	img.Set(0, 0, c)
	return img
}

func newItem(t *testing.T, conn *dbus.Conn, c Calls) *Item {
	t.Helper()
	c.Do = func(f func()) { f() }
	i, err := New(conn, Look{ID: "org.example.app", Name: "Example", Tip: "2 at work",
		Icons: []image.Image{dot(16, color.NRGBA{1, 2, 3, 4}), dot(32, color.White)}}, c)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func TestIcon(t *testing.T) {
	d, conn := newDesktop(t)
	opened := make(chan string, 4)
	i := newItem(t, conn, Calls{Open: func() { opened <- "open" }})
	if n := get(t, d.registered, "the icon"); n != ":1.7" {
		t.Fatalf("registered as %q", n)
	}
	if !i.Shown() {
		t.Fatal("a panel shows it")
	}
	all := d.call(itemPath, propIface, "GetAll", itemIface)[0].(map[string]dbus.Variant)
	if all["Id"].Value() != "org.example.app" || all["Menu"].Value() != menuPath || all["IconPixmap"].Signature().String() != "a(iiay)" ||
		all["ToolTip"].Signature().String() != "(sa(iiay)ss)" {
		t.Fatalf("%v", all)
	}
	var pics []pixmap
	if err := dbus.Store([]any{all["IconPixmap"].Value()}, &pics); err != nil || len(pics) != 2 || pics[0].W != 16 {
		t.Fatalf("%v %v", err, pics)
	}
	if p := pics[0].Data[:4]; p[0] != 4 || p[1] != 1 || p[2] != 2 || p[3] != 3 {
		t.Fatalf("the picture's bytes: %v", p)
	}
	d.call(itemPath, itemIface, "Activate", int32(5), int32(6))
	get(t, opened, "the click")

	i.SetLook(Look{ID: "org.example.app", Name: "Example", Tip: "1 at work", Icons: i.look.Icons})
	if s := get(t, d.signals, "the new tip"); text(s, dbus.FieldMember) != "NewToolTip" {
		t.Fatalf("%v", s)
	}
}

// TestPanel: desktops without a panel for icons, and one that comes later.
func TestPanel(t *testing.T) {
	d, conn := newDesktop(t)
	d.watch, d.panel = false, false
	i := newItem(t, conn, Calls{})
	if i.Shown() {
		t.Fatal("nothing shows it")
	}
	d.mu.Lock()
	d.watch, d.panel = true, true
	d.mu.Unlock()
	d.signal("/org/freedesktop/DBus", "org.freedesktop.DBus", "NameOwnerChanged", watcher, "", ":1.9")
	get(t, d.registered, "the icon")
	until(t, "the panel", i.Shown)
	d.mu.Lock()
	d.panel = false
	d.mu.Unlock()
	d.signal(watcherPath, watcher, "StatusNotifierHostUnregistered")
	until(t, "the panel's end", func() bool { return !i.Shown() })
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: not seen", what)
		}
	}
}

func TestMenu(t *testing.T) {
	d, conn := newDesktop(t)
	ran := make(chan string, 4)
	entry := func(s string) Entry { return Entry{Text: s, Run: func() { ran <- s }} }
	var mu sync.Mutex
	menu := []Entry{entry("Open my_app"), {Separator: true}, {Text: "off", Disabled: true}, entry("Exit")}
	i := newItem(t, conn, Calls{Menu: func() []Entry { mu.Lock(); defer mu.Unlock(); return menu }})
	lines := func() (ids []int32, all []map[string]dbus.Variant) {
		b := d.call(menuPath, menuIface, "GetLayout", int32(0), int32(-1), []string{})
		var rev uint32
		var root layout
		if err := dbus.Store(b, &rev, &root); err != nil {
			t.Fatal(err)
		}
		for _, c := range root.Children {
			var l layout
			if err := dbus.Store([]any{c.Value()}, &l); err != nil {
				t.Fatal(err)
			}
			ids, all = append(ids, l.ID), append(all, l.Props)
		}
		return ids, all
	}
	ids, p := lines()
	if len(p) != 4 || p[0]["label"].Value() != "Open my__app" || p[1]["type"].Value() != "separator" || p[2]["enabled"].Value() != false {
		t.Fatalf("%v", p)
	}
	click := func(id int32) { d.call(menuPath, menuIface, "Event", id, "clicked", dbus.MakeVariant(""), uint32(0)) }
	click(ids[3])
	if s := get(t, ran, "the click"); s != "Exit" {
		t.Fatal(s)
	}

	// The menu gets another line while the old one is open: a click on that
	// still means what the user saw.
	mu.Lock()
	menu = []Entry{entry("Open"), entry("a session"), {Separator: true}, entry("Exit")}
	mu.Unlock()
	i.MenuChanged()
	if s := get(t, d.signals, "the new menu"); text(s, dbus.FieldMember) != "LayoutUpdated" {
		t.Fatalf("%v", s)
	}
	click(ids[0])
	if s := get(t, ran, "the click"); s != "Open my_app" {
		t.Fatal(s)
	}
	now, _ := lines()
	if now[0] == ids[0] {
		t.Fatal("the numbers are used again")
	}
	click(now[1])
	if s := get(t, ran, "the click"); s != "a session" {
		t.Fatal(s)
	}
	if again, _ := lines(); again[0] != now[0] {
		t.Fatal("the same menu has other numbers")
	}
	i.MenuChanged()
	select {
	case s := <-d.signals:
		t.Fatalf("told of the same menu: %v", s)
	case <-time.After(30 * time.Millisecond):
	}
}

func TestNotices(t *testing.T) {
	d, conn := newDesktop(t)
	i := newItem(t, conn, Calls{})
	clicked := make(chan string, 4)
	if err := i.Notify(Notice{Title: "a <b>", Text: "x < y & z", Click: func() { clicked <- "one" }}); err != nil {
		t.Fatal(err)
	}
	b := get(t, d.notified, "the notice")
	if b[0] != "Example" || b[3] != "a <b>" || b[4] != "x &lt; y &amp; z" || len(b[5].([]string)) != 2 {
		t.Fatalf("%v", b[:6])
	}
	if s := b[6].(map[string]dbus.Variant)["image-data"].Signature().String(); s != "(iiibiiay)" {
		t.Fatal(s)
	}
	d.signal(noticesPath, notices, "ActionInvoked", uint32(41), "default")
	get(t, clicked, "the click")
	d.signal(noticesPath, notices, "NotificationClosed", uint32(41), uint32(2))
	until(t, "its end", func() bool { i.say.Lock(); defer i.say.Unlock(); return len(i.clicks) == 0 })

	if err := i.Notify(Notice{Title: "second"}); err != nil {
		t.Fatal(err)
	}
	get(t, d.notified, "the notice")
	i.Close()
	get(t, d.closed, "the notice's end")
}

func TestNoNotices(t *testing.T) {
	d, conn := newDesktop(t)
	d.able = nil
	if err := newItem(t, conn, Calls{}).Notify(Notice{Title: "x"}); err == nil {
		t.Fatal("nothing shows them")
	}
}
