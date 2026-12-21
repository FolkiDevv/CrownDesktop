#pragma once

#include <QString>

namespace Crown::Update {
    // Called on a worker, with the physical default selected by core/netwatch.
    bool UnmeteredWifi(unsigned index, const QString &name);
}
