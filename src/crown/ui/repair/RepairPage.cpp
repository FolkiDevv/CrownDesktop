#include "src/crown/ui/repair/RepairPage.h"

#include <QHBoxLayout>
#include <QKeyEvent>
#include <QLabel>
#include <QPainter>
#include <QPointer>
#include <QScrollBar>
#include <QTimer>
#include <QVBoxLayout>

#include "src/crown/ui/pages/Page.h"
#include "src/crown/ui/repair/RepairActions.h"
#include "src/crown/ui/repair/RepairTexts.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/Card.h"
#include "src/crown/ui/widgets/Icons.h"

namespace {

    // What makes the verdict card different: a new one is built only when this changes.
    QString crownRepairVerdictKey(const std::optional<Crown::Repair::Verdict> &verdict) {
        if (!verdict.has_value()) return {};
        QStringList parts{verdict->kind, verdict->cause, verdict->nothingFound ? QStringLiteral("1") : QStringLiteral("0"),
                          verdict->notChecked ? QStringLiteral("1") : QStringLiteral("0")};
        for (const auto &[step, fix] : verdict->fixes) parts << step + QLatin1Char(':') + fix;
        return parts.join(QLatin1Char('|'));
    }

    // On a demonstration the results are made up: a button that changes the system (the real service install) is not
    // offered for them. The ones that only open a settings page stay.
    QList<Crown::Ui::RepairActions::Action> crownRepairShownActions(QList<Crown::Ui::RepairActions::Action> actions, bool demonstration) {
        if (demonstration) actions.removeAll(Crown::Ui::RepairActions::Action::InstallService);
        return actions;
    }

    // The fixed bar under the list with the run's one button: «Остановить», «Проверить снова».
    class CrownRepairBar : public QWidget {
    public:
        explicit CrownRepairBar(QWidget *parent) : QWidget(parent) {}

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Crown::Ui::Colors();
            QPainter p(this);
            p.fillRect(rect(), c.containerLow);
            p.fillRect(QRect(0, 0, width(), 1), c.outlineVariant);
        }
    };

}

namespace Crown::Ui {

    // The mark left of a check: an empty ring while it waits, a spinner while it runs, then its status.
    class RepairStatusIcon : public QWidget {
    public:
        explicit RepairStatusIcon(QWidget *parent) : QWidget(parent), m_timer(new QTimer(this)) {
            setFixedSize(24, 24);
            setAttribute(Qt::WA_TransparentForMouseEvents);
            m_timer->setInterval(16);
            connect(m_timer, &QTimer::timeout, this, [this] {
                m_angle = (m_angle + 6) % 360;
                update();
            });
        }

        void setState(const QString &status, bool running) {
            if (status == m_status && running == m_running) return;
            m_status = status;
            m_running = running;
            syncTimer();
            update();
        }

    protected:
        void showEvent(QShowEvent *event) override {
            QWidget::showEvent(event);
            syncTimer();
        }

        void hideEvent(QHideEvent *event) override {
            QWidget::hideEvent(event);
            m_timer->stop();
        }

        void paintEvent(QPaintEvent *) override {
            const auto &c = Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            const QRectF box(0, 0, 24, 24);
            if (m_running) {
                p.setPen(QPen(c.primary, 2.5, Qt::SolidLine, Qt::RoundCap));
                p.drawArc(box.adjusted(3, 3, -3, -3), -m_angle * 16, 270 * 16);
                return;
            }
            if (m_status.isEmpty()) {
                p.setPen(QPen(c.outlineVariant, 2));
                p.drawEllipse(box.center(), 7, 7);
                return;
            }
            if (m_status == QLatin1String("skipped")) {
                // The explanation says «Не проверено»; the dash only marks the row.
                p.setPen(QPen(c.onSurfaceVariant, 2, Qt::SolidLine, Qt::RoundCap));
                p.drawLine(QPointF(7, 12), QPointF(17, 12));
                return;
            }
            QString icon = QStringLiteral("check");
            QColor color = c.primary;
            if (m_status == QLatin1String("warn")) {
                icon = QStringLiteral("warn");
                color = c.warning;
            } else if (m_status == QLatin1String("fail")) {
                icon = QStringLiteral("x");
                color = c.error;
            } else if (m_status == QLatin1String("fixed")) {
                icon = QStringLiteral("wrench");
            }
            Icons::Paint(p, box.adjusted(1, 1, -1, -1), icon, color);
        }

