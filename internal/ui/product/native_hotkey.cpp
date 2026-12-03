#include "native_hotkey.h"
#include <QtGui/QGuiApplication>
#include <QtGui/QWindow>
#include <QtGui/qguiapplication_platform.h>
#include <wayland-client.h>
#include <xkbcommon/xkbcommon.h>
#include <sys/mman.h>
#include <unistd.h>
#include <cstring>
#include <string>
#include <unordered_map>

extern "C" void runixHotkeyEvent(uintptr_t, uint64_t, int, uint32_t, const char *, uint32_t);

namespace {
// Minimal vicinae-hotkey-v1 wire definitions, wire-compatible with upstream and
// Hyprland eb8bf9d6c7a105432829c8ed4d312368ac3b0ad0. See
// data/licenses/notices/hotkey-protocol.txt for the vendored protocol notices.
const wl_message hotkeyRequests[] = {{"destroy", "", nullptr}};
const wl_message hotkeyEvents[] = {{"bound", "", nullptr}, {"denied", "us", nullptr},
    {"revoked", "us", nullptr}, {"pressed", "uu", nullptr}, {"released", "uu", nullptr}};
const wl_interface hotkeyInterface = {"vicinae_hotkey_v1", 1, 1, hotkeyRequests, 5, hotkeyEvents};
const wl_interface *bindTypes[] = {&hotkeyInterface, nullptr, nullptr, &wl_seat_interface, nullptr, nullptr};
const wl_message managerRequests[] = {{"destroy", "", nullptr}, {"bind", "nuu?oss", bindTypes}};
const wl_interface managerInterface = {"vicinae_hotkey_manager_v1", 1, 2, managerRequests, 0, nullptr};

const wl_interface *serialTypes[] = {nullptr, &wl_seat_interface};
const wl_interface *surfaceTypes[] = {&wl_surface_interface};
const wl_interface *activateTypes[] = {nullptr, &wl_surface_interface};
const wl_message tokenRequests[] = {{"set_serial", "uo", serialTypes}, {"set_app_id", "s", nullptr},
    {"set_surface", "o", surfaceTypes}, {"commit", "", nullptr}, {"destroy", "", nullptr}};
const wl_message tokenEvents[] = {{"done", "s", nullptr}};
const wl_interface tokenInterface = {"xdg_activation_token_v1", 1, 5, tokenRequests, 1, tokenEvents};
const wl_interface *tokenTypes[] = {&tokenInterface};
const wl_message activationRequests[] = {{"destroy", "", nullptr},
    {"get_activation_token", "n", tokenTypes}, {"activate", "so", activateTypes}};
const wl_interface activationInterface = {"xdg_activation_v1", 1, 3, activationRequests, 0, nullptr};

struct Native;
struct Binding {
    Native *owner;
    uint64_t id;
    wl_proxy *proxy;
    bool bound = false;
    bool pressed = false;
    bool selected = false;
};
struct Native {
    uintptr_t handle;
    wl_display *display = nullptr;
    wl_registry *registry = nullptr;
    wl_callback *sync = nullptr;
    wl_proxy *manager = nullptr;
    uint32_t managerName = 0;
    wl_seat *seat = nullptr;
    uint32_t seatName = 0;
    wl_keyboard *keyboard = nullptr;
    xkb_context *context = nullptr;
    xkb_keymap *keymap = nullptr;
    xkb_state *state = nullptr;
    wl_proxy *activation = nullptr;
    wl_proxy *token = nullptr;
    QMetaObject::Connection visibility;
    std::string activationToken;
    std::unordered_map<uint64_t, Binding *> bindings;
};
void event(Native *n, uint64_t id, int kind, uint32_t reason = 0, const char *message = "", uint32_t timestamp = 0) {
    runixHotkeyEvent(n->handle, id, kind, reason, message, timestamp);
}
void bound(void *data, wl_proxy *) {
    auto *b = static_cast<Binding *>(data);
    b->bound = true;
    event(b->owner, b->id, 1);
}
void denied(void *data, wl_proxy *, uint32_t reason, const char *message) {
    auto *b = static_cast<Binding *>(data);
    b->bound = false;
    b->selected = false;
    event(b->owner, b->id, 2, reason, message);
}
void revoked(void *data, wl_proxy *, uint32_t reason, const char *message) {
    auto *b = static_cast<Binding *>(data);
    b->bound = false;
    b->selected = false;
    event(b->owner, b->id, 3, reason, message);
}
void pressed(void *data, wl_proxy *, uint32_t serial, uint32_t timestamp) {
    auto *b = static_cast<Binding *>(data);
    if (!b->bound || b->pressed) return;
    b->pressed = true;
    if (b->selected) event(b->owner, b->id, 4, serial, "", timestamp);
}
void released(void *data, wl_proxy *, uint32_t serial, uint32_t timestamp) {
    auto *b = static_cast<Binding *>(data);
    const bool held = b->pressed;
    b->pressed = false;
    if (held && b->bound && b->selected) event(b->owner, b->id, 5, serial, "", timestamp);
}
struct HotkeyListener {
    void (*bound)(void *, wl_proxy *);
    void (*denied)(void *, wl_proxy *, uint32_t, const char *);
    void (*revoked)(void *, wl_proxy *, uint32_t, const char *);
    void (*pressed)(void *, wl_proxy *, uint32_t, uint32_t);
    void (*released)(void *, wl_proxy *, uint32_t, uint32_t);
};
const HotkeyListener hotkeyListener = {bound, denied, revoked, pressed, released};

void keymap(void *data, wl_keyboard *, uint32_t format, int32_t fd, uint32_t size) {
    auto *n = static_cast<Native *>(data);
    xkb_keymap *map = nullptr;
    if (format == WL_KEYBOARD_KEYMAP_FORMAT_XKB_V1 && size > 0 && size <= 16 * 1024 * 1024) {
        void *bytes = mmap(nullptr, size, PROT_READ, MAP_PRIVATE, fd, 0);
        if (bytes != MAP_FAILED) {
            if (static_cast<const char *>(bytes)[size - 1] == '\0')
                map = xkb_keymap_new_from_string(n->context, static_cast<const char *>(bytes),
                                               XKB_KEYMAP_FORMAT_TEXT_V1, XKB_KEYMAP_COMPILE_NO_FLAGS);
            munmap(bytes, size);
        }
    }
    close(fd);
    if (n->state) xkb_state_unref(n->state);
    if (n->keymap) xkb_keymap_unref(n->keymap);
    n->keymap = map;
    n->state = map ? xkb_state_new(map) : nullptr;
}
void enter(void *, wl_keyboard *, uint32_t, wl_surface *, wl_array *) {}
void leave(void *, wl_keyboard *, uint32_t, wl_surface *) {}
void key(void *, wl_keyboard *, uint32_t, uint32_t, uint32_t, uint32_t) {}
void modifiers(void *data, wl_keyboard *, uint32_t, uint32_t depressed, uint32_t latched,
               uint32_t locked, uint32_t group) {
    auto *n = static_cast<Native *>(data);
    if (n->state) xkb_state_update_mask(n->state, depressed, latched, locked, 0, 0, group);
}
void repeat(void *, wl_keyboard *, int32_t, int32_t) {}
const wl_keyboard_listener keyboardListener = {keymap, enter, leave, key, modifiers, repeat};
void capabilities(void *data, wl_seat *seat, uint32_t caps) {
    auto *n = static_cast<Native *>(data);
    if ((caps & WL_SEAT_CAPABILITY_KEYBOARD) && !n->keyboard) {
        n->keyboard = wl_seat_get_keyboard(seat);
        wl_keyboard_add_listener(n->keyboard, &keyboardListener, n);
    } else if (!(caps & WL_SEAT_CAPABILITY_KEYBOARD) && n->keyboard) {
        wl_keyboard_release(n->keyboard);
        n->keyboard = nullptr;
        if (n->state) xkb_state_unref(n->state);
        if (n->keymap) xkb_keymap_unref(n->keymap);
        n->state = nullptr;
        n->keymap = nullptr;
    }
}
void seatName(void *, wl_seat *, const char *) {}
const wl_seat_listener seatListener = {capabilities, seatName};
void global(void *data, wl_registry *registry, uint32_t name, const char *interface, uint32_t version) {
    auto *n = static_cast<Native *>(data);
    if (!n->manager && std::strcmp(interface, managerInterface.name) == 0) {
        n->manager = static_cast<wl_proxy *>(wl_registry_bind(registry, name, &managerInterface, 1));
        n->managerName = name;
        if (!n->sync) event(n, 0, 0, 1);
    } else if (!n->seat && std::strcmp(interface, "wl_seat") == 0 && version >= 5) {
        n->seat = static_cast<wl_seat *>(wl_registry_bind(registry, name, &wl_seat_interface, 5));
        n->seatName = name;
        wl_seat_add_listener(n->seat, &seatListener, n);
    } else if (!n->activation && std::strcmp(interface, activationInterface.name) == 0) {
        n->activation = static_cast<wl_proxy *>(wl_registry_bind(registry, name, &activationInterface, 1));
    }
}
void globalRemove(void *data, wl_registry *, uint32_t name) {
    auto *n = static_cast<Native *>(data);
    if (name == n->managerName) {
        for (auto &item : n->bindings) {
            item.second->bound = false;
            item.second->selected = false;
        }
        wl_proxy_marshal_flags(n->manager, 0, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
        n->manager = nullptr;
        n->managerName = 0;
        event(n, 0, 0, 0);
    }
    if (name == n->seatName) {
        if (n->keyboard) wl_keyboard_release(n->keyboard);
        n->keyboard = nullptr;
        wl_seat_release(n->seat);
        n->seat = nullptr;
        n->seatName = 0;
        if (n->state) xkb_state_unref(n->state);
        if (n->keymap) xkb_keymap_unref(n->keymap);
        n->state = nullptr;
        n->keymap = nullptr;
    }
}
const wl_registry_listener registryListener = {global, globalRemove};
void ready(void *data, wl_callback *callback, uint32_t) {
    auto *n = static_cast<Native *>(data);
    wl_callback_destroy(callback);
    n->sync = nullptr;
    event(n, 0, 0, n->manager ? 1 : 0);
}
const wl_callback_listener syncListener = {ready};
void activateWindow(Native *n, QWindow *window) {
    if (!n->activation || n->activationToken.empty() || !window->isVisible()) return;
    auto *surface = reinterpret_cast<wl_surface *>(window->winId());
    if (!surface) return;
    wl_proxy_marshal_flags(n->activation, 2, nullptr, 1, 0, n->activationToken.c_str(), surface);
    n->activationToken.clear();
    QObject::disconnect(n->visibility);
    wl_display_flush(n->display);
}
void tokenDone(void *data, wl_proxy *token, const char *value) {
    auto *n = static_cast<Native *>(data);
    n->activationToken = value;
    wl_proxy_marshal_flags(token, 4, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
    n->token = nullptr;
    QObject::disconnect(n->visibility);
    for (QWindow *window : QGuiApplication::topLevelWindows()) {
        if (window->type() != Qt::Window || window->objectName() != QStringLiteral("runix-policy-window")) continue;
        if (window->isVisible()) activateWindow(n, window);
        else n->visibility = QObject::connect(window, &QWindow::visibleChanged, window,
            [n, window](bool visible) { if (visible) activateWindow(n, window); });
        break;
    }
}
struct TokenListener { void (*done)(void *, wl_proxy *, const char *); };
const TokenListener tokenListener = {tokenDone};
} // namespace

void *runix_hotkey_new(uintptr_t handle) {
    auto *n = new Native{handle};
    auto *native = qGuiApp->nativeInterface<QNativeInterface::QWaylandApplication>();
    if (!native) { event(n, 0, 0, 0); return n; }
    n->display = native->display();
    n->context = xkb_context_new(XKB_CONTEXT_NO_FLAGS);
    n->registry = wl_display_get_registry(n->display);
    wl_registry_add_listener(n->registry, &registryListener, n);
    n->sync = wl_display_sync(n->display);
    wl_callback_add_listener(n->sync, &syncListener, n);
    wl_display_flush(n->display);
    return n;
}
int runix_hotkey_bind(void *value, uint64_t id, uint32_t keysym, uint32_t modifiers, const char *description) {
    auto *n = static_cast<Native *>(value);
    if (!n->manager || n->bindings.count(id)) return 0;
    auto *proxy = wl_proxy_marshal_flags(n->manager, 1, &hotkeyInterface, 1, 0,
        nullptr, keysym, modifiers, nullptr, "runix", description);
    if (!proxy) return 0;
    auto *b = new Binding{n, id, proxy};
    n->bindings.emplace(id, b);
    wl_proxy_add_listener(proxy, reinterpret_cast<void (**)(void)>(const_cast<HotkeyListener *>(&hotkeyListener)), b);
    wl_display_flush(n->display);
    return 1;
}
void runix_hotkey_close(void *value, uint64_t id) {
    auto *n = static_cast<Native *>(value);
    auto item = n->bindings.find(id);
    if (item == n->bindings.end()) return;
    auto *b = item->second;
    b->selected = false;
    b->bound = false;
    wl_proxy_marshal_flags(b->proxy, 0, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
    n->bindings.erase(item);
    delete b;
    wl_display_flush(n->display);
}
void runix_hotkey_select(void *value, uint64_t id) {
    auto *n = static_cast<Native *>(value);
    auto item = n->bindings.find(id);
    if (item != n->bindings.end() && item->second->bound) item->second->selected = true;
}
uint32_t runix_hotkey_symbol(void *value, uint32_t scan) {
    auto *n = static_cast<Native *>(value);
    if (!n->state || !n->keymap || scan < xkb_keymap_min_keycode(n->keymap)
        || scan > xkb_keymap_max_keycode(n->keymap)) return XKB_KEY_NoSymbol;
    const xkb_keysym_t *symbols = nullptr;
    xkb_layout_index_t layout = xkb_state_key_get_layout(n->state, scan);
    int count = xkb_keymap_key_get_syms_by_level(n->keymap, scan, layout, 0, &symbols);
    return count == 1 ? symbols[0] : XKB_KEY_NoSymbol;
}
void runix_hotkey_activate(void *value, uint32_t serial) {
    auto *n = static_cast<Native *>(value);
    auto *native = qGuiApp->nativeInterface<QNativeInterface::QWaylandApplication>();
    if (!n->activation || !native || !native->seat()) return;
    if (n->token) wl_proxy_marshal_flags(n->token, 4, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
    n->token = nullptr;
    QObject::disconnect(n->visibility);
    n->activationToken.clear();
    // The serialized launcher toggle is queued but has not run on Qt yet. Only
    // its window may consume this token; an open Settings window is independent.
    for (QWindow *window : QGuiApplication::topLevelWindows())
        if (window->objectName() == QStringLiteral("runix-policy-window") && window->isVisible()) return;
    n->token = wl_proxy_marshal_flags(n->activation, 1, &tokenInterface, 1, 0, nullptr);
    wl_proxy_add_listener(n->token, reinterpret_cast<void (**)(void)>(const_cast<TokenListener *>(&tokenListener)), n);
    wl_proxy_marshal_flags(n->token, 0, nullptr, 1, 0, serial, native->seat());
    wl_proxy_marshal_flags(n->token, 1, nullptr, 1, 0, "runix");
    wl_proxy_marshal_flags(n->token, 3, nullptr, 1, 0);
    wl_display_flush(n->display);
}
void runix_hotkey_delete(void *value) {
    auto *n = static_cast<Native *>(value);
    QObject::disconnect(n->visibility);
    while (!n->bindings.empty()) runix_hotkey_close(n, n->bindings.begin()->first);
    if (n->sync) wl_callback_destroy(n->sync);
    if (n->token) wl_proxy_marshal_flags(n->token, 4, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
    if (n->activation) wl_proxy_marshal_flags(n->activation, 0, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
    if (n->manager) wl_proxy_marshal_flags(n->manager, 0, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
    if (n->keyboard) wl_keyboard_release(n->keyboard);
    if (n->seat) wl_seat_release(n->seat);
    if (n->state) xkb_state_unref(n->state);
    if (n->keymap) xkb_keymap_unref(n->keymap);
    if (n->context) xkb_context_unref(n->context);
    if (n->registry) wl_registry_destroy(n->registry);
    delete n;
}
