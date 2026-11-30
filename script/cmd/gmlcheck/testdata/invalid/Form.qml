import QtQuick
import QtQuick.Controls

Item {
    Column {
        Text { text: "name"; colr: "red" }
        TextField { placeholderText: "you"; onAccepted: {}; onAcepted: {} }
        Slidr { value: 3 }
    }
}
