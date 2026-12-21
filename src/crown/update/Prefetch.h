#pragma once

#include <atomic>

namespace Crown::Update {
    // The GUI is the only writer. A worker that already saw cancellation
    // must finish cleanup before a manual request can use the same paths.
    class Prefetch {
    public:
        void cancelAutomatic() {
            if (automatic()) m_state = State::Cancelled;
        }

        void changeChannel() { m_state = State::Obsolete; }

        void requestInstall() {
            if (automatic()) m_state = State::Joined;
            else if (m_state == State::Cancelled) m_state = State::Restart;
        }

        // A click or cancellation can arrive while the OS checks the connection.
        template<typename Probe>
        bool allowed(Probe probe) const {
            return (automatic() && probe() && !cancelled()) || joined();
        }

        bool automatic() const { return m_state == State::Automatic; }
        bool joined() const { return m_state == State::Joined; }
        bool restart() const { return m_state == State::Restart; }
        bool cancelled() const {
            const auto state = m_state.load();
            return state == State::Cancelled || state == State::Restart || state == State::Obsolete;
        }

    private:
        enum class State { Automatic, Joined, Cancelled, Restart, Obsolete };
        std::atomic<State> m_state{State::Automatic};
    };
}
