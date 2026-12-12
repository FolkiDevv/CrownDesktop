#pragma once

#include <QList>
#include <QString>

// The countries «Серверы» groups servers by: ISO 3166-1 alpha-2 codes (and Kosovo's XK) with their English and Russian
// names from CLDR, as Crown for Android takes them from the platform's locale data (CountryLabels.kt). Qt has no
// translated country names, so the table lives here.
namespace Crown::Servers::Countries {

    struct Entry {
        const char *code;
        const char *english;
        const char *russian;
    };

    // Every country, by code.
    const QList<Entry> &All();

    // An upper-case code of the table.
    bool IsIso(const QString &code);

    // The language of Name(): Russian for a translation name starting with "ru" (Crown::Ui::LoadTranslator), English
    // otherwise. Main thread.
    void SetLanguage(const QString &locale);
    bool Russian();

    // The country's name in the interface language; the code itself for one the table lacks.
    QString Name(const QString &code);
    QString Name(const QString &code, bool russian);

    // The flag emoji (CountryCodeToFlag), empty for anything but a code of the table.
    QString Flag(const QString &code);

}
