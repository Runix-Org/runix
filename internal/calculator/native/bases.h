#ifndef RUNIX_CALCULATOR_BASES_H
#define RUNIX_CALCULATOR_BASES_H

#include <cmath>
#include <string_view>

namespace {
// Zero leaves ordinary native unit conversions alone; -1 rejects a malformed
// reserved output target. No target is evaluated or passed to qalc commands.
int output_base(std::string_view target) {
    const auto end = target.find_first_not_of("abcdefghijklmnopqrstuvwxyz");
    const auto name = target.substr(0, end);
    int base = 0;
    if (name == "hex") base = 16;
    else if (name == "bin") base = 2;
    else if (name == "oct") base = 8;
    else if (name == "dec") base = 10;
    else if (name != "base") return 0;
    if (base) return end == std::string_view::npos ? base : -1;
    if (end == std::string_view::npos || target.find_first_of(" \t\r\n", end) != end) return -1;
    const auto digits = target.find_first_not_of(" \t\r\n", end);
    if (digits == std::string_view::npos || target.size() - digits > 2) return -1;
    for (size_t i = digits; i < target.size(); ++i) {
        if (target[i] < '0' || target[i] > '9') return -1;
        base = base * 10 + target[i] - '0';
    }
    return base >= 2 && base <= 36 ? base : -1;
}

// Number::print can expand much further in binary than in decimal. Check the
// selected radix before allocating strings, including non-scientific floats.
bool base_output_bounded(const Number &number, int base) {
    if (number.isRational()) {
        const auto &rational = number.internalRational();
        return mpz_sizeinbase(mpq_numref(rational), base) +
            mpz_sizeinbase(mpq_denref(rational), base) + 32 <= payload_limit;
    }
    const double bits = (payload_limit - 32) * std::log2(base);
    for (const auto *value : {&number.internalLowerFloat(), &number.internalUpperFloat()}) {
        if (!mpfr_number_p(*value)) return false;
        if (mpfr_zero_p(*value)) continue;
        const auto exponent = mpfr_get_exp(*value);
        if (exponent > bits || exponent < -bits) return false;
    }
    return true;
}
}
#endif
