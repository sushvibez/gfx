// Parity fixture UI-01/animated_panel: a side panel whose position is bound
// to a property and animated by a Behavior. Original fixture.
import QtQuick
import QtQuick.Controls

Rectangle {
    width: 480; height: 360
    color: "#202020"

    property bool open: false

    Rectangle {
        id: panel
        objectName: "panel"
        y: 60; width: 200; height: 280
        x: open ? 0 : -200
        color: "#2a6"
        Behavior on x { NumberAnimation { duration: 200; easing.type: Easing.OutCubic } }
        Text { x: 12; y: 12; text: "Panel"; color: "white" }
    }

    Button { x: 280; y: 10; width: 160; text: open ? "Close panel" : "Open panel"; onClicked: open = !open }

    Text {
        objectName: "summary"
        x: 280; y: 320
        color: "white"
        text: "open=" + open + " x=" + Math.round(panel.x)
    }
}
