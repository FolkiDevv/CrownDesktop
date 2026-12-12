#include "src/crown/servers/CountryFromName.h"

#include <limits>

#include <QHash>
#include <QList>
#include <QSet>

#include "src/crown/servers/Countries.h"

namespace {

    constexpr char32_t kCrownRegionalA = 0x1F1E6;
    constexpr char32_t kCrownRegionalZ = 0x1F1FF;

    // Two-letter words that mean something else in server names far more often than the country: transports and
    // protocols (WS, SS), «BS» for «БС» (whitelists), Cloudflare, Telegram, YouTube, ads, N/A, AI, US states and cities
    // (LA, GA, VA) and the like. The list of Crown for Android.
    const QSet<QString> &crownAmbiguousCodes() {
        static const QSet<QString> codes = {
            "AD", "AI", "AS", "BS", "BT", "CC", "CF", "GA", "GG", "ID", "LA", "MA", "MO", "MS", "NA", "NC", "PM", "PS", "RE",
            "SC", "SS", "ST", "TG", "TO", "TV", "VA", "WS", "YT",
        };
        return codes;
    }

    struct CrownCountryAlias {
        QString text; // lower case
        QString code;
    };

    // Names and common aliases in English and Russian of the countries VPN providers name their servers by (the table
    // of Crown for Android); the other countries are matched by their English and Russian names from Countries.
    QList<CrownCountryAlias> crownBuildCountryAliases() {
        QList<CrownCountryAlias> out;
        QSet<QString> seen;
        const auto add = [&out, &seen](const char *code, std::initializer_list<const char *> names) {
            for (const char *name : names) {
                const auto text = QString::fromUtf8(name).toLower();
                if (seen.contains(text)) continue;
                seen.insert(text);
                out.append({text, QString::fromLatin1(code)});
            }
        };
        add("AE", {"United Arab Emirates", "UAE", "Emirates", "Dubai", "ОАЭ", "Объединённые Арабские Эмираты", "Объединенные Арабские Эмираты", "Эмираты"});
        add("AM", {"Armenia", "Армения"});
        add("AR", {"Argentina", "Аргентина"});
        add("AT", {"Austria", "Австрия"});
        add("AU", {"Australia", "Австралия"});
        add("AZ", {"Azerbaijan", "Азербайджан"});
        add("BE", {"Belgium", "Бельгия"});
        add("BG", {"Bulgaria", "Болгария"});
        add("BR", {"Brazil", "Бразилия"});
        add("BY", {"Belarus", "Беларусь", "Белоруссия"});
        add("CA", {"Canada", "Канада"});
        add("CH", {"Switzerland", "Швейцария"});
        add("CL", {"Chile", "Чили"});
        add("CN", {"China", "Китай"});
        add("CY", {"Cyprus", "Кипр"});
        add("CZ", {"Czechia", "Czech Republic", "Czech", "Чехия"});
        add("DE", {"Germany", "Deutschland", "Германия"});
        add("DK", {"Denmark", "Дания"});
        add("EE", {"Estonia", "Эстония"});
        add("EG", {"Egypt", "Египет"});
        add("ES", {"Spain", "Испания"});
        add("FI", {"Finland", "Финляндия"});
        add("FR", {"France", "Франция"});
        add("GB", {"United Kingdom", "Great Britain", "Britain", "England", "UK", "Великобритания", "Британия", "Англия"});
        add("GE", {"Georgia", "Грузия"});
        add("GR", {"Greece", "Греция"});
        add("HK", {"Hong Kong", "Hongkong", "Гонконг"});
        add("HR", {"Croatia", "Хорватия"});
        add("HU", {"Hungary", "Венгрия"});
        add("ID", {"Indonesia", "Индонезия"});
        add("IE", {"Ireland", "Ирландия"});
        add("IL", {"Israel", "Израиль"});
        add("IN", {"India", "Индия"});
        add("IR", {"Iran", "Иран"});
        add("IS", {"Iceland", "Исландия"});
        add("IT", {"Italy", "Италия"});
        add("JP", {"Japan", "Япония"});
        add("KG", {"Kyrgyzstan", "Киргизия", "Кыргызстан"});
        add("KR", {"South Korea", "Korea", "Южная Корея", "Корея"});
        add("KZ", {"Kazakhstan", "Казахстан"});
        add("LT", {"Lithuania", "Литва"});
        add("LU", {"Luxembourg", "Люксембург"});
        add("LV", {"Latvia", "Латвия"});
        add("MD", {"Moldova", "Молдова", "Молдавия"});
        add("MX", {"Mexico", "Мексика"});
        add("MY", {"Malaysia", "Малайзия"});
        add("NL", {"Netherlands", "The Netherlands", "Holland", "Нидерланды", "Голландия"});
        add("NO", {"Norway", "Норвегия"});
        add("NZ", {"New Zealand", "Новая Зеландия"});
        add("PH", {"Philippines", "Филиппины"});
        add("PL", {"Poland", "Польша"});
        add("PT", {"Portugal", "Португалия"});
        add("RO", {"Romania", "Румыния"});
        add("RS", {"Serbia", "Сербия"});
        add("RU", {"Russia", "Russian Federation", "Россия", "РФ"});
        add("SA", {"Saudi Arabia", "Саудовская Аравия"});
        add("SE", {"Sweden", "Швеция"});
        add("SG", {"Singapore", "Сингапур"});
        add("SI", {"Slovenia", "Словения"});
        add("SK", {"Slovakia", "Словакия"});
        add("TH", {"Thailand", "Таиланд", "Тайланд"});
        add("TR", {"Turkey", "Türkiye", "Turkiye", "Турция"});
        add("TW", {"Taiwan", "Тайвань"});
        add("UA", {"Ukraine", "Украина"});
        add("US", {"United States", "United States of America", "USA", "America", "США", "Америка", "Соединённые Штаты", "Соединенные Штаты"});
        add("UZ", {"Uzbekistan", "Узбекистан"});
        add("VN", {"Vietnam", "Viet Nam", "Вьетнам"});
        add("ZA", {"South Africa", "ЮАР", "Южная Африка"});

        // Names that are everyday words or first names more often than countries in a server name.
        static const QSet<QString> stoplist = {QStringLiteral("того"), QStringLiteral("chad"), QStringLiteral("jersey"),
                                               QStringLiteral("мали"), QStringLiteral("чад")};
        for (const auto &entry : Crown::Servers::Countries::All()) {
            for (const char *name : {entry.english, entry.russian}) {
                const auto text = QString::fromUtf8(name).trimmed().toLower();
                if (text.size() <= 2 || stoplist.contains(text) || seen.contains(text)) continue;
                seen.insert(text);
                out.append({text, QString::fromLatin1(entry.code)});
            }
        }
        return out;
    }

