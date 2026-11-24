#include "catalog.h"

#include <QLocale>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QStringList>
#include <cstdlib>
#include <cstring>

extern "C" char *runix_locale_catalog(size_t *size) {
    // MIQT v0.15 MatchingLocales returns value copies of Go wrappers while
    // finalizers own the original wrappers. Keep the Qt value list native.
    const auto locales = QLocale::matchingLocales(QLocale::AnyLanguage, QLocale::AnyScript, QLocale::AnyTerritory);
    QJsonArray choices;
    for (const auto &locale : locales) {
        if (locale.language() == QLocale::C) continue;
        const auto language = QLocale::languageToString(locale.language());
        const auto territory = QLocale::territoryToString(locale.territory());
        const auto script = QLocale::scriptToString(locale.script());
        QStringList parts{QLocale::languageToCode(locale.language())};
        const auto bcp = locale.bcp47Name().split('-');
        const bool explicit_script = bcp.size() > 1 && bcp[1].size() == 4;
        if (explicit_script) parts.append(QLocale::scriptToCode(locale.script()));
        const auto region_code = QLocale::territoryToCode(locale.territory());
        if (!region_code.isEmpty()) parts.append(region_code);
        const auto code = parts.join('-');
        auto label = language;
        if (explicit_script) label += " (" + script + ")";
        if (!territory.isEmpty()) label += " (" + territory + ")";
        const auto search = QStringList{language, locale.nativeLanguageName(), territory,
            locale.nativeTerritoryName(), script, code}.join(' ');
        choices.append(QJsonObject{{"code", code}, {"label", label}, {"search", search}});
    }
    const auto data = QJsonDocument(choices).toJson(QJsonDocument::Compact);
    *size = static_cast<size_t>(data.size());
    auto *result = static_cast<char *>(std::malloc(*size));
    if (result) std::memcpy(result, data.constData(), *size);
    return result;
}
