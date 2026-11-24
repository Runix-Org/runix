#ifndef RUNIX_CALCULATOR_PRESENTATION_H
#define RUNIX_CALCULATOR_PRESENTATION_H

#include <QLocale>
#include <QDate>
#include <QTime>
#include <array>
#include <limits>

namespace {
// Only evaluated, already formatted leaves are changed. The native tree still
// owns operators, separators, functions and units; no completed expression is
// scanned or reparsed, and this presentation tree is never evaluated again.
class Presentation {
    using Digits = std::array<std::string, 10>;
    QLocale time_locale = QLocale::c();
    bool neutral_time = true;
    std::string monetary_decimal = ".";
    Digits numeric_digits = digits("0"), monetary_digits = digits("0"), time_digits = digits("0");

    static Digits digits(const std::string &zero) {
        Digits result;
        const auto points = QString::fromStdString(zero.empty() ? "0" : zero).toUcs4();
        const char32_t first = points.isEmpty() ? U'0' : points.front();
        for (size_t i = 0; i < result.size(); ++i) {
            const char32_t point = first + i;
            result[i] = QString::fromUcs4(&point, 1).toStdString();
        }
        return result;
    }

    static std::string number(const Number &value, const PrintOptions &options, const Digits &digit) {
        auto text = value.print(options);
        if (digit[0] == "0") return text;
        std::string result;
        result.reserve(text.size() * digit[0].size());
        for (const unsigned char c : text) {
            if (c >= '0' && c <= '9') result += digit[c - '0'];
            else result += c;
        }
        return result;
    }

    std::string date(const QalculateDateTime &value, PrintOptions options) const {
        const QDate day(static_cast<int>(value.year()), value.month(), value.day());
        auto text = time_locale.toString(day, QLocale::LongFormat);
        if (value.timeIsSet()) {
            // QTime formats civil fields without applying a time zone. Drop the
            // optional zone token: native dates have no retained offset/fold.
            // Render seconds from Number, not a millisecond/double conversion.
            options.decimalpoint_sign = time_locale.decimalPoint().toStdString();
            options.number_fraction_format = FRACTION_DECIMAL;
            auto seconds = number(value.second(), options, time_digits);
            if (value.second().isLessThan(10)) seconds.insert(0, time_digits[0]);
            const auto pattern = time_locale.timeFormat(QLocale::LongFormat);
            QString civil;
            bool quoted = false, has_seconds = false;
            for (qsizetype i = 0; i < pattern.size();) {
                const auto token = pattern[i];
                if (token == QLatin1Char('\'')) {
                    civil += token;
                    if (i + 1 < pattern.size() && pattern[i + 1] == token) {
                        civil += token;
                        i += 2;
                        continue;
                    }
                    quoted = !quoted;
                    ++i;
                } else if (!quoted && (token == QLatin1Char('t') || token == QLatin1Char('s'))) {
                    while (i < pattern.size() && pattern[i] == token) ++i;
                    if (token == QLatin1Char('s')) {
                        civil += QLatin1Char('\'') + QString::fromStdString(seconds) + QLatin1Char('\'');
                        has_seconds = true;
                    }
                } else {
                    civil += token;
                    ++i;
                }
            }
            if (!has_seconds) civil += " '" + QString::fromStdString(seconds) + "'";
            text += QLatin1Char(' ') + time_locale.toString(
                QTime(value.hour(), value.minute()), civil.trimmed());
        }
        return '"' + text.toStdString() + '"';
    }

