#pragma once

#include "Ranking.h"
#include "src/crown/ui/pages/Page.h"

namespace crown {
    struct TelemetryRunnerBoard;
}

namespace Crown::Ui {
    class ContentSlot;
    class TextButton;
    class TextField;
}

namespace Crown::Ui::Runner {
    class Game;

    class Leaderboard final : public Page {
        Q_OBJECT
    public:
        Leaderboard(Game *game, QWidget *parent);
        void open();

    signals:
        void backRequested();

    private:
        void edit(bool editing);
        void request(int score = 0, const QString &nickname = {});
        void display(const crown::TelemetryRunnerBoard &board);

        Ranking ranking;
        TextButton *back;
        TextButton *rename;
        TextButton *refresh;
        QWidget *editor;
        TextField *name;
        ContentSlot *results;
        QString nickname;
    };
}
