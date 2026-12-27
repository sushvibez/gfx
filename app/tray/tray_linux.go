//go:build linux && !android

package tray

import (
	"errors"

	"github.com/godbus/dbus/v5"

	"github.com/sushvibez/gfx/app/tray/internal/sni"
)

type busIcon struct {
	conn *dbus.Conn
	item *sni.Item
}

func newSystem(i *Icon, o Options) (system, error) {
	// Without a session there is no desktop either: no bus is started.
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err == nil {
		if err = conn.Auth(nil); err == nil {
			err = conn.Hello()
		}
		if err != nil {
			conn.Close()
		}
	}
	if err != nil {
		return nil, errors.Join(ErrNone, err)
	}
	item, err := sni.New(conn, look(o), sni.Calls{
		Open: o.Open,
		Do:   i.call,
		Menu: func() []sni.Entry {
			var out []sni.Entry
			for _, x := range i.items() {
				out = append(out, sni.Entry{Text: x.Text, Separator: x.Separator, Disabled: x.Disabled, Checked: x.Checked, Run: x.Run})
			}
			return out
		},
	})
	if err != nil {
		conn.Close()
		return nil, errors.Join(ErrNone, err)
	}
	return &busIcon{conn, item}, nil
}

func look(o Options) sni.Look { return sni.Look{ID: o.ID, Name: o.Name, Tip: o.Tip, Icons: o.Icons} }

func (b *busIcon) place() bool       { return b.item.Shown() }
func (b *busIcon) refresh(o Options) { b.item.SetLook(look(o)) }
func (b *busIcon) menuChanged()      { b.item.MenuChanged() }

func (b *busIcon) notify(n Notice) error {
	return b.item.Notify(sni.Notice{Title: n.Title, Text: n.Text, Click: n.Click, Silent: n.Silent})
}

func (b *busIcon) close() {
	b.item.Close()
	b.conn.Close()
}

// AllowFront does nothing on this system.
func AllowFront(int) {}
