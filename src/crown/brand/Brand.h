#pragma once

#include <QString>

class QTranslator;

// Crown's name on top of Throne's texts. Throne's sources and translations keep saying "Throne"; Crown shows its own
// name through a translator on top of the language one, so upstream merges never touch those strings (ADR 0001).
namespace Crown::Brand {
    // Throne's user-facing texts rebranded: the product name and the link scheme it registers. Kept as they are: names
    // that still exist under Throne's name (ThroneCore, thronectl, the Throne API, throne://route and other share links)
    // and the Throne.png custom tray icon file name.
    QString Rebrand(const QString &text);

    // The product name for titles: "Корона" for Russian, as on Android, "Crown" elsewhere. locale is a translation
    // name such as "ru_RU"; empty means English.
    QString DisplayName(const QString &locale);

    // Puts the rebranding translator on top of `language` (the loaded translation, or nullptr for English) and sets
    // software_name for `locale`. Call again after every language load, since the translator installed last answers first.
    void Install(QTranslator *language = nullptr, const QString &locale = {});
} // namespace Crown::Brand