    static bool currency_factor(const MathStructure &value) {
        if (value.isUnit()) return value.unit()->isCurrency();
        if (value.type() != STRUCT_MULTIPLICATION && value.type() != STRUCT_DIVISION &&
            value.type() != STRUCT_INVERSE && value.type() != STRUCT_POWER) return false;
        // Exponents remain ordinary numbers, even on a currency unit.
        const size_t count = value.type() == STRUCT_POWER ? std::min<size_t>(1, value.size()) : value.size();
        for (size_t i = 0; i < count; ++i) if (currency_factor(value[i])) return true;
        return false;
    }

public:
    void configure(const runix_calculator_print_options *options) {
        const auto value = [](const char *text, const char *fallback) {
            return std::string(text && *text ? text : fallback);
        };
        const auto locale = value(options ? options->time_locale : nullptr, "C");
        neutral_time = locale == "C" || locale == "POSIX";
        time_locale = neutral_time ? QLocale::c() : QLocale(QString::fromStdString(locale));
        numeric_digits = digits(value(options ? options->zero_digit : nullptr, "0"));
        monetary_digits = digits(value(options ? options->monetary_zero_digit : nullptr, "0"));
        time_digits = digits(time_locale.zeroDigit().toStdString());
        monetary_decimal = value(options ? options->monetary_decimal_point : nullptr, ".");
    }

    bool render(MathStructure &value, const PrintOptions &options, size_t &bytes,
                bool monetary = false, bool root = true) const {
        std::string text;
        if (value.type() == STRUCT_INVERSE && numeric_digits[0] != "0") {
            // Both are child containers. Make the printer's implicit numerator
            // an explicit typed leaf so its digit follows the numeric policy.
            value.insertChild(MathStructure(1), 1);
            value.setType(STRUCT_DIVISION);
        }
        if (value.isNumber()) {
            const auto &digit = monetary ? monetary_digits : numeric_digits;
            // Leave ordinary native numeric nodes intact whenever their native
            // options already express the requested convention.
            if (digit[0] == "0" && (!monetary || monetary_decimal == options.decimalpoint_sign)) return true;
            auto leaf_options = options;
            if (monetary) leaf_options.decimalpoint_sign = monetary_decimal;
            text = number(value.number(), leaf_options, digit);
            if (!root && (value.number().isNegative() || value.number().isComplex() ||
                          (value.number().isRational() && !value.number().isInteger())))
                text = '(' + text + ')';
        } else if (value.isDateTime() && !neutral_time) {
            text = date(*value.datetime(), options);
        } else {
            const bool money = currency_factor(value);
            for (size_t i = 0; i < value.size(); ++i) {
                const bool magnitude = money && value.type() != STRUCT_POWER;
                if (value.type() == STRUCT_MULTIPLICATION && value.size() == 2 &&
                    value[1 - i].isUnit() && value[1 - i].unit()->isCurrency() &&
                    (value[i].isNumber() || (value[i].type() == STRUCT_NEGATE && value[i][0].isNumber())) &&
                    value[i].isApproximate() && value[i].precision() < 0 && !options.preserve_precision &&
                    (!options.use_max_decimals || options.max_decimals < 0) &&
                    (!options.use_min_decimals || options.min_decimals <= 0)) {
                    // Match libqalculate's scalar-currency print policy before
                    // replacing a numeric leaf (MathStructure-print.cc).
                    auto amount_options = options;
                    amount_options.use_max_decimals = true;
                    amount_options.max_decimals = 4;
                    const auto &amount = value[i].isNumber() ? value[i].number() : value[i][0].number();
                    if (amount >= 1000000L) amount_options.max_decimals = 0;
                    else if (amount >= 10000L) amount_options.max_decimals = 2;
                    else if (amount.isFraction()) {
                        Number magnitude(amount);
                        magnitude.log(10);
                        magnitude.trunc();
                        if (magnitude < -1) amount_options.max_decimals = 4 - magnitude.intValue();
                    }
                    amount_options.max_decimals = std::min(amount_options.max_decimals, CALCULATOR->getPrecision());
                    if (amount_options.max_decimals > 2) {
                        amount_options.use_min_decimals = true;
                        amount_options.min_decimals = amount_options.max_decimals - 2;
                    }
                    amount_options.show_ending_zeroes = false;
                    if (!render(value[i], amount_options, bytes, true, false)) return false;
                } else if (!render(value[i], options, bytes, magnitude, false)) return false;
            }
            return true;
        }
        if (text.size() > payload_limit - bytes) return false;
        bytes += text.size();
        value.set(std::move(text), true, true);
        return true;
    }
};
}
#endif
