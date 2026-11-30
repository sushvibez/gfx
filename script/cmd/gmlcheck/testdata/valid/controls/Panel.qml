import QtQuick

Rectangle {
    property string heading
    width: 200
    height: 80
    color: "#334455"
    Text { text: heading; color: "white"; anchors.centerIn: parent }
}