    private:
        void syncTimer() {
            if (m_running && isVisible()) m_timer->start();
            else m_timer->stop();
        }

        QTimer *m_timer;
        QString m_status;
        bool m_running = false;
        int m_angle = 0;
    };

    // One check in the list: its mark, title, explanation and the buttons to the system settings.
    class RepairStepView : public QWidget {
    public:
        explicit RepairStepView(QWidget *parent) : QWidget(parent) {
            auto *row = new QHBoxLayout(this);
            row->setContentsMargins(0, 10, 0, 10);
            row->setSpacing(16);
            m_icon = new RepairStatusIcon(this);
            row->addWidget(m_icon, 0, Qt::AlignTop);
            auto *texts = new QVBoxLayout;
            texts->setSpacing(2);
            m_title = MakeText({}, TextRole::Title, this);
            m_text = MakeText({}, TextRole::Sub, this);
            m_text->setTextInteractionFlags(Qt::TextSelectableByMouse);
            texts->addWidget(m_title);
            texts->addWidget(m_text);
            m_actions = new QHBoxLayout;
            m_actions->setContentsMargins(0, 4, 0, 0);
            m_actions->setSpacing(4);
            // Never empty: an empty row of buttons caps the texts at their narrowest width (one word per line).
            m_actions->addStretch(1);
            texts->addLayout(m_actions);
            row->addLayout(texts, 1);
        }

        const QString &step() const { return m_step; }

        void setRow(const Repair::StepRow &row, bool running, bool demonstration) {
            m_step = row.step;
            const QString title = RepairTexts::StepTitle(row.step);
            m_title->setText(title);
            m_icon->setState(row.status, running);
            const QStringList lines = row.finished() ? RepairTexts::Explanation(row) : QStringList();
            m_text->setText(lines.join(QLatin1Char('\n')));
            m_text->setVisible(!lines.isEmpty());
            setAccessibleName(lines.isEmpty() ? title : title + QStringLiteral(": ") + lines.join(QStringLiteral("; ")));

            const auto actions = row.finished() ? crownRepairShownActions(RepairActions::ForStep(row), demonstration) : QList<RepairActions::Action>();
            if (actions == m_shownActions) return;
            m_shownActions = actions;
            // Hidden at once: deleteLater keeps them on screen until the event loop runs.
            for (auto *button : std::as_const(m_buttons)) {
                button->hide();
                button->deleteLater();
            }
            m_buttons.clear();
            while (m_actions->count() > 0) delete m_actions->takeAt(0);
            for (const auto action : actions) {
                auto *button = new TextButton(RepairActions::Label(action), TextButton::Style::Text, this);
                connect(button, &TextButton::clicked, this, [this, action] { RepairActions::Run(action, this); });
                m_actions->addWidget(button);
                m_buttons << button;
            }
            m_actions->addStretch(1);
        }

    private:
        QString m_step;
        RepairStatusIcon *m_icon;
        QLabel *m_title;
        QLabel *m_text;
        QHBoxLayout *m_actions;
        QList<TextButton *> m_buttons;
        QList<RepairActions::Action> m_shownActions;
    };

    RepairPage::RepairPage(QWidget *parent) : QWidget(parent), m_model(Repair::RepairScreenModel::Initial()) {
        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);
        m_page = new Page({}, Page::Placement::Left, this);
        layout->addWidget(m_page, 1);
        auto *column = m_page->column();

        auto *head = new QHBoxLayout;
        head->setContentsMargins(0, 0, 0, 0);
        head->setSpacing(8);
        m_back = new IconButton(QStringLiteral("back"), tr("Back"), IconButton::Style::Standard, this);
        connect(m_back, &IconButton::clicked, this, &RepairPage::backRequested);
        head->addWidget(m_back, 0, Qt::AlignVCenter);
        auto *title = MakeText(tr("Repair"), TextRole::Page, this);
        title->setAccessibleName(tr("Repair"));
        head->addWidget(title, 1, Qt::AlignVCenter);
        column->addLayout(head);

