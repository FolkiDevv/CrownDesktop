#include "src/crown/connection/ServerHealth.h"

namespace Crown::ServerHealth {

    bool Exhausted(const SelectorState &state, int runningId) {
        return state.valid && runningId >= 0 && state.selectorId == runningId && !state.suspended && state.exhaustedSinceMs > 0;
    }

    int CheckedId(int runningId, bool runningIsSelector, int managedPick, const SelectorState &state) {
        if (runningId < 0) return -1;
        if (!runningIsSelector) return runningId;
        if (managedPick >= 0) return managedPick;
        if (state.valid && state.selectorId == runningId) return state.selectedId >= 0 ? state.selectedId : -1;
        return -1;
    }

    bool NotResponding(int failures, bool exhausted, bool hidden) {
        return !hidden && (failures >= kFailuresForBanner || exhausted);
    }

} // namespace Crown::ServerHealth
