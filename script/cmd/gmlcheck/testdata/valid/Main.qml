import QtQuick
import QtQuick.Controls
import controls

ApplicationWindow {
    width: 320
    height: 240

    component Chip: Rectangle {
        property string label
        signal picked()
        radius: 4
        Text { text: label; color: "white" }
    }

    Column {
        spacing: 6
        Chip { label: "a"; onPicked: {}; onLabelChanged: {} }
        Panel { heading: "Settings" }
        Button {
            text: "Save"
            onClicked: {}
            Layout.fillWidth: true
        }
    }
}
