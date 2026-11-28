// Parity fixture UI-01/settings_form: a settings form whose summary line
// is bound to every control. Original fixture (not from the GPL corpus).
import QtQuick
import QtQuick.Controls

Rectangle {
    width: 480; height: 360
    color: "#202020"

    property string userName: nameField.text
    property bool notify: notifySwitch.checked
    property int volume: Math.round(volumeSlider.value)
    property string theme: themeBox.currentText

    Text { x: 20; y: 16; text: "Username"; color: "white" }
    TextField { id: nameField; x: 140; y: 10; width: 200; height: 32; placeholderText: "name" }

    Text { x: 20; y: 66; text: "Notifications"; color: "white" }
    Switch { id: notifySwitch; x: 140; y: 58; text: "Notify" }

    Text { x: 20; y: 116; text: "Volume"; color: "white" }
    Slider { id: volumeSlider; x: 140; y: 108; width: 200; from: 0; to: 100; stepSize: 10; value: 50 }

    Text { x: 20; y: 166; text: "Theme"; color: "white" }
    ComboBox { id: themeBox; x: 140; y: 158; width: 200; model: ["Dark", "Light", "System"] }

    Button { id: resetButton; x: 140; y: 210; width: 100; text: "Reset"; enabled: userName.length > 0
        onClicked: { nameField.text = ""; notifySwitch.checked = false; volumeSlider.value = 50; themeBox.currentIndex = 0 } }

    Text {
        objectName: "summary"
        x: 20; y: 280
        color: "white"
        text: "user=" + (userName.length ? userName : "-") + " notify=" + notify + " volume=" + volume + " theme=" + theme
    }
}
