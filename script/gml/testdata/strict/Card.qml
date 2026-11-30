import QtQuick

Rectangle {
    property string title
    signal picked()
    radius: 4
    Text {
        text: title
        elide: Text.ElideRight
        heigth: 10
    }
}
