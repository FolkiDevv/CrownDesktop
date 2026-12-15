#include "src/crown/autoselector/Country.h"

#include <QMutex>

#include "src/crown/CrownSettings.h"
#include "src/crown/managed/ManagedProfiles.h"

namespace Crown::AutoSelector {
    namespace {
        struct CrownCountryState {
            QMutex mu;
            int countryId = -1;
        };

        CrownCountryState &crownCountryState() {
            static auto *const state = new CrownCountryState;
            return *state;
        }

        void crownLoadCountry() {
            // The stored id, as Managed::StoredId reads it before it asks the database (main thread only there).
            const int countryId = Crown::CrownSettings::instance()
                                      ->value(Crown::Managed::ProfilesKey)
                                      .toObject()
                                      .value(QString::fromLatin1(kCountryProfileKey))
                                      .toObject()
                                      .value(QStringLiteral("id"))
                                      .toInt(-1);
            auto &s = crownCountryState();
            QMutexLocker lock(&s.mu);
            s.countryId = countryId;
        }
    } // namespace

    void InstallCountry() {
        crownLoadCountry();
        QObject::connect(Crown::CrownSettings::instance(), &Crown::CrownSettings::changed, Crown::CrownSettings::instance(),
                         [](const QString &key) {
                             if (key == Crown::Managed::ProfilesKey) crownLoadCountry();
                         });
    }

    bool IsCountry(int selectorID) {
        if (selectorID < 0) return false;
        auto &s = crownCountryState();
        QMutexLocker lock(&s.mu);
        return selectorID == s.countryId;
    }
} // namespace Crown::AutoSelector
