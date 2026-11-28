// Parity fixture UI-01/editable_text: single- and multi-line editing,
// selection replacement, a password field and a validator. Original fixture.
import QtQuick
import QtQuick.Controls

Rectangle {
    width: 480; height: 360
    color: "#202020"

    TextField { id: line; x: 20; y: 20; width: 260; height: 32; placeholderText: "line" }
    TextField { id: secret; x: 20; y: 70; width: 260; height: 32; echoMode: TextInput.Password; placeholderText: "password" }
    TextField { id: digits; x: 20; y: 120; width: 260; height: 32; placeholderText: "digits"; validator: IntValidator { bottom: 0; top: 9999 } }
    TextArea { id: area; x: 20; y: 170; width: 260; height: 100; wrapMode: TextEdit.Wrap; placeholderText: "notes" }

    Text {
        objectName: "summary"
        x: 300; y: 20
        width: 170
        wrapMode: Text.Wrap
        color: "white"
        text: "line=" + line.text + "\nsecret=" + secret.text.length + "\ndigits=" + digits.text + "\nlines=" + area.lineCount
    }
}
