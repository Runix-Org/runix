#include "native_dialog.h"
#include "protocols/generated/xdg-activation-v1-client-protocol.h"
#include "protocols/generated/xdg-foreign-unstable-v2-client-protocol.h"
#include <QtCore/QMetaObject>
#include <QtCore/QTimer>
#include <QtGui/QGuiApplication>
#include <QtGui/QWindow>
#include <QtCore/QPointer>
#include <QtCore/QDebug>
#include <QtGui/qguiapplication_platform.h>
#include <wayland-client.h>
#include <algorithm>
#include <atomic>
#include <unordered_map>
#include <cstring>
#include <string>

extern "C" void runixHotkeyDialogReady(uintptr_t, const char *, const char *);

namespace {
struct DialogRequest {
	uintptr_t id;
	uintptr_t handle;
	wl_display *display = nullptr;
	wl_registry *registry = nullptr;
	wl_callback *sync = nullptr;
	xdg_activation_v1 *activation = nullptr;
	xdg_activation_token_v1 *tokenRequest = nullptr;
	zxdg_exporter_v2 *exporter = nullptr;
	zxdg_exported_v2 *exported = nullptr;
	QPointer<QWindow> window;
	wl_surface *surface = nullptr;
	uint32_t serial = 0;
	wl_seat *seat = nullptr;
	std::string parent;
	std::string activationToken;
	bool exportFinished = false;
	bool activationFinished = false;
	bool callbackSent = false;
};
std::unordered_map<uintptr_t, DialogRequest *> requests;
std::atomic<uintptr_t> nextToken{1};

void destroy(DialogRequest *request) {
	if (request->exported) zxdg_exported_v2_destroy(request->exported);
	if (request->exporter) zxdg_exporter_v2_destroy(request->exporter);
	if (request->tokenRequest) xdg_activation_token_v1_destroy(request->tokenRequest);
	if (request->activation) xdg_activation_v1_destroy(request->activation);
	if (request->sync) wl_callback_destroy(request->sync);
	if (request->registry) wl_registry_destroy(request->registry);
	if (request->display && !wl_display_get_error(request->display)) wl_display_flush(request->display);
	delete request;
}

void finish(uintptr_t id) {
	const auto found = requests.find(id);
	if (found == requests.end() || found->second->callbackSent) return;
	auto *request = found->second;
	request->callbackSent = true;
	if (request->parent.empty()) qWarning("No usable xdg-foreign handle; using an empty portal parent.");
	if (request->activationToken.empty())
		qWarning("No Wayland activation token is available for portal configuration.");
	if (request->tokenRequest) {
		xdg_activation_token_v1_destroy(request->tokenRequest);
		request->tokenRequest = nullptr;
	}
	runixHotkeyDialogReady(request->handle, request->parent.c_str(), request->activationToken.c_str());
}

void finishIfReady(DialogRequest *request) {
	if (request->exportFinished && request->activationFinished) finish(request->id);
}

bool contextStillCurrent(const DialogRequest *request) {
	auto *native = qGuiApp->nativeInterface<QNativeInterface::QWaylandApplication>();
	return request->window && QGuiApplication::focusWindow() == request->window && native
		&& native->lastInputSerial() == request->serial && native->lastInputSeat() == request->seat;
}

void tokenDone(void *data, xdg_activation_token_v1 *tokenRequest, const char *token) {
	auto *request = static_cast<DialogRequest *>(data);
	if (requests.find(request->id) != requests.end()) {
		request->activationToken = contextStillCurrent(request) && token ? token : "";
		request->activationFinished = true;
		xdg_activation_token_v1_destroy(tokenRequest);
		request->tokenRequest = nullptr;
		finishIfReady(request);
		return;
	}
	xdg_activation_token_v1_destroy(tokenRequest);
}
const xdg_activation_token_v1_listener tokenListener = {tokenDone};

void exportedHandle(void *data, zxdg_exported_v2 *, const char *handle) {
	auto *request = static_cast<DialogRequest *>(data);
	if (requests.find(request->id) == requests.end()) return;
	if (request->window && request->surface && handle
		&& reinterpret_cast<wl_surface *>(request->window->winId()) == request->surface)
		request->parent = std::string("wayland:") + handle;
	request->exportFinished = true;
	finishIfReady(request);
}
const zxdg_exported_v2_listener exportedListener = {exportedHandle};

void syncDone(void *data, wl_callback *callback, uint32_t) {
	auto *request = static_cast<DialogRequest *>(data);
	request->sync = nullptr;
	wl_callback_destroy(callback);
	if (!request->activation) request->activationFinished = true;
	if (!request->exporter) request->exportFinished = true;
	finishIfReady(request);
}
const wl_callback_listener syncListener = {syncDone};

void global(void *data, wl_registry *registry, uint32_t name, const char *interface, uint32_t version) {
	auto *request = static_cast<DialogRequest *>(data);
	if (std::strcmp(interface, "xdg_activation_v1") == 0 && !request->activation) {
		if (!contextStillCurrent(request)) {
			request->activationFinished = true;
			finishIfReady(request);
			return;
		}
		request->activation = static_cast<xdg_activation_v1 *>(wl_registry_bind(
			registry, name, &xdg_activation_v1_interface, std::min(version, 1u)));
		if (!request->activation) {
			request->activationFinished = true;
			return;
		}
		request->tokenRequest = xdg_activation_v1_get_activation_token(request->activation);
		if (!request->tokenRequest) {
			request->activationFinished = true;
			return;
		}
		xdg_activation_token_v1_add_listener(request->tokenRequest, &tokenListener, request);
		if (request->serial && request->seat)
			xdg_activation_token_v1_set_serial(request->tokenRequest, request->serial, request->seat);
		xdg_activation_token_v1_set_app_id(request->tokenRequest, "runix");
		xdg_activation_token_v1_commit(request->tokenRequest);
	} else if (std::strcmp(interface, "zxdg_exporter_v2") == 0 && !request->exporter) {
		request->exporter = static_cast<zxdg_exporter_v2 *>(wl_registry_bind(
			registry, name, &zxdg_exporter_v2_interface, std::min(version, 1u)));
		if (!request->exporter || !request->surface) {
			request->exportFinished = true;
			finishIfReady(request);
			return;
		}
		request->exported = zxdg_exporter_v2_export_toplevel(request->exporter, request->surface);
		if (!request->exported || zxdg_exported_v2_add_listener(
			request->exported, &exportedListener, request) != 0) {
			request->exportFinished = true;
			finishIfReady(request);
			return;
		}
	}
	wl_display_flush(request->display);
}
void globalRemove(void *, wl_registry *, uint32_t) {}
const wl_registry_listener registryListener = {global, globalRemove};

void releaseOnGui(uintptr_t id, bool cancelled) {
	const auto found = requests.find(id);
	if (found == requests.end()) return;
	auto *request = found->second;
	if (cancelled && !request->callbackSent) finish(id);
	requests.erase(id);
	destroy(request);
}
}