        m_note = MakeText({}, TextRole::Sub, this);
        m_note->hide();
        column->addWidget(m_note);

        m_status = MakeText({}, TextRole::Sub, this);
        column->addWidget(m_status);

        m_stoppedBox = new QWidget(this);
        m_stoppedLayout = new QVBoxLayout(m_stoppedBox);
        m_stoppedLayout->setContentsMargins(0, 0, 0, 0);
        m_stoppedLayout->setSpacing(4);
        m_stoppedLayout->addWidget(MakeText(tr("The check is stopped"), TextRole::Title, m_stoppedBox));
        m_stoppedLayout->addWidget(makeExportButton(false, m_stoppedBox), 0, Qt::AlignLeft);
        m_stoppedLayout->addWidget(makeSupportButton(false, m_stoppedBox), 0, Qt::AlignLeft);
        m_stoppedBox->hide();
        column->addWidget(m_stoppedBox);

        m_verdictSlot = new QWidget(this);
        m_verdictLayout = new QVBoxLayout(m_verdictSlot);
        m_verdictLayout->setContentsMargins(0, 0, 0, 0);
        m_verdictSlot->hide();
        column->addWidget(m_verdictSlot);

        auto *steps = new QWidget(this);
        m_stepsLayout = new QVBoxLayout(steps);
        m_stepsLayout->setContentsMargins(0, 0, 0, 0);
        m_stepsLayout->setSpacing(0);
        column->addWidget(steps);
        column->addStretch(1);

