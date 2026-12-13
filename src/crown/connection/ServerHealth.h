#pragma once

#include <QtGlobal>

// What «Сервер … перестал отвечать» rests on (#36, #192), as HomeStatus.problem() of Crown for Android: failed checks of
// the server that carries the connection, or a running auto selector that reports none of its servers answering. Pure:
// ConnectionModel reads the engine and the selector monitor (Stats::AutoSelectorView) and asks these.
namespace Crown::ServerHealth {

    // The banner after this many failed checks in a row.
    constexpr int kFailuresForBanner = 2;

    // What the auto selector monitor reports, as far as the banner needs it.
    struct SelectorState {
        bool valid = false;
        // The selector this report is about.
        int selectorId = -1;
        // The member it runs now, -1 while none.
        int selectedId = -1;
        // The core holds the local network to be down: nothing may be judged broken.
        bool suspended = false;
        // Since when every member it probed failed; 0 while one works or none was probed yet.
        qint64 exhaustedSinceMs = 0;
    };

    // Whether the running selector runningId reports that none of its servers answers: its own report, not another
    // selector's, and not while it is suspended.
    bool Exhausted(const SelectorState &state, int runningId);

    // The profile the checks URL-test: a plain profile itself. The engine does not URL-test a selector, so for one its
    // pick: managedPick (ServerChoice::runningPick() of Crown's selectors, -1 when none), else the member its own report
    // names; -1 while it has none.
    int CheckedId(int runningId, bool runningIsSelector, int managedPick, const SelectorState &state);

    // Whether the selector's exhausted report counts. The selector rechecks its members in rounds that back off up to
    // minutes apart, so its report outlives the outage: once a check of its pick answered, the report no longer counts
    // until a check of the pick fails again or the selector itself reports a working member.
    class ExhaustedGate {
    public:
        // The monitor's report (Exhausted()); returns counts().
        bool report(bool exhausted);
        // A check of the pick answered.
        void answered();
        // A check of the pick failed: the report counts again.
        void failed() { m_answered = false; }
        bool counts() const { return m_exhausted && !m_answered; }
        // The monitor's last report, counted or not.
        bool reported() const { return m_exhausted; }
        // A new connection, or none.
        void reset();

    private:
        bool m_exhausted = false;
        bool m_answered = false;
    };

    // «Сервер … перестал отвечать» while connected: enough failed checks, or the selector exhausted, unless hidden.
    bool NotResponding(int failures, bool exhausted, bool hidden);

} // namespace Crown::ServerHealth