    const QList<CrownCountryAlias> &crownCountryAliases() {
        static const QList<CrownCountryAlias> aliases = crownBuildCountryAliases();
        return aliases;
    }

    // The country of the first flag emoji in the name that is a country (🇪🇺 and 🇺🇳 are not), empty when none is.
    QString crownFlagCountry(const QString &name) {
        char32_t previous = 0;
        for (const char32_t cp : name.toUcs4()) {
            if (cp >= kCrownRegionalA && cp <= kCrownRegionalZ) {
                if (previous != 0) {
                    QString code;
                    code.append(QChar(u'A' + static_cast<char16_t>(previous - kCrownRegionalA)));
                    code.append(QChar(u'A' + static_cast<char16_t>(cp - kCrownRegionalA)));
                    if (Crown::Servers::Countries::IsIso(code)) return code;
                    previous = 0;
                } else {
                    previous = cp;
                }
            } else {
                previous = 0;
            }
        }
        return {};
    }

    // The first position of `word` in `text` as a whole word (no letter right before or after it), -1 when none.
    qsizetype crownWordIndex(const QString &text, const QString &word) {
        qsizetype from = 0;
        while (true) {
            const qsizetype at = text.indexOf(word, from);
            if (at < 0) return -1;
            const qsizetype end = at + word.size();
            const bool before = at == 0 || !text.at(at - 1).isLetter();
            const bool after = end == text.size() || !text.at(end).isLetter();
            if (before && after) return at;
            from = at + 1;
        }
    }

    // The first upper-case two-letter word of the name that is an unambiguous ISO code, with its position.
    bool crownIsoWord(const QString &name, qsizetype *start, QString *code) {
        qsizetype i = 0;
        while (i < name.size()) {
            if (!name.at(i).isLetter()) {
                ++i;
                continue;
            }
            const qsizetype begin = i;
            while (i < name.size() && name.at(i).isLetter()) ++i;
            if (i - begin != 2) continue;
            const auto word = name.mid(begin, 2);
            const bool upper = word.at(0) >= u'A' && word.at(0) <= u'Z' && word.at(1) >= u'A' && word.at(1) <= u'Z';
            if (upper && Crown::Servers::Countries::IsIso(word) && !crownAmbiguousCodes().contains(word)) {
                *start = begin;
                *code = word;
                return true;
            }
        }
        return false;
    }

    QString crownDetectCountry(const QString &name) {
        if (name.trimmed().isEmpty()) return {};
        if (auto flag = crownFlagCountry(name); !flag.isEmpty()) return flag;
        qsizetype bestStart = std::numeric_limits<qsizetype>::max();
        qsizetype bestLength = 0;
        QString bestCode;
        const auto consider = [&](qsizetype start, qsizetype length, const QString &code) {
            if (start < bestStart || (start == bestStart && length > bestLength)) {
                bestStart = start;
                bestLength = length;
                bestCode = code;
            }
        };
        const auto lower = name.toLower();
        for (const auto &alias : crownCountryAliases()) {
            if (const auto at = crownWordIndex(lower, alias.text); at >= 0) consider(at, alias.text.size(), alias.code);
        }
        qsizetype isoStart = 0;
        QString iso;
        if (crownIsoWord(name, &isoStart, &iso)) consider(isoStart, 2, iso);
        return bestCode;
    }

}

namespace Crown::Servers::CountryFromName {

    QString Detect(const QString &name) {
        // Names repeat on every read of the list; the table walk is the costly part.
        static QHash<QString, QString> cache;
        if (const auto it = cache.constFind(name); it != cache.constEnd()) return *it;
        if (cache.size() > 20000) cache.clear();
        const auto code = crownDetectCountry(name);
        cache.insert(name, code);
        return code;
    }

    QString Resolve(const QString &name, const QString &testCountry) {
        if (auto code = Detect(name); !code.isEmpty()) return code;
        const auto tested = testCountry.trimmed().toUpper();
        return Countries::IsIso(tested) ? tested : QString();
    }

    QString Tidy(const QString &name) {
        return name.simplified();
    }

    QString WithoutLeadingFlag(const QString &name) {
        const auto tidy = Tidy(name);
        const auto ucs = tidy.toUcs4();
        if (ucs.size() < 3) return tidy;
        const auto regional = [](char32_t cp) { return cp >= kCrownRegionalA && cp <= kCrownRegionalZ; };
        if (!regional(ucs.at(0)) || !regional(ucs.at(1))) return tidy;
        // Two code points outside the BMP: four UTF-16 units.
        const auto rest = tidy.mid(4).trimmed();
        return rest.isEmpty() ? tidy : rest;
    }

}
