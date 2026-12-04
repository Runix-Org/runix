#include <QtCore/QCoreApplication>
#include <wayland-server.h>
#include <wayland-server-protocol.h>
#include <sys/socket.h>
#include <poll.h>
#include <cassert>
#include <array>
#include <cstdint>
#include <string>
#include <vector>
#include "../protocols/generated/xx-hotkey-v1-server-protocol.h"

struct ObservedEvent { uint64_t id; int kind; uint32_t reason; };
static std::vector<ObservedEvent> observed;
extern "C" void runixHotkeyEvent(uintptr_t, uint64_t id, int kind, uint32_t reason,
                                  const char *, uint32_t) {
    observed.push_back({id, kind, reason});
}
extern "C" int runixHotkeyActivationCurrent(uintptr_t, uint64_t) { return 0; }
#include "../native_hotkey.cpp"

struct Server;
struct ServerBinding {
    Server *server = nullptr;
    wl_resource *resource = nullptr;
    wl_resource *seat = nullptr;
    uint32_t pendingKey = 0;
    uint32_t pendingMods = 0;
    uint32_t effectiveKey = 0;
    uint32_t effectiveMods = 0;
    std::string pendingDescription;
    std::string effectiveDescription;
    unsigned dirty = 0;
    unsigned commits = 0;
    bool active = false;
};
struct Server {
    wl_display *display = nullptr;
    wl_global *manager = nullptr;
    wl_resource *identifiedManager = nullptr;
    std::array<ServerBinding, 4> bindings;
    unsigned created = 0;
    unsigned destroyed = 0;
    unsigned appIDs = 0;
    bool denyNext = false;
};
static ServerBinding *binding(wl_resource *resource) {
    return static_cast<ServerBinding *>(wl_resource_get_user_data(resource));
}
static void bindingDestroyed(wl_resource *resource) {
    auto *value = binding(resource);
    value->resource = nullptr;
    value->active = false;
    value->server->destroyed++;
}
static void destroyBinding(wl_client *, wl_resource *resource) { wl_resource_destroy(resource); }
static void description(wl_client *, wl_resource *resource, const char *text) {
    auto *value = binding(resource);
    value->pendingDescription = text;
    value->dirty |= 1;
}
static void setSeat(wl_client *, wl_resource *resource, wl_resource *seat) {
    assert(seat);
    auto *value = binding(resource);
    if (value->seat) assert(value->seat == seat);
    value->seat = seat;
    value->dirty |= 2;
}
static void keyTrigger(wl_client *, wl_resource *resource, uint32_t key, uint32_t mods) {
    assert(key && !(mods & ~15u));
    auto *value = binding(resource);
    value->pendingKey = key;
    value->pendingMods = mods;
    value->dirty |= 4;
}
static void buttonTrigger(wl_client *, wl_resource *, uint32_t, uint32_t) { assert(false); }
static void commit(wl_client *, wl_resource *resource) {
    auto *value = binding(resource);
    // Every attempt must overwrite all retained protocol setters, including after denial.
    assert(value->dirty == 7);
    value->dirty = 0;
    value->commits++;
    if (value->server->denyNext) {
        value->server->denyNext = false;
        xx_hotkey_v1_send_denied(resource, XX_HOTKEY_V1_DENY_REASON_ALREADY_BOUND, "Localized advisory");
        return;
    }
    value->effectiveKey = value->pendingKey;
    value->effectiveMods = value->pendingMods;
    value->effectiveDescription = value->pendingDescription;
    value->active = true;
    xx_hotkey_v1_send_bound(resource);
}
static const struct xx_hotkey_v1_interface bindingImplementation = {
    destroyBinding, description, setSeat, keyTrigger, buttonTrigger, commit,
};
static void destroyManager(wl_client *, wl_resource *resource) {
    auto *server = static_cast<Server *>(wl_resource_get_user_data(resource));
    if (server->identifiedManager == resource) server->identifiedManager = nullptr;
    wl_resource_destroy(resource);
}
static void appID(wl_client *, wl_resource *resource, const char *id) {
    auto *server = static_cast<Server *>(wl_resource_get_user_data(resource));
    assert(!server->identifiedManager && server->created == server->destroyed);
    server->identifiedManager = resource;
    assert(std::string(id) == "runix");
    server->appIDs++;
}
static void createBinding(wl_client *client, wl_resource *manager, uint32_t id) {
    auto *server = static_cast<Server *>(wl_resource_get_user_data(manager));
    assert(server->identifiedManager == manager && server->created < server->bindings.size());
    auto &value = server->bindings[server->created++];
    value.server = server;
    value.resource = wl_resource_create(client, &xx_hotkey_v1_interface, 1, id);
    assert(value.resource);
    wl_resource_set_implementation(value.resource, &bindingImplementation, &value, bindingDestroyed);
}
static const struct xx_hotkey_manager_v1_interface managerImplementation = {
    destroyManager, appID, createBinding,
};
static void bindManager(wl_client *client, void *data, uint32_t version, uint32_t id) {
    auto *resource = wl_resource_create(client, &xx_hotkey_manager_v1_interface, version, id);
    assert(resource);
    wl_resource_set_implementation(resource, &managerImplementation, data, nullptr);
}
static void unsupportedSeatObject(wl_client *, wl_resource *, uint32_t) { assert(false); }
static void releaseSeat(wl_client *, wl_resource *resource) { wl_resource_destroy(resource); }
static const struct wl_seat_interface seatImplementation = {
    unsupportedSeatObject, unsupportedSeatObject, unsupportedSeatObject, releaseSeat,
};
static void bindSeat(wl_client *client, void *, uint32_t version, uint32_t id) {
    auto *resource = wl_resource_create(client, &wl_seat_interface, version, id);
    assert(resource);
    wl_resource_set_implementation(resource, &seatImplementation, nullptr, nullptr);
    wl_seat_send_capabilities(resource, 0);
    wl_seat_send_name(resource, "private-seat");
}
static void pump(Server &server, wl_display *client) {
    for (unsigned step = 0; step < 16; ++step) {
        assert(wl_display_flush(client) >= 0);
        assert(wl_event_loop_dispatch(wl_display_get_event_loop(server.display), 0) >= 0);
        wl_display_flush_clients(server.display);
        pollfd fd{wl_display_get_fd(client), POLLIN, 0};
        const int ready = poll(&fd, 1, 0);
        assert(ready >= 0);
        if (ready) assert(wl_display_dispatch(client) >= 0);
        else assert(wl_display_dispatch_pending(client) >= 0);
        assert(wl_display_get_error(client) == 0);
    }
}
int main(int argc, char **argv) {
    QCoreApplication app(argc, argv);
    Server server;
    server.display = wl_display_create();
    assert(server.display);
    server.manager = wl_global_create(server.display, &xx_hotkey_manager_v1_interface, 1, &server, bindManager);
    assert(server.manager);
    auto *seatGlobal = wl_global_create(server.display, &wl_seat_interface, 5, &server, bindSeat);
    assert(seatGlobal);
    int sockets[2];
    assert(socketpair(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0, sockets) == 0);
    assert(wl_client_create(server.display, sockets[0]));
    auto *client = wl_display_connect_to_fd(sockets[1]);
    assert(client);
    auto *native = new Native{};
    native->display = client;
    native->registry = wl_display_get_registry(client);
    wl_registry_add_listener(native->registry, &registryListener, native);
    pump(server, client);
    assert(native->manager && native->seat && server.appIDs == 1);
    assert(runix_hotkey_status(native) == 1);

    assert(runix_hotkey_bind(native, 41, 'u', 7, "Original"));
    pump(server, client);
    auto &first = server.bindings[0];
    auto *identity = first.resource;
    assert(first.active && first.effectiveKey == 'u' && first.effectiveMods == 7);
    assert(!native->bindings.at(41)->selected);
    runix_hotkey_select(native, 41);

    server.denyNext = true;
    assert(runix_hotkey_reconfigure(native, 41, 'i', 3, "Rejected"));
    pump(server, client);
    assert(server.created == 1 && first.resource == identity && first.commits == 2);
    assert(first.effectiveKey == 'u' && first.effectiveMods == 7 && first.effectiveDescription == "Original");
    assert(first.pendingKey == 'i' && first.pendingDescription == "Rejected");
    assert(native->bindings.at(41)->bound && native->bindings.at(41)->selected);
    assert(observed.back().kind == 2 && observed.back().reason == XX_HOTKEY_V1_DENY_REASON_ALREADY_BOUND);

    assert(runix_hotkey_reconfigure(native, 41, 'o', 5, "Accepted"));
    pump(server, client);
    assert(server.created == 1 && first.resource == identity && first.commits == 3);
    assert(first.effectiveKey == 'o' && first.effectiveMods == 5 && first.effectiveDescription == "Accepted");
    assert(runix_hotkey_reconfigure(native, 41, 'u', 7, "Original"));
    pump(server, client);
    assert(first.resource == identity && first.effectiveKey == 'u' && first.effectiveDescription == "Original");

    assert(runix_hotkey_bind(native, 42, 'p', 7, "Independent"));
    pump(server, client);
    runix_hotkey_select(native, 42);
    xx_hotkey_v1_send_revoked(identity, "Private policy withdrawal");
    pump(server, client);
    assert(native->bindings.count(41) == 0 && native->bindings.count(42) == 1);
    assert(first.resource == nullptr && !first.active && server.destroyed == 1);
    assert(native->bindings.at(42)->selected);

    const auto previousEvents = observed.size();
    wl_global_remove(server.manager);
    pump(server, client);
    assert(!native->manager && native->bindings.empty() && server.destroyed == 2);
    for (size_t i = previousEvents; i < observed.size(); ++i) assert(observed[i].kind != 3);
    assert(observed.back().kind == 0 && observed.back().reason == 0);

    // Rediscovery uses the same live display after all previous objects are gone.
    server.manager = wl_global_create(server.display, &xx_hotkey_manager_v1_interface, 1, &server, bindManager);
    pump(server, client);
    assert(runix_hotkey_status(native) == 1 && server.appIDs == 2);
    assert(runix_hotkey_bind(native, 43, 'q', 7, "Restored"));
    pump(server, client);
    const auto beforeSeatLoss = observed.size();
    wl_global_remove(seatGlobal);
    pump(server, client);
    assert(runix_hotkey_status(native) == 0 && native->bindings.empty() && server.destroyed == 3);
    for (size_t i = beforeSeatLoss; i < observed.size(); ++i) assert(observed[i].kind != 3);
    assert(observed.back().kind == 0 && observed.back().reason == 0);
    seatGlobal = wl_global_create(server.display, &wl_seat_interface, 5, &server, bindSeat);
    pump(server, client);
    assert(runix_hotkey_status(native) == 1);
    assert(runix_hotkey_bind(native, 44, 'r', 7, "Retire barrier"));
    pump(server, client);
    runix_hotkey_retire(native);
    pump(server, client);
    assert(native->bindings.empty() && server.destroyed == 4);
    assert(runix_hotkey_status(native) == 1);

    runix_hotkey_delete(native);
    assert(wl_display_flush(client) >= 0);
    assert(wl_event_loop_dispatch(wl_display_get_event_loop(server.display), 0) >= 0);
    wl_display_disconnect(client);
    wl_display_destroy_clients(server.display);
    wl_display_destroy(server.display);
    return 0;
}
