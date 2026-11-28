// Parity fixture UI-01/overlay_menu: a menu and a modal popup over a page
// button that must not be activated through them. Original fixture.
import QtQuick
import QtQuick.Controls

Rectangle {
    width: 480; height: 360
    color: "#202020"

    property string picked: "-"
    property int behindClicks: 0

    Button { id: menuButton; x: 20; y: 20; width: 140; text: "Open menu"; onClicked: menu.open() }
    Menu {
        id: menu
        y: menuButton.y + menuButton.height
        x: menuButton.x
        MenuItem { text: "Cut"; onTriggered: picked = "Cut" }
        MenuItem { text: "Copy"; onTriggered: picked = "Copy" }
        MenuItem { text: "Paste"; enabled: false; onTriggered: picked = "Paste" }
    }

    Button { x: 200; y: 20; width: 140; text: "Open modal"; onClicked: modal.open() }
    Popup {
        id: modal
        x: 120; y: 100; width: 240; height: 120
        modal: true
        closePolicy: Popup.CloseOnEscape | Popup.CloseOnPressOutside
        Text { anchors.centerIn: parent; text: "Modal popup" }
    }

    Button { x: 20; y: 300; width: 200; text: "Behind"; onClicked: behindClicks++ }

    Text {
        objectName: "summary"
        x: 260; y: 310
        color: "white"
        text: "picked=" + picked + " behind=" + behindClicks + " menu=" + menu.visible + " modal=" + modal.visible
    }
}
