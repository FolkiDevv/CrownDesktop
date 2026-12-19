#include "Leaderboard.h"

#include "Game.h"
#include "include/api/RPC.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "src/crown/telemetry/TelemetryClient.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/FlowLayout.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/TextField.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QLocale>
#include <QPainter>
#include <QScrollBar>
#include <QShortcut>
#include <QThreadPool>
#include <QVBoxLayout>

namespace Crown::Ui::Runner {
    namespace {
        class ScoreRow final : public QWidget {
        public:
            ScoreRow(bool mine, double fraction, QWidget *parent) : QWidget(parent), mine(mine), fraction(fraction) {
                if (mine) setProperty("crownTone", "selected");
            }

        protected:
            void paintEvent(QPaintEvent *) override {
                QPainter p(this);
                p.setRenderHint(QPainter::Antialiasing);
                p.setPen(Qt::NoPen);
                p.setBrush(mine ? Colors().secondaryContainer : Colors().containerLow);
                p.drawRoundedRect(rect(), 10, 10);
                if (fraction > 0) {
                    p.setBrush(Colors().primary);
                    p.drawRoundedRect(QRectF(12, height() - 5, (width() - 24) * fraction, 3), 1.5, 1.5);
                }
            }

        private:
            bool mine;
            double fraction;
        };

        FlowLayout *spreadRow(QWidget *parent) {
            auto *flow = new FlowLayout(parent);
            flow->setContentsMargins(0, 0, 0, 0);
            flow->setPlacement(FlowLayout::Placement::SpreadEnds);
            return flow;
        }
    }

    Leaderboard::Leaderboard(Game *game, QWidget *parent) : Page({}, Placement::Centre, parent) {
        auto *header = new QWidget(this);
        auto *heading = spreadRow(header);
        auto *title = MakeText(tr("Leaderboard"), TextRole::Page, header);
        title->setWordWrap(true);
        heading->addWidget(title);
        back = new TextButton(tr("Back to game"), TextButton::Style::Tonal, header);
        heading->addWidget(back);
        column()->addWidget(header);
        connect(back, &TextButton::clicked, this, &Leaderboard::backRequested);

        auto *tools = new QWidget(this);
        auto *buttons = spreadRow(tools);
        rename = new TextButton({}, TextButton::Style::Text, tools);
        rename->setIconName("edit");
        rename->setToolTip(tr("Edit nickname"));
        buttons->addWidget(rename);
        refresh = new TextButton(tr("Refresh"), TextButton::Style::Text, tools);
        refresh->setIconName("refresh");
        buttons->addWidget(refresh);
        column()->addWidget(tools);
        connect(rename, &TextButton::clicked, this, [this] { edit(true); });
        connect(refresh, &TextButton::clicked, this, [this] { request(); });

        editor = new QWidget(this);
        auto *form = new QVBoxLayout(editor);
        form->setContentsMargins(0, 0, 0, 0);
        name = new TextField({}, editor);
        name->setMinimumWidth(0);
        name->setAccessibleName(tr("Nickname"));
        name->setPlaceholderText(name->accessibleName());
        form->addWidget(name);
        auto *help = MakeText(tr("Your nickname is public. Use 2–16 Russian or Latin letters, digits, hyphens or underscores."),
                              TextRole::Sub, editor);
        name->setAccessibleDescription(help->text());
        form->addWidget(help);
        auto *controls = new QWidget(editor);
        auto *choices = spreadRow(controls);
        auto *save = new TextButton(tr("Save"), TextButton::Style::Tonal, controls);
        auto *cancel = new TextButton(tr("Cancel"), TextButton::Style::Text, controls);
        choices->addWidget(save);
        choices->addWidget(cancel);
        form->addWidget(controls);
        column()->addWidget(editor);
        editor->hide();
        connect(name, &TextField::textChanged, save, [save](const QString &text) { save->setEnabled(validNickname(text)); });
        save->setEnabled(false);
        auto submit = [this] {
            if (editor->isVisible() && validNickname(name->text())) request(0, name->text());
        };
        connect(save, &TextButton::clicked, this, submit);
        connect(name, &TextField::returnPressed, this, submit);
        connect(cancel, &TextButton::clicked, this, [this] { edit(false); });
        auto *escape = new QShortcut(Qt::Key_Escape, this);
        escape->setContext(Qt::WidgetWithChildrenShortcut);
        connect(escape, &QShortcut::activated, this, [this] {
            if (editor->isVisible()) edit(false);
            else emit backRequested();
        });

        results = new ContentSlot(this);
        column()->addWidget(results);
        connect(game, &Game::finished, this, [this](int score) {
            if (score > 0) request(score);
        });
        connect(Telemetry::TelemetryClient::instance(), &Telemetry::TelemetryClient::deviceEnabledChanged, this,
                [this, game](bool enabled) {
                    if (enabled == ranking.enabled()) return;
                    ranking.setEnabled(enabled);
                    game->setLeaderboardEnabled(enabled);
                    if (!enabled) {
                        nickname.clear();
                        name->clear();
                        rename->setText({});
                        results->setContent(nullptr);
                        emit backRequested();
                    }
                });
    }

    void Leaderboard::open() {
        if (!ranking.enabled()) {
            emit backRequested();
            return;
        }
        verticalScrollBar()->setValue(0);
        back->setFocus();
        if (!ranking.loading()) request();
    }

