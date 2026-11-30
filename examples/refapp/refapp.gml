// The GML view of the reference app's model (see model.go). The host
// binds paused, subtitles, volume, selected, health and ammo, and the
// entities list; status() is the same summary line the Go view shows.
// One column of fixed-size controls, like the Go view (view.go).
Rectangle {
    color: "#1d1f26"
    Shortcut { sequence: "Escape"; onActivated: paused = !paused }
    Column {
        x: 16; y: 16
        width: 260
        spacing: 8
        Text { objectName: "hud"; text: "HP " + health + "  Ammo " + ammo; color: "#e8eaf0" }
        Text { objectName: "status"; text: status(); color: "#9aa0ac" }
        Text { objectName: "pause-title"; visible: paused; text: "Paused"; color: "#e8eaf0" }
        Item {
            visible: paused
            width: 260; height: 32
            Switch {
                objectName: "subtitles"
                text: "Subtitles"
                checked: subtitles
                onToggled: subtitles = checked
            }
        }
        Item {
            objectName: "volume"
            visible: paused
            width: 260; height: 32
            Slider {
                width: 200
                from: 0; to: 100; stepSize: 10
                value: volume
                onMoved: volume = value
            }
        }
        Button {
            objectName: "resume"
            visible: paused
            text: "Resume"
            width: 160; height: 32
            onClicked: paused = false
        }
        Text { objectName: "outliner-title"; text: "Outliner"; color: "#e8eaf0" }
        Repeater {
            model: entities
            delegate: Button {
                objectName: "row-" + modelData
                text: modelData
                width: 160; height: 32
                onClicked: selected = index
            }
        }
    }
}
