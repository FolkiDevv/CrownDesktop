#pragma once

#include <QString>

// The country of a server by its name (simple-ui spec «Определение страны сервера»), ported from Crown for Android's
// CountryFromName.kt: a flag emoji, then a country name or alias in English or Russian, then an ISO code written as a
// separate upper-case word («DE-1», «[NL]»); the earliest match in the name wins. When the name names no country, the
// exit IP test's result (Profile::test_country) stands in. Pure: Qt Core only.
namespace Crown::Servers::CountryFromName {

    // The ISO code the name names, empty when it names none. Main thread (a cache of the names seen).
    QString Detect(const QString &name);

    // The name first, then testCountry when it is a known code; empty when neither names a country («Другие»).
    QString Resolve(const QString &name, const QString &testCountry);

    // A name as the list shows it: no leading or trailing blanks, runs of blanks as one space.
    QString Tidy(const QString &name);

    // The tidied name without the flag emoji it starts with (and the blanks after it), for a row that shows the flag
    // apart; the tidied name itself when it does not start with a flag or is nothing but one.
    QString WithoutLeadingFlag(const QString &name);

}
