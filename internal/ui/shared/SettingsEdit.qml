import QtQuick

QtObject {
    id: editState
    property var committedValue: ""
    property var localValue: committedValue
    property bool valid: true
    property string validationError: ""
    property bool touched: false
    property bool submitted: false
    property string errorText: ""
    readonly property bool pending: activeToken !== 0
    readonly property bool dirty: localValue !== committedValue
    readonly property string visibleError: errorText.length > 0 ? errorText
        : (touched || submitted) && !valid ? validationError : ""
    property int serial: 0
    property int activeToken: 0
    property bool suppressFinish: false
    signal commitRequested(var value, int token)

    // Snapshot delivery never expresses user intent or emits a write.
    function refresh(value) {
        const keepDraft = dirty || pending
        committedValue = value
        if (!keepDraft) localValue = value
    }
    function reset(value) {
        serial++
        activeToken = 0
        committedValue = value
        localValue = value
        touched = false
        submitted = false
        errorText = ""
        suppressFinish = false
    }
    function edit(value) {
        if (pending) return false
        suppressFinish = false
        touched = true
        errorText = ""
        localValue = value
        return true
    }
    function request(value) {
        if (pending || value === committedValue) return false
        errorText = ""
        activeToken = ++serial
        commitRequested(value, activeToken)
        return true
    }
    function activate(value) {
        if (pending) return false
        touched = true
        localValue = value
        return request(value)
    }
    function finish() {
        if (suppressFinish) {
            suppressFinish = false
            return false
        }
        submitted = true
        if (!valid) return false
        return request(localValue)
    }
    function cancel() {
        if (pending) return false
        localValue = committedValue
        touched = false
        submitted = false
        errorText = ""
        suppressFinish = true
        return true
    }
    function complete(token, value, error) {
        if (!pending || token !== activeToken) return false
        if (!error) committedValue = value
        localValue = committedValue
        errorText = error || ""
        activeToken = 0
        return true
    }
}
