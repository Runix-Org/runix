#include "native_hotkey.h"
#include <QtCore/QEvent>
#include <QtCore/QTimer>
#include <QtCore/QPointer>
#include "protocols/generated/xx-hotkey-v1-client-protocol.h"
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


struct Activation;
struct Native;
struct Binding {
    Native *owner;
    uint64_t id;
    xx_hotkey_v1 *proxy;
    wl_seat *seat = nullptr;
    bool bound = false;
    bool pressed = false;
    bool selected = false;
};
struct Native {
    QObject *lifetime = new QObject;
    uintptr_t handle;
    wl_display *display = nullptr;
    wl_registry *registry = nullptr;
    wl_callback *sync = nullptr;
    xx_hotkey_manager_v1 *manager = nullptr;
    uint32_t managerName = 0;
    wl_seat *seat = nullptr;
    uint32_t seatName = 0;
    std::unordered_map<uint32_t, uint32_t> seats;
    wl_keyboard *keyboard = nullptr;
    xkb_context *context = nullptr;
    xkb_keymap *keymap = nullptr;
    xkb_state *state = nullptr;
    wl_proxy *activation = nullptr;
    uint32_t activationName = 0;
    std::unordered_map<uint64_t, Activation *> activations;
    std::unordered_map<uint64_t, Binding *> bindings;
};
struct Activation {
    Native *owner;
    uint64_t id;
    bool serialBound = false;
    wl_proxy *request = nullptr;
    std::string token;
    std::string objectName;
    QPointer<QWindow> window;
    QObject *exposureWatcher = nullptr;
};
void tryActivate(Activation *activation);
struct ExposureWatcher final : QObject {
    explicit ExposureWatcher(Activation *value, QObject *parent) : QObject(parent), activation(value) {}
    bool eventFilter(QObject *, QEvent *event) override {
        if (event->type() == QEvent::Expose || event->type() == QEvent::PlatformSurface)
            tryActivate(activation);
        return false;
    }
    Activation *activation;
};
void removeExposureWatcher(Activation *activation) {
	if (!activation->exposureWatcher) return;
	if (activation->window) activation->window->removeEventFilter(activation->exposureWatcher);
	activation->exposureWatcher->deleteLater();
	activation->exposureWatcher = nullptr;
}
void cancelActivation(Native *n, uint64_t id);
void cancelSerialActivations(Native *n);
void event(Native *n, uint64_t id, int kind, uint32_t reason = 0, const char *message = "", uint32_t timestamp = 0) {
    runixHotkeyEvent(n->handle, id, kind, reason, message, timestamp);
}
void bound(void *data, xx_hotkey_v1 *) {
    auto *b = static_cast<Binding *>(data);
    b->bound = true;
    b->pressed = false;
    event(b->owner, b->id, 1);
}
void denied(void *data, xx_hotkey_v1 *, uint32_t reason, const char *message) {
    auto *b = static_cast<Binding *>(data);
    event(b->owner, b->id, 2, reason, message ? message : "");
}
void revoked(void *data, xx_hotkey_v1 *, const char *message) {
    auto *b = static_cast<Binding *>(data);
    Native *owner = b->owner;
    uint64_t id = b->id;
    b->bound = false;
    b->selected = false;
    b->pressed = false;
    event(owner, id, 3, 0, message ? message : "");
    if (b->proxy) runix_hotkey_close(owner, id);
}
void pressed(void *data, xx_hotkey_v1 *, uint32_t serial, uint32_t timestamp) {
    auto *b = static_cast<Binding *>(data);
    if (!b->bound || b->pressed) return;
    b->pressed = true;
    if (b->selected) event(b->owner, b->id, 4, serial, "", timestamp);
}
void released(void *data, xx_hotkey_v1 *, uint32_t serial, uint32_t timestamp) {
    auto *b = static_cast<Binding *>(data);
    const bool held = b->pressed;
    b->pressed = false;
    if (held && b->bound && b->selected) event(b->owner, b->id, 5, serial, "", timestamp);
}
const xx_hotkey_v1_listener hotkeyListener = {bound, denied, revoked, pressed, released};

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
    if (!n->manager && std::strcmp(interface, "xx_hotkey_manager_v1") == 0) {
        n->manager = static_cast<xx_hotkey_manager_v1 *>(wl_registry_bind(
            registry, name, &xx_hotkey_manager_v1_interface, 1));
        n->managerName = name;
        xx_hotkey_manager_v1_set_app_id(n->manager, "runix");
        if (!n->sync) event(n, 0, 0, n->seat ? 1 : 0);
    } else if (std::strcmp(interface, "wl_seat") == 0) {
        const auto inserted = n->seats.emplace(name, version).second;
        if (inserted && n->seats.size() != 1) cancelSerialActivations(n);
        if (!n->seat && version >= 5) {
            n->seat = static_cast<wl_seat *>(wl_registry_bind(registry, name, &wl_seat_interface, 5));
            n->seatName = name;
            wl_seat_add_listener(n->seat, &seatListener, n);
        }
        if (!n->sync) event(n, 0, 0, n->manager && n->seat ? 1 : 0);
    } else if (!n->activation && std::strcmp(interface, activationInterface.name) == 0) {
        n->activation = static_cast<wl_proxy *>(wl_registry_bind(registry, name, &activationInterface, 1));
        n->activationName = name;
}
}
void globalRemove(void *data, wl_registry *, uint32_t name) {
    auto *n = static_cast<Native *>(data);
    if (name == n->managerName) {
        while (!n->bindings.empty()) runix_hotkey_close(n, n->bindings.begin()->first);
        xx_hotkey_manager_v1_destroy(n->manager);
        n->manager = nullptr;
        n->managerName = 0;
        event(n, 0, 0, 0);
    }
    auto seat = n->seats.find(name);
    if (seat != n->seats.end()) {
        n->seats.erase(seat);
        cancelSerialActivations(n);
        if (name == n->seatName) {
            while (!n->bindings.empty()) runix_hotkey_close(n, n->bindings.begin()->first);
            if (n->keyboard) wl_keyboard_release(n->keyboard);
            n->keyboard = nullptr;
            wl_seat_release(n->seat);
            n->seat = nullptr;
            n->seatName = 0;
            if (n->state) xkb_state_unref(n->state);
            if (n->keymap) xkb_keymap_unref(n->keymap);
            n->state = nullptr;
            n->keymap = nullptr;
            if (n->seats.size() == 1) {
                const auto remaining = *n->seats.begin();
                if (remaining.second >= 5) {
                    n->seat = static_cast<wl_seat *>(wl_registry_bind(
                        n->registry, remaining.first, &wl_seat_interface, 5));
                    n->seatName = remaining.first;
                    wl_seat_add_listener(n->seat, &seatListener, n);
                }
            }
            event(n, 0, 0, 0, "xx_seat_lost");
        }
    }
    if (name == n->activationName) {
        while (!n->activations.empty()) cancelActivation(n, n->activations.begin()->first);
        if (n->activation) wl_proxy_marshal_flags(n->activation, 0, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
        n->activation = nullptr;
        n->activationName = 0;
    }
}
const wl_registry_listener registryListener = {global, globalRemove};
void ready(void *data, wl_callback *callback, uint32_t) {
    auto *n = static_cast<Native *>(data);
    wl_callback_destroy(callback);
    n->sync = nullptr;
    event(n, 0, 0, n->manager && n->seat ? 1 : 0);
}
const wl_callback_listener syncListener = {ready};
void cancelActivation(Native *n, uint64_t id) {
    auto it = n->activations.find(id);
    if (it == n->activations.end()) return;
    auto *activation = it->second;
    removeExposureWatcher(activation);
    if (activation->request)
        wl_proxy_marshal_flags(activation->request, 4, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
    n->activations.erase(it);
    delete activation;
}
void cancelSerialActivations(Native *n) {
    for (auto item = n->activations.begin(); item != n->activations.end();) {
        const uint64_t id = item->first;
        if (item->second->serialBound) {
            ++item;
            cancelActivation(n, id);
        } else {
            ++item;
        }
    }
}
void tryActivate(Activation *activation) {
    auto *n = activation->owner;
    if (!runixHotkeyActivationCurrent(n->handle, activation->id)) {
        cancelActivation(n, activation->id);
        return;
    }
    if (activation->token.empty() || activation->objectName.empty()) return;
    QWindow *window = activation->window;
    if (!window) {
        for (QWindow *candidate : QGuiApplication::topLevelWindows()) {
            if (candidate->objectName() == QString::fromUtf8(activation->objectName.c_str())) {
                window = candidate;
                activation->window = candidate;
                break;
            }
        }
    }
    if (!window) return;
    if (!window->isExposed()) {
        if (!activation->exposureWatcher) {
            auto *watcher = new ExposureWatcher(activation, n->lifetime);
            activation->exposureWatcher = watcher;
            window->installEventFilter(watcher);
        }
        return;
    }
    removeExposureWatcher(activation);
    auto *surface = reinterpret_cast<wl_surface *>(window->winId());
    if (!surface) return;
    if (!runixHotkeyActivationCurrent(n->handle, activation->id)) {
        cancelActivation(n, activation->id);
        return;
    }
    wl_proxy_marshal_flags(n->activation, 2, nullptr, 1, 0, activation->token.c_str(), surface);
    wl_display_flush(n->display);
    cancelActivation(n, activation->id);
}
void tokenDone(void *data, wl_proxy *token, const char *value) {
    auto *activation = static_cast<Activation *>(data);
    activation->token = value ? value : "";
    wl_proxy_marshal_flags(token, 4, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
    activation->request = nullptr;
    tryActivate(activation);
}
struct TokenListener { void (*done)(void *, wl_proxy *, const char *); };
const TokenListener tokenListener = {tokenDone};
} // namespace

void *runix_hotkey_new(uintptr_t handle) {
    auto *n = new Native{};
    n->handle = handle;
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
int runix_hotkey_status(void *value) {
    auto *n = static_cast<Native *>(value);
    if (!n->display) return 0;
    if (wl_display_get_error(n->display)) return -1;
    return n->manager && n->seat ? 1 : 0;
}
void runix_hotkey_retire(void *value) {
    auto *n = static_cast<Native *>(value);
    while (!n->bindings.empty()) runix_hotkey_close(n, n->bindings.begin()->first);
    cancelSerialActivations(n);
    if (n->display && !wl_display_get_error(n->display)) wl_display_flush(n->display);
}
int runix_hotkey_bind(void *value, uint64_t id, uint32_t keysym, uint32_t modifiers, const char *description) {
    auto *n = static_cast<Native *>(value);
    if (!n->manager || !n->seat || !keysym || (modifiers & ~15u) || n->bindings.count(id)) return 0;
    auto *proxy = xx_hotkey_manager_v1_create_hotkey(n->manager);
    if (!proxy) return 0;
    auto *b = new Binding{n, id, proxy, n->seat};
    n->bindings.emplace(id, b);
    xx_hotkey_v1_add_listener(proxy, &hotkeyListener, b);
    xx_hotkey_v1_set_description(proxy, description);
    xx_hotkey_v1_set_seat(proxy, n->seat);
    xx_hotkey_v1_set_key_trigger(proxy, keysym, modifiers);
    xx_hotkey_v1_commit(proxy);
    wl_display_flush(n->display);
    return 1;
}
int runix_hotkey_reconfigure(void *value, uint64_t id, uint32_t keysym, uint32_t modifiers, const char *description) {
    auto *n = static_cast<Native *>(value);
    auto item = n->bindings.find(id);
    if (item == n->bindings.end() || !item->second->bound || !keysym || (modifiers & ~15u)) return 0;
    auto *b = item->second;
    xx_hotkey_v1_set_description(b->proxy, description);
    xx_hotkey_v1_set_seat(b->proxy, b->seat);
    xx_hotkey_v1_set_key_trigger(b->proxy, keysym, modifiers);
    xx_hotkey_v1_commit(b->proxy);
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
    xx_hotkey_v1_destroy(b->proxy);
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
int runix_hotkey_activation_prepare(void *value, uint64_t id, uint32_t serial, const char *app_id) {
    auto *n = static_cast<Native *>(value);
    if (!n->activation || !n->seat || n->seats.size() != 1 || !id || !app_id || !*app_id || n->activations.count(id)) return 0;
    auto *activation = new Activation{n, id};
    activation->serialBound = true;
    activation->request = wl_proxy_marshal_flags(n->activation, 1, &tokenInterface, 1, 0, nullptr);
    if (!activation->request) { delete activation; return 0; }
    n->activations.emplace(id, activation);
    QTimer::singleShot(2000, n->lifetime, [n, id]() { cancelActivation(n, id); });
    wl_proxy_add_listener(activation->request,
        reinterpret_cast<void (**)(void)>(const_cast<TokenListener *>(&tokenListener)), activation);
    wl_proxy_marshal_flags(activation->request, 0, nullptr, 1, 0, serial, n->seat);
    wl_proxy_marshal_flags(activation->request, 1, nullptr, 1, 0, app_id);
    wl_proxy_marshal_flags(activation->request, 3, nullptr, 1, 0);
    wl_display_flush(n->display);
    return 1;
}
int runix_hotkey_activation_external(void *value, uint64_t id, const char *token) {
    auto *n = static_cast<Native *>(value);
    if (!n->activation || !id || !token || !*token || n->activations.count(id)) return 0;
    auto *activation = new Activation{n, id};
    activation->token = token;
    n->activations.emplace(id, activation);
    QTimer::singleShot(2000, n->lifetime, [n, id]() { cancelActivation(n, id); });
    return 1;
}
int runix_hotkey_activation_target(void *value, uint64_t id, const char *object_name) {
    auto *n = static_cast<Native *>(value);
    auto item = n->activations.find(id);
    if (item == n->activations.end() || !object_name || !*object_name) return 0;
    auto *activation = item->second;
    removeExposureWatcher(activation);
    activation->window.clear();
    activation->objectName = object_name;
    tryActivate(item->second);
    return 1;
}
void runix_hotkey_activation_cancel(void *value, uint64_t id) {
    cancelActivation(static_cast<Native *>(value), id);
}
void runix_hotkey_delete(void *value) {
    auto *n = static_cast<Native *>(value);
    while (!n->activations.empty()) cancelActivation(n, n->activations.begin()->first);
    delete n->lifetime;
    n->lifetime = nullptr;
    while (!n->bindings.empty()) runix_hotkey_close(n, n->bindings.begin()->first);
    if (n->sync) wl_callback_destroy(n->sync);
    if (n->activation) wl_proxy_marshal_flags(n->activation, 0, nullptr, 1, WL_MARSHAL_FLAG_DESTROY);
    if (n->manager) xx_hotkey_manager_v1_destroy(n->manager);
    if (n->keyboard) wl_keyboard_release(n->keyboard);
    if (n->seat) wl_seat_release(n->seat);
    if (n->state) xkb_state_unref(n->state);
    if (n->keymap) xkb_keymap_unref(n->keymap);
    if (n->context) xkb_context_unref(n->context);
    if (n->registry) wl_registry_destroy(n->registry);
    delete n;
}