        m_bar = new CrownRepairBar(this);
        auto *barLayout = new QHBoxLayout(m_bar);
        barLayout->setContentsMargins(16, 12, 16, 12);
        m_mainButton = new TextButton({}, TextButton::Style::Filled, m_bar);
        m_mainButton->setMinimumWidth(200);
        connect(m_mainButton, &TextButton::clicked, this, [this] {
            if (m_model.running) requestStop();
            else emit startRequested();
        });
        barLayout->addStretch(1);
        barLayout->addWidget(m_mainButton);
        barLayout->addStretch(1);
        layout->addWidget(m_bar);

        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, [this] { update(); });
        rebuildSteps();
        refresh();
    }

    // The buttons go in ~QWidget, after the lists: their destroyed must not reach them then.
    RepairPage::~RepairPage() {
        for (auto *button : std::as_const(m_exportButtons)) disconnect(button, &QObject::destroyed, this, nullptr);
        for (auto *button : std::as_const(m_supportButtons)) disconnect(button, &QObject::destroyed, this, nullptr);
    }

    void RepairPage::setModel(const Repair::RepairScreenModel &model) {
        const bool verdictChanged = crownRepairVerdictKey(model.verdict) != crownRepairVerdictKey(m_model.verdict);
        const bool currentChanged = model.current != m_model.current;
        m_model = model;
        if (!m_model.running) m_stopAsked = false;
        if (verdictChanged) rebuildVerdict();
        rebuildSteps();
        refresh();
        if (verdictChanged && m_model.verdict.has_value()) {
            // The verdict comes on top: bring it into view once it is laid out.
            QTimer::singleShot(0, this, [this] { m_page->verticalScrollBar()->setValue(0); });
        } else if (currentChanged && !m_model.current.isEmpty()) {
            for (auto *view : std::as_const(m_steps)) {
                if (view->step() != m_model.current) continue;
                QTimer::singleShot(0, this, [this, view = QPointer<QWidget>(view)] {
                    if (view != nullptr) m_page->ensureWidgetVisible(view, 0, 24);
                });
            }
        }
    }

    void RepairPage::setExportBusy(bool busy) {
        m_exportBusy = busy;
        refresh();
    }

    void RepairPage::setSupportAvailable(bool available) {
        if (available == m_supportAvailable) return;
        m_supportAvailable = available;
        // Which button is the main one of «Причину определить не удалось» depends on it.
        rebuildVerdict();
        refresh();
    }

    void RepairPage::setSupportBusy(bool busy) {
        m_supportBusy = busy;
        refresh();
    }

    void RepairPage::setNote(const QString &note) {
        m_note->setText(note);
        m_note->setVisible(!note.isEmpty());
    }

    // Set once, before a run: a verdict card already built keeps its buttons.
    void RepairPage::setDemonstration(bool demonstration) {
        m_demonstration = demonstration;
        rebuildSteps();
    }

    void RepairPage::enter() {
        m_page->verticalScrollBar()->setValue(0);
        m_back->setFocus(Qt::OtherFocusReason);
        if (!m_model.running) emit startRequested();
    }

    void RepairPage::leave() {
        if (m_model.running) requestStop();
    }

    void RepairPage::setCompact(bool compact) {
        m_page->setCompact(compact);
    }

    void RepairPage::keyPressEvent(QKeyEvent *event) {
        if (event->key() == Qt::Key_Escape) {
            emit backRequested();
            return;
        }
        QWidget::keyPressEvent(event);
    }

    void RepairPage::requestStop() {
        if (m_stopAsked || m_model.undoing) return;
        m_stopAsked = true;
        refresh();
        emit stopRequested();
    }

    TextButton *RepairPage::makeExportButton(bool main, QWidget *parent) {
        auto *button = new TextButton(tr("Save report"), main ? TextButton::Style::Filled : TextButton::Style::Text, parent);
        connect(button, &TextButton::clicked, this, [this] {
            if (!m_exportBusy) emit exportRequested();
        });
        connect(button, &QObject::destroyed, this, [this, button] { m_exportButtons.removeAll(button); });
        m_exportButtons << button;
        return button;
    }

    TextButton *RepairPage::makeSupportButton(bool main, QWidget *parent) {
        auto *button = new TextButton(tr("Send to support"), main ? TextButton::Style::Filled : TextButton::Style::Text, parent);
        connect(button, &TextButton::clicked, this, [this] {
            if (!m_exportBusy && !m_supportBusy) emit supportRequested();
        });
        connect(button, &QObject::destroyed, this, [this, button] { m_supportButtons.removeAll(button); });
        m_supportButtons << button;
        return button;
    }

    void RepairPage::rebuildVerdict() {
        if (m_verdict != nullptr) {
            m_verdict->hide();
            m_verdict->deleteLater();
            m_verdict = nullptr;
        }
        m_verdictSlot->setVisible(m_model.verdict.has_value());
        if (!m_model.verdict.has_value()) return;
        const auto &verdict = *m_model.verdict;

        m_verdict = new Card(m_verdictSlot);
        m_verdict->setClickable(false);
        m_verdict->setRadius(18);
        auto *body = new QVBoxLayout;
        body->setSpacing(6);
        m_verdict->contentLayout()->setContentsMargins(18, 16, 18, 14);
        m_verdict->contentLayout()->addLayout(body, 1);

        body->addWidget(MakeText(RepairTexts::VerdictHeading(verdict.kind), TextRole::Label, m_verdict));
        if (verdict.kind == QLatin1String("cause_found")) {
            body->addWidget(MakeText(RepairTexts::CauseTitle(verdict.cause), TextRole::Title, m_verdict));
            body->addWidget(MakeText(RepairTexts::CauseSteps(verdict.cause), TextRole::Body, m_verdict));
        } else if (verdict.kind != QLatin1String("fixed")) {
            body->addWidget(MakeText(RepairTexts::UnknownText(verdict), TextRole::Body, m_verdict));
        }
        // Each fix says what it changed, so the verdict lists them as they are.
        for (const auto &[step, fix] : verdict.fixes) body->addWidget(MakeText(RepairTexts::FixText(fix), TextRole::Body, m_verdict));

        auto *buttons = new QVBoxLayout;
        buttons->setContentsMargins(0, 6, 0, 0);
        buttons->setSpacing(4);
        for (const auto action : crownRepairShownActions(RepairActions::ForCause(verdict, m_model.steps), m_demonstration)) {
            auto *button = new TextButton(RepairActions::Label(action), TextButton::Style::Filled, m_verdict);
            connect(button, &TextButton::clicked, this, [this, action] { RepairActions::Run(action, this); });
            buttons->addWidget(button, 0, Qt::AlignLeft);
        }
        // «Причину определить не удалось»: the report is the main thing left to do (connection-repair "Итоговый вердикт"):
        // sent to support when telemetry is on, else saved (add-proactive-telemetry, connection-repair delta).
        const bool unknown = verdict.kind == QLatin1String("unknown");
        const bool supportMain = unknown && m_supportAvailable && !m_demonstration;
        buttons->addWidget(makeSupportButton(supportMain, m_verdict), 0, Qt::AlignLeft);
        buttons->addWidget(makeExportButton(unknown && !supportMain, m_verdict), 0, Qt::AlignLeft);
        body->addLayout(buttons);

        // Fixed: done; cause found: something for the user to do; unknown: neutral.
        m_verdict->setTone(verdict.kind == QLatin1String("fixed")         ? Card::Tone::Info
                           : verdict.kind == QLatin1String("cause_found") ? Card::Tone::Warning
                                                                          : Card::Tone::Normal);
        m_verdict->setAccessibleName(RepairTexts::VerdictHeading(verdict.kind));
        m_verdictLayout->addWidget(m_verdict);
    }

    void RepairPage::rebuildSteps() {
        bool same = m_steps.size() == m_model.steps.size();
        for (int i = 0; same && i < m_steps.size(); i++) same = m_steps[i]->step() == m_model.steps[i].step;
        if (!same) {
            for (auto *view : std::as_const(m_steps)) view->deleteLater();
            m_steps.clear();
            for (int i = 0; i < m_model.steps.size(); i++) {
                auto *view = new RepairStepView(m_stepsLayout->parentWidget());
                m_stepsLayout->addWidget(view);
                m_steps << view;
            }
        }
        for (int i = 0; i < m_steps.size(); i++) {
            const auto &row = m_model.steps[i];
            m_steps[i]->setRow(row, m_model.running && !row.finished() && row.step == m_model.current, m_demonstration);
        }
    }

    void RepairPage::refresh() {
        const bool running = m_model.running;
        if (running && m_model.undoing) m_status->setText(tr("Stopping: putting back the settings «Repair» changed…"));
        else if (running && m_stopAsked) m_status->setText(tr("Stopping…"));
        else if (running) m_status->setText(tr("Checking everything VPN depends on…"));
        m_status->setVisible(running);
        m_stoppedBox->setVisible(!running && m_model.stopped);

        if (running && m_model.undoing) m_mainButton->setText(tr("Undoing fixes…"));
        else if (running && m_stopAsked) m_mainButton->setText(tr("Stopping…"));
        else if (running) m_mainButton->setText(tr("Stop"));
        else if (m_model.verdict.has_value() || m_model.stopped) m_mainButton->setText(tr("Check again"));
        else m_mainButton->setText(tr("Start the check"));
        // The stop waits for the run to put things back; pressing again would do nothing.
        m_mainButton->setEnabled(!(running && (m_model.undoing || m_stopAsked)));
        m_mainButton->setButtonStyle(running ? TextButton::Style::Tonal : TextButton::Style::Filled);

        for (auto *button : std::as_const(m_exportButtons)) {
            button->setText(m_exportBusy ? tr("Preparing the report…") : tr("Save report"));
            button->setEnabled(!m_exportBusy && !running);
        }
        // A made-up run (RepairDemo) has no report for support.
        const bool supportShown = (m_supportAvailable || m_supportBusy) && !m_demonstration;
        for (auto *button : std::as_const(m_supportButtons)) {
            button->setVisible(supportShown);
            button->setText(m_supportBusy ? tr("Sending to support…") : tr("Send to support"));
            button->setEnabled(!m_exportBusy && !m_supportBusy && !running);
        }
    }

}
