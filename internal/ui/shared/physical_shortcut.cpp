#include "physical_shortcut.h"

#include <QCoreApplication>
#include <QGuiApplication>
#include <QKeyEvent>
#include <QKeySequence>
#include <QPointer>
#include <QQmlEngine>
#include <QQuickWindow>
#include <QScopedValueRollback>
#include <QVector>
#include <array>
#include <xkbcommon/xkbcommon.h>

namespace {
class ShortcutDispatcher final : public QObject {
public:
    explicit ShortcutDispatcher(QObject *parent) : QObject(parent) {
        keys.fill(Qt::Key_unknown);
        // Qt's Linux Wayland and xcb backends report XKB keycodes (evdev + 8).
        // Build an independent, fixed US map; never change the user's keymap.
        auto *context = xkb_context_new(XKB_CONTEXT_NO_FLAGS);
        if (!context) return;
        const xkb_rule_names names{"evdev", "pc105", "us", "", ""};
        auto *map = xkb_keymap_new_from_names(context, &names, XKB_KEYMAP_COMPILE_NO_FLAGS);
        if (map) {
            for (unsigned int code = 0; code < keys.size(); ++code) {
                const xkb_keysym_t *symbols = nullptr;
                if (xkb_keymap_key_get_syms_by_level(map, code, 0, 0, &symbols) != 1) continue;
                auto character = xkb_keysym_to_utf32(symbols[0]);
                if (character >= 'a' && character <= 'z') character -= 'a' - 'A';
                if (character >= ' ' && character <= '~') keys[code] = static_cast<Qt::Key>(character);
            }
            xkb_keymap_unref(map);
            ready = true;
        }
        xkb_context_unref(context);
        QCoreApplication::instance()->installEventFilter(this);
    }

    QVector<RunixPhysicalShortcut *> shortcuts;
    bool ready = false;

protected:
    bool eventFilter(QObject *watched, QEvent *event) override {
        if (probing || (event->type() != QEvent::KeyPress && event->type() != QEvent::ShortcutOverride))
            return false;
        auto *window = QGuiApplication::focusWindow();
        // Only intercept the window's native delivery, not a second delivery to
        // its focused item. This also leaves unrelated QObject events untouched.
        if (!window || watched != window) return false;
        auto *key = static_cast<QKeyEvent *>(event);
        Qt::Key physical = Qt::Key_unknown;
        if (key->nativeScanCode()) {
            if (key->nativeScanCode() < keys.size()) physical = keys[key->nativeScanCode()];
        } else {
            // QtTest/accessibility events may have no native code. Do not use a
            // logical fallback for real native events: Dvorak A is not US A.
            physical = static_cast<Qt::Key>(key->key());
        }
        if (physical == Qt::Key_unknown) return false;
        const QKeyCombination combination(key->modifiers(), physical);
        QPointer<RunixPhysicalShortcut> match;
        for (auto *shortcut : shortcuts) {
            if (!shortcut->isEnabled() || !shortcut->isVisible() || shortcut->window() != window
                || shortcut->combination() != combination) continue;
            // Ambiguous bindings must not pick an arbitrary action.
            if (match) return false;
            match = shortcut;
        }
        if (!match) return false;
        auto *focus = window->focusObject();
        if (focus && focus->property("inputMethodComposing").toBool()) return false;
        if (event->type() == QEvent::ShortcutOverride) {
            // Reserve the chord from Qt's symbol-based shortcut map. Focused
            // controls still get their own ShortcutOverride before activation.
            event->accept();
            return true;
        }
        // TextInput reserves Copy even with an empty selection. Only a host's
        // explicit query binding may handle that case instead of the editor.
        const bool queryCopy = physical == Qt::Key_C && key->modifiers() == Qt::ControlModifier
            && focus && match->property("unselectedQuery").value<QObject *>() == focus
            && focus->property("selectionStart") == focus->property("selectionEnd");
        if (focus && !queryCopy) {
            QKeyEvent reserve(QEvent::ShortcutOverride, key->key(), key->modifiers(),
                              key->nativeScanCode(), key->nativeVirtualKey(), key->nativeModifiers(),
                              key->text(), key->isAutoRepeat(), key->count());
            reserve.setAccepted(false);
            QScopedValueRollback<bool> guard(probing, true);
            QCoreApplication::sendEvent(focus, &reserve);
            if (reserve.isAccepted()) return false;
        }
        if (!match || !match->isEnabled() || !match->isVisible() || match->window() != window) return false;
        if (!key->isAutoRepeat()) emit match->activated();
        event->accept();
        return true;
    }

private:
    std::array<Qt::Key, 256> keys{};
    bool probing = false;
};

ShortcutDispatcher *dispatcher() {
    static QPointer<ShortcutDispatcher> value;
    if (!value) value = new ShortcutDispatcher(QCoreApplication::instance());
    return value;
}
}

RunixPhysicalShortcut::RunixPhysicalShortcut(QQuickItem *parent) : QQuickItem(parent) {
    dispatcher()->shortcuts.append(this);
}

RunixPhysicalShortcut::~RunixPhysicalShortcut() {
    dispatcher()->shortcuts.removeOne(this);
}

void RunixPhysicalShortcut::setSequence(const QString &sequence) {
    if (sequence_ == sequence) return;
    sequence_ = sequence;
    combination_ = QKeyCombination();
    const auto parsed = QKeySequence::fromString(sequence, QKeySequence::PortableText);
    if (parsed.count() == 1) {
        const auto candidate = parsed[0];
        if (candidate.key() >= Qt::Key_Space && candidate.key() <= Qt::Key_AsciiTilde
            && (candidate.keyboardModifiers() & (Qt::ControlModifier | Qt::AltModifier | Qt::MetaModifier)))
            combination_ = candidate;
    }
    emit sequenceChanged();
}

extern "C" int runix_physical_shortcuts_install() {
    static const int type = qmlRegisterType<RunixPhysicalShortcut>("Runix.Input", 1, 0, "PhysicalShortcut");
    return type >= 0 && dispatcher()->ready;
}

#include "physical_shortcut_moc.inc"
