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

    bool ExhaustedGate::report(bool exhausted) {
        m_exhausted = exhausted;
        if (!exhausted) m_answered = false;
        return counts();
    }

    void ExhaustedGate::answered() {
        if (m_exhausted) m_answered = true;
    }

    void ExhaustedGate::reset() {
        m_exhausted = false;
        m_answered = false;
    }

    bool NotResponding(int failures, bool exhausted, bool hidden) {
        return !hidden && (failures >= kFailuresForBanner || exhausted);
    }

} // namespace Crown::ServerHealth
