#pragma once

#include <QString>

namespace Crown::Update {
    // NetworkManager NMMetered NO and GUESS_NO. UNKNOWN, YES and
    // GUESS_YES are ineligible, as is an unfamiliar value.
    inline bool NetworkManagerUnmetered(unsigned value) { return value == 2 || value == 4; }

    // Called on a worker, with the physical default selected by core/netwatch.
    bool UnmeteredWifi(unsigned index, const QString &name);
}