    void Leaderboard::edit(bool editing) {
        editor->setVisible(editing);
        rename->parentWidget()->setVisible(!editing);
        if (editing) {
            name->setText(nickname);
            name->setFocus();
            name->selectAll();
        } else if (isVisible()) {
            rename->setFocus();
        }
    }

    void Leaderboard::request(int score, const QString &newName) {
        const auto ticket = ranking.begin(score);
        if (ticket.expired()) return;
        // The focused editor or Refresh button is about to disappear or be disabled.
        // Keep keyboard navigation and Esc on the page, away from the sidebar.
        if (isVisible()) back->setFocus();
        editor->hide();
        rename->parentWidget()->show();
        rename->hide();
        refresh->setEnabled(false);
        results->setContent(MakeText(tr("Loading results…"), TextRole::Body, results));

        // The process-lifetime telemetry client is the dispatch target. Only touch
        // the page (including the QPointer check) back on its GUI thread.
        auto *client = Telemetry::TelemetryClient::instance();
        QThreadPool::globalInstance()->start([client, ticket, score, newName, self = QPointer<Leaderboard>(this)] {
            if (ticket.expired()) return;
            bool ok = false;
            const auto status = Crown::API::Telemetry::Status(::API::defaultClient, &ok);
            crown::TelemetryRunnerBoard board;
            if (ok && status.enabled.value_or(false) && client->isRestored()) {
                if (ticket.expired()) return;
                board = Crown::API::Telemetry::Runner(::API::defaultClient, score, newName, &ok);
                ok = ok && board.top.size() == board.nicknames.size() && board.top.size() <= 10 &&
                     (newName.isEmpty() || board.nickname == newName.toStdString());
            } else {
                ok = false;
            }
            QMetaObject::invokeMethod(client, [self, ticket, ok, board = std::move(board)] {
                if (!self || ticket.expired()) return;
                if (const int next = self->ranking.complete()) {
                    self->request(next);
                    return;
                }
                self->refresh->setEnabled(true);
                if (ok) self->display(board);
                else self->results->setContent(MakeText(tr("Leaderboard unavailable. Your local best is saved on this device."),
                                                        TextRole::Body, self->results));
            }, Qt::QueuedConnection);
        });
    }

    void Leaderboard::display(const crown::TelemetryRunnerBoard &board) {
        nickname = QString::fromStdString(board.nickname.value_or(""));
        rename->setText(nickname.isEmpty() ? tr("Choose a nickname") : nickname);
        rename->show();
        auto *body = new QWidget(results);
        auto *list = new QVBoxLayout(body);
        list->setContentsMargins(0, 0, 0, 0);
        list->setSpacing(6);
        const QLocale locale;
        const auto rank = board.rank.value_or(0);
        const int best = board.best.value_or(0);
        const auto dash = QStringLiteral("—");
        auto *summary = new ScoreRow(true, 0, body);
        auto *stats = new QHBoxLayout(summary);
        stats->setContentsMargins(12, 12, 12, 12);
        stats->setSpacing(10);
        auto add = [&](const QString &title, const QString &value) {
            auto *item = new QWidget(summary);
            auto *pair = new QVBoxLayout(item);
            pair->setContentsMargins(0, 0, 0, 0);
            pair->addWidget(MakeText(title, TextRole::Sub, item), 1);
            pair->addWidget(MakeText(BreakableText(value, 8), TextRole::Title, item));
            stats->addWidget(item, 1);
        };
        add(tr("Your rank"), rank ? locale.toString(qlonglong(rank)) : dash);
        add(tr("Your best"), best ? locale.toString(best) : dash);
        add(tr("Points to first"), board.top.empty() ? dash : locale.toString(board.top.front() - best));
        list->addWidget(summary);
        auto *titles = new QHBoxLayout;
        titles->addWidget(MakeText(tr("Top 10"), TextRole::Section, body));
        titles->addStretch();
        titles->addWidget(MakeText(tr("Points"), TextRole::Sub, body));
        list->addLayout(titles);
        if (board.top.empty()) list->addWidget(MakeText(tr("No results yet."), TextRole::Body, body));
        int place = 0;
        for (int i = 0; i < int(board.top.size()); ++i) {
            const int score = board.top[i];
            if (!i || score != board.top[i - 1]) place = i + 1;
            const bool mine = rank == i + 1;
            auto *row = new ScoreRow(mine, double(score) / board.top.front(), body);
            auto *line = new QHBoxLayout(row);
            line->setContentsMargins(12, 7, 12, 10);
            line->addWidget(MakeText(QString::number(place), TextRole::Title, row));
            auto player = BreakableText(QString::fromStdString(board.nicknames[i]), 6);
            if (mine) player = tr("%1 (you)").arg(player);
            line->addWidget(MakeText(player, TextRole::Title, row), 1);
            auto *points = MakeText(locale.toString(score), TextRole::Title, row);
            points->setWordWrap(false);
            line->addWidget(points);
            list->addWidget(row);
        }
        list->addWidget(MakeText(rank ? tr("The best run per device counts. Scores are sent via telemetry.")
                                      : tr("Finish a run to join the leaderboard. Scores are sent via telemetry."),
                                 TextRole::Sub, body));
        results->setContent(body);
    }
}
