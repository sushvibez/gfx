import QtQuick
import QtQuick.Controls
import widgets

ApplicationWindow {
    width: 320
    height: 240

    component Badge: Rectangle {
        property string label
        signal tapped()
        Text { text: label; colr: "red" }
    }

    Column {
        spacing: 4
        Card { title: "ok"; onTitleChanged: {}; onPicked: {} }
        Card { titel: "typo" }
        Badge { label: "b"; onTapped: {}; onLabelChanged: {} }
        Badge { onTaped: {} }
        Fancy { level: 2 }
        Button {
            text: "go"
            onClicked: {}
            onClikced: {}
            onTextChanged: {}
            onTxtChanged: {}
            onclicked: {}
            anchors.margins: 2
            Layout.fillWidth: true
            Keys.onPressed: {}
        }
        Gadget {}
    }
}
