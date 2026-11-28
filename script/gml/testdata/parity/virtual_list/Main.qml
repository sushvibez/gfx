// Parity fixture UI-01/virtual_list: a 10,000-row ListView that must build
// only the visible delegates, with click and keyboard selection.
// Original fixture.
import QtQuick
import QtQuick.Controls

Rectangle {
    width: 480; height: 360
    color: "#202020"

    ListView {
        id: list
        objectName: "rows"
        x: 20; y: 20; width: 300; height: 300
        clip: true
        focus: true
        model: 10000
        currentIndex: 0
        keyNavigationEnabled: true
        delegate: Rectangle {
            width: list.width; height: 30
            color: ListView.isCurrentItem ? "#2a6" : (index % 2 ? "#333" : "#2a2a2a")
            Text { x: 8; anchors.verticalCenter: parent.verticalCenter; text: "Row " + index; color: "white" }
            MouseArea { anchors.fill: parent; onClicked: { list.currentIndex = index; list.forceActiveFocus() } }
        }
    }

    Text {
        objectName: "summary"
        x: 340; y: 20
        color: "white"
        text: "current=" + list.currentIndex + "\ntop=" + Math.floor(list.contentY / 30)
    }
}
