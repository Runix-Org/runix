#ifndef RUNIX_CALCULATOR_DATES_H
#define RUNIX_CALCULATOR_DATES_H

#include <libqalculate/QalculateDateTime.h>
#include <libqalculate/Function.h>
#include <string_view>

namespace {
// Native dates retain local civil fields, not an offset/fold identity. The
// inspected UTC-to-local path can use the wrong DST offset near a transition.
// Compare explicit ISO zones against native civil-day arithmetic before using
// that lossy representation. No TZ/locale mutation or mathematical text parse.
bool accurate_date_offset(const QalculateDateTime &date) {
    std::string_view text(date.parsed_string);
    while (!text.empty() && std::isspace(static_cast<unsigned char>(text.front()))) text.remove_prefix(1);
    while (!text.empty() && std::isspace(static_cast<unsigned char>(text.back()))) text.remove_suffix(1);
    if (text.empty()) return true;
    size_t start = std::string::npos;
    int offset = 0;
    const auto time = text.find('T');
    const auto colon = text.find(':');
    const auto clock = time != std::string::npos ? time : colon;
    const auto sign = text.find_last_of("+-");
    if (clock != std::string::npos && sign != std::string::npos && sign > clock) {
        start = sign;
        int hours = 0, minutes = 0;
        bool minute_part = false;
        for (size_t i = start + 1; i < text.size(); ++i) {
            const char c = text[i];
            if (c == ':' && !minute_part) { minute_part = true; continue; }
            if (c < '0' || c > '9') return true; // Not native numeric-zone syntax.
            if (minute_part) minutes = minutes * 10 + c - '0';
            else hours = hours * 10 + c - '0';
        }
        offset = (hours * 60 + minutes) * (text[start] == '-' ? -1 : 1);
    } else {
        struct Zone { const char *name; int minutes; };
        static constexpr Zone zones[] = {
            {"Z", 0}, {"z", 0}, {"GMT", 0}, {"UTC", 0}, {"WET", 0},
            {"CET", 60}, {"WEST", 60}, {"CEST", 120}, {"EET", 120},
            {"EEST", 180}, {"CT", 480}, {"CST", 480}, {"JST", 540},
            {"EDT", -240}, {"EST", -300}, {"PDT", -420}, {"MST", -420}, {"PST", -480},
        };
        for (const auto &zone : zones) {
            const auto length = std::strlen(zone.name);
            if (text.size() >= length && text.compare(text.size() - length, length, zone.name) == 0) {
                start = text.size() - length;
                offset = zone.minutes;
                break;
            }
        }
    }
    if (start == std::string::npos) return true; // Local date, no explicit zone.
    QalculateDateTime wall;
    if (!wall.set(std::string(text.substr(0, start)))) return false;
    const QalculateDateTime epoch(1970, 1, 1);
    Number expected = epoch.daysTo(wall, 1, true, true);
    expected *= 86400;
    expected -= offset * 60;
    return expected == date.timestamp();
}

// Also cover dates obtained by evaluating an already validated argument (for
// example an immutable system formula), not just literals in the input tree.
class CheckedDateArgument final : public DateArgument {
public:
    explicit CheckedDateArgument(const DateArgument *original) : DateArgument(original) {}
    Argument *copy() const override { return new CheckedDateArgument(this); }
    bool subtest(MathStructure &value, const EvaluationOptions &options) const override {
        return DateArgument::subtest(value, options) && accurate_date_offset(*value.datetime());
    }
};

void guard_date_arguments(Calculator &calculator) {
    for (size_t index = 0; auto *function = calculator.getFunction(index); ++index) {
        for (size_t i = 1; i <= function->lastArgumentDefinitionIndex(); ++i) {
            auto *argument = function->getArgumentDefinition(i);
            if (argument && argument->type() == ARGUMENT_TYPE_DATE)
                function->setArgumentDefinition(i,
                    new CheckedDateArgument(static_cast<DateArgument *>(argument)));
        }
    }
}
}
#endif
