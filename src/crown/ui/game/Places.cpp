#include "Places.h"

#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QRegularExpression>

namespace Crown::Ui::Runner {

    Place place(int id, bool russian, QString locale) {
        static const auto places = [] {
            QFile input(QStringLiteral(":/runner/places.json"));
            if (!input.open(QIODevice::ReadOnly)) return QJsonArray{};
            return QJsonDocument::fromJson(input.readAll()).array();
        }();
        const auto row = places.at(id).toObject();
        const auto titles = row["titles"].toObject();
        static const QHash<QString, QString> legacy{{"gsw", "als"},        {"sgs", "bat-smg"},     {"nb", "no"},
                                                    {"nan", "zh-min-nan"}, {"yue", "zh-yue"},      {"lzh", "zh-classical"},
                                                    {"vro", "fiu-vro"},    {"en-simple", "simple"}};
        locale = locale.toLower().replace('_', '-');
        const QString primary = locale.section('-', 0, 0);
        QString domain = "en";
        static const QRegularExpression edition("^[a-z][a-z0-9-]*$");
        for (const auto &tag : {locale, primary}) {
            const auto host = legacy.value(tag, tag);
            if (edition.match(host).hasMatch() && titles.contains(host)) {
                domain = host;
                break;
            }
        }
        const auto article = titles[domain].toString().replace(' ', '_');
        QUrl url;
        if (!article.isEmpty()) {
            url.setScheme("https");
            url.setHost(domain + ".wikipedia.org");
            url.setPath("/wiki/" + article.section('#', 0, 0));
            if (article.contains('#')) url.setFragment(article.section('#', 1));
        }
        return {row[russian ? "name" : "en"].toString(), row[russian ? "country" : "countryEn"].toString(), url,
                domain == "en" && primary != "en"};
    }
}
