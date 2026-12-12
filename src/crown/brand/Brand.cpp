#include "src/crown/brand/Brand.h"

#include <QCoreApplication>
#include <QPointer>
#include <QRegularExpression>
#include <QTranslator>

#include "include/global/Configs.hpp"

namespace Crown::Brand {
    namespace {
        // Asked before the language translator: answers only for texts that name Throne, and leaves the rest to it.
        class BrandTranslator final : public QTranslator {
        public:
            using QTranslator::QTranslator;

            QPointer<QTranslator> language;

            QString translate(const char *context, const char *sourceText, const char *disambiguation, int n) const override {
                if (sourceText == nullptr) return {};
                QString text;
                if (language) text = language->translate(context, sourceText, disambiguation, n);
                if (text.isEmpty()) text = QString::fromUtf8(sourceText);
                const QString branded = Rebrand(text);
                return branded == text ? QString() : branded;
            }

            bool isEmpty() const override { return false; }
        };
    } // namespace

    QString Rebrand(const QString &text) {
        if (!text.contains(QLatin1String("hrone"))) return text;
        // \b on both sides keeps ThroneCore; "Throne API" is the protocol thronectl speaks, Throne.png a file name.
        static const QRegularExpression name(QStringLiteral("\\bThrone\\b(?!\\.png| API)"));
        // The link handler only: throne://route, throne://remoteroute and throne://add stay Throne's share links.
        static const QRegularExpression scheme(QStringLiteral("\\bthrone://(?!route|remoteroute|add)"));
        QString out = text;
        out.replace(name, QStringLiteral("Crown"));
        out.replace(scheme, QStringLiteral("crown://"));
        return out;
    }

    QString DisplayName(const QString &locale) {
        return locale.startsWith(QLatin1String("ru")) ? QStringLiteral("Корона") : QStringLiteral("Crown");
    }

    void Install(QTranslator *language, const QString &locale) {
        software_name = DisplayName(locale);
        auto *app = QCoreApplication::instance();
        if (app == nullptr) return;
        static QPointer<BrandTranslator> brand;
        if (!brand) brand = new BrandTranslator(app);
        // Removed and installed again so it stays on top of a language translator installed after it.
        QCoreApplication::removeTranslator(brand);
        brand->language = language;
        QCoreApplication::installTranslator(brand);
    }
} // namespace Crown::Brand
