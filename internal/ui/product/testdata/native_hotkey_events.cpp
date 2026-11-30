#include <cassert>
#include <cstdint>
#include <vector>

struct ObservedEvent {
    uint64_t id;
    int kind;
    uint32_t reason;
};
static std::vector<ObservedEvent> observed;

extern "C" void runixHotkeyEvent(uintptr_t, uint64_t id, int kind, uint32_t reason, const char *) {
    observed.push_back({id, kind, reason});
}

#include "../native_hotkey.cpp"

int main() {
    Native native{7};
    Binding first{&native, 1, nullptr};
    Binding second{&native, 2, nullptr};
    native.bindings.emplace(first.id, &first);
    native.bindings.emplace(second.id, &second);

    // A bound candidate remains inert until its own registration is selected.
    bound(&first, nullptr);
    pressed(&first, nullptr, 100, 0);
    assert(observed.size() == 1 && observed.back().kind == 1);
    released(&first, nullptr, 0, 0);
    runix_hotkey_select(&native, first.id);
    pressed(&first, nullptr, 101, 0);
    assert(observed.size() == 2 && observed.back().id == first.id && observed.back().reason == 101);

    // Selection belongs to each binding, and repeat filtering is per binding.
    bound(&second, nullptr);
    runix_hotkey_select(&native, second.id);
    pressed(&second, nullptr, 201, 0);
    pressed(&second, nullptr, 202, 0);
    assert(observed.size() == 4 && observed.back().id == second.id && observed.back().reason == 201);
    released(&first, nullptr, 0, 0);
    pressed(&first, nullptr, 102, 0);
    assert(observed.size() == 5 && observed.back().id == first.id && observed.back().reason == 102);

    // Revoking one selected registration cannot disable another.
    revoked(&second, nullptr, 3, "mock revoke");
    assert(observed.back().id == second.id && observed.back().kind == 3);
    released(&second, nullptr, 0, 0);
    pressed(&second, nullptr, 203, 0);
    released(&first, nullptr, 0, 0);
    pressed(&first, nullptr, 103, 0);
    assert(observed.size() == 7 && observed.back().id == first.id && observed.back().reason == 103);

    // Close removes one exact registration; the other remains selected.
    native.bindings.erase(second.id);
    second.bound = false;
    second.selected = false;
    released(&second, nullptr, 0, 0);
    pressed(&second, nullptr, 204, 0);
    released(&first, nullptr, 0, 0);
    pressed(&first, nullptr, 104, 0);
    assert(observed.size() == 8 && observed.back().id == first.id && observed.back().reason == 104);
    return 0;
}
