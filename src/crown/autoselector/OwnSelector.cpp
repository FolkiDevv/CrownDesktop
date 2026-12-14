#include "src/crown/autoselector/OwnSelector.h"

#include <QMutex>

#include "src/crown/CrownSettings.h"
#include "src/crown/managed/ManagedProfiles.h"

namespace Crown::AutoSelector {
    namespace {
        struct CrownOwnSelectorState {
            QMutex mu;
            bool on = false;
            int countryId = -1;
        };

        CrownOwnSelectorState &crownOwnSelectorState() {
            static auto *const state = new CrownOwnSelectorState;
            return *state;
        }

        void crownLoadOwnSelector() {
            auto *settings = Crown::CrownSettings::instance();
            const bool on = settings->value(QString::fromLatin1(kOwnSelectorKey)).toBool(false);
            // The stored id, as Managed::StoredId reads it before it asks the database (main thread only there).
            const int countryId = settings->value(Crown::Managed::ProfilesKey)
                                      .toObject()
                                      .value(QString::fromLatin1(kCountryProfileKey))
                                      .toObject()
                                      .value(QStringLiteral("id"))
                                      .toInt(-1);
            auto &s = crownOwnSelectorState();
            QMutexLocker lock(&s.mu);
            s.on = on;
            s.countryId = countryId;
        }
    } // namespace

    void InstallOwnSelector() {
        crownLoadOwnSelector();
        QObject::connect(Crown::CrownSettings::instance(), &Crown::CrownSettings::changed, Crown::CrownSettings::instance(),
                         [](const QString &key) {
                             if (key == QLatin1String(kOwnSelectorKey) || key == Crown::Managed::ProfilesKey) crownLoadOwnSelector();
                         });
    }

    bool OwnSelectorOn() {
        auto &s = crownOwnSelectorState();
        QMutexLocker lock(&s.mu);
        return s.on;
    }

    bool IsCountry(int selectorID) {
        if (selectorID < 0) return false;
        auto &s = crownOwnSelectorState();
        QMutexLocker lock(&s.mu);
        return selectorID == s.countryId;
    }
} // namespace Crown::AutoSelector
