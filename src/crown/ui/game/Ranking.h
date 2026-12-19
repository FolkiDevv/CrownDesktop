#pragma once

#include <QRegularExpression>

#include <algorithm>
#include <memory>
#include <utility>

namespace Crown::Ui::Runner {
    inline bool validNickname(const QString &name) {
        static const QRegularExpression allowed(QStringLiteral("\\A[A-Za-zА-Яа-яЁё0-9_-]{2,16}\\z"));
        return allowed.match(name).hasMatch();
    }

    // Main-thread state. A worker only gets a weak ticket, which expires on revocation
    // (even if consent is restored before the reply arrives) or page destruction.
    class Ranking {
    public:
        struct Consent {};
        using Ticket = std::weak_ptr<Consent>;

        void setEnabled(bool value) {
            if (value && !consent) consent = std::make_shared<Consent>();
            if (!value) {
                consent.reset();
                busy = false;
                pending = 0;
            }
        }
        bool enabled() const { return bool(consent); }
        bool loading() const { return busy; }
        Ticket begin(int score) {
            if (!consent) return {};
            if (busy) {
                // A slow request may span several finishes. Only the best of those
                // runs can affect the ranking. A read can reuse the pending reply.
                pending = std::max(pending, score);
                return {};
            }
            busy = true;
            return consent;
        }
        int complete() {
            busy = false;
            return std::exchange(pending, 0);
        }

    private:
        std::shared_ptr<Consent> consent;
        bool busy = false;
        int pending = 0;
    };
}