extern "C" uintptr_t runix_hotkey_dialog_begin(uintptr_t handle) {
	if (!qApp) return 0;
	auto id = nextToken.fetch_add(1);
	if (!id) id = nextToken.fetch_add(1);
	QMetaObject::invokeMethod(qApp, [id, handle]() {
		auto *native = qGuiApp->nativeInterface<QNativeInterface::QWaylandApplication>();
		if (!native || !native->display()) {
			runixHotkeyDialogReady(handle, "", "");
			return;
		}
		auto *request = new DialogRequest;
		request->id = id;
		request->handle = handle;
		request->display = native->display();
		request->window = QGuiApplication::focusWindow();
	request->serial = native->lastInputSerial();
	request->seat = native->lastInputSeat();
	if (!request->window) {
		delete request;
		runixHotkeyDialogReady(handle, "", "");
		return;
	}
	request->surface = reinterpret_cast<wl_surface *>(request->window->winId());
	request->exportFinished = request->surface == nullptr;
		request->registry = wl_display_get_registry(request->display);
		if (!request->registry) {
			delete request;
			runixHotkeyDialogReady(handle, "", "");
			return;
		}
		requests.emplace(id, request);
		QObject::connect(request->window, &QObject::destroyed, qApp, [id]() {
			releaseOnGui(id, true);
		});
		wl_registry_add_listener(request->registry, &registryListener, request);
		request->sync = wl_display_sync(request->display);
		if (request->sync) wl_callback_add_listener(request->sync, &syncListener, request);
		wl_display_flush(request->display);
		QTimer::singleShot(2000, qApp, [id]() {
			if (requests.find(id) != requests.end()) finish(id);
		});
	}, Qt::QueuedConnection);
	return id;
}

extern "C" void runix_hotkey_dialog_cancel(uintptr_t id) {
    if (!qApp || !id) return;
    QMetaObject::invokeMethod(qApp, [id]() { releaseOnGui(id, true); }, Qt::QueuedConnection);
}

extern "C" void runix_hotkey_dialog_release(uintptr_t id) {
    if (!qApp || !id) return;
    QMetaObject::invokeMethod(qApp, [id]() { releaseOnGui(id, false); }, Qt::QueuedConnection);
}
