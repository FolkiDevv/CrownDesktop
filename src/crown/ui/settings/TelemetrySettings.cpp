#include "src/crown/ui/settings/TelemetrySettings.h"

#include <QClipboard>
#include <QCoreApplication>
#include <QDateTime>
#include <QDir>
#include <QElapsedTimer>
#include <QEvent>
#include <QGuiApplication>
#include <QLabel>
#include <QLocale>
#include <QPainter>
#include <QPointer>
#include <QSaveFile>
#include <QTimer>
#include <QVBoxLayout>

#include <limits>

#include "include/api/RPC.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/global/Utils.hpp"
#include "include/ui/utils/NativeFileDialog.h"
#include "src/crown/telemetry/SupportLog.h"
#include "src/crown/ui/pages/SettingsPage.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/SettingsRow.h"

namespace Crown::Ui {
namespace {

    using Crown::Telemetry::SupportLog;

    // How long the core must keep answering "telemetry is off", with no gap in the answers longer than twice the poll,
    // before the last number is forgotten.
    constexpr qint64 kCrownTelemetryForgetAfterMs = 30000;

    // Puts the number for support on the clipboard and says so in the window of where.
    void crownTelemetryCopy(QWidget *where, const QString &number) {
        if (number.isEmpty() || where == nullptr) return;
        QGuiApplication::clipboard()->setText(number);
        Crown::Ui::Snackbar::Show(where, TelemetrySettings::tr("Number %1 copied").arg(number));
    }

    // «10:42» today, «9 дек., 10:42» on another day.
    QString crownTelemetryTime(qint64 ms) {
        const QDateTime t = QDateTime::fromMSecsSinceEpoch(ms);
        const QLocale locale;
        const QString time = locale.toString(t.time(), QLocale::ShortFormat);
        if (t.date() == QDate::currentDate()) return time;
        return locale.toString(t.date(), QStringLiteral("d MMM")) + QStringLiteral(", ") + time;
    }

    // The kind of the last failure (#100), as Crown's AttemptOutcome says it.
    QString crownTelemetryFailure(const QString &kind, const QString &time) {
        if (kind == QLatin1String("no_network")) return TelemetrySettings::tr("%1: no network").arg(time);
        if (kind == QLatin1String("unreachable")) return TelemetrySettings::tr("%1: the server is unreachable").arg(time);
        if (kind == QLatin1String("rejected")) return TelemetrySettings::tr("%1: the server refused the data").arg(time);
        if (kind == QLatin1String("waiting")) return TelemetrySettings::tr("%1: the server asked to wait").arg(time);
        return TelemetrySettings::tr("%1: the data was not delivered").arg(time);
    }

    // A small turning arc: the send waits for the backend up to 100 s.
    class CrownTelemetrySpinner : public QWidget {
    public:
        explicit CrownTelemetrySpinner(QWidget *parent) : QWidget(parent), m_timer(new QTimer(this)) {
            setFixedSize(22, 22);
            m_timer->setInterval(30);
            QObject::connect(m_timer, &QTimer::timeout, this, [this] {
                m_angle = (m_angle + 12) % 360;
                update();
            });
        }

    protected:
        void showEvent(QShowEvent *) override { m_timer->start(); }
        void hideEvent(QHideEvent *) override { m_timer->stop(); }
        void paintEvent(QPaintEvent *) override {
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(QPen(Crown::Ui::Colors().primary, 2.5, Qt::SolidLine, Qt::RoundCap));
            p.drawArc(QRectF(rect()).adjusted(3, 3, -3, -3), -m_angle * 16, 270 * 16);
        }

    private:
        QTimer *m_timer;
        int m_angle = 0;
    };

    // The rows of both sections and what keeps them current. A child of the page.
    class CrownTelemetryRows : public QObject {
    public:
        explicit CrownTelemetryRows(Crown::Ui::SettingsPage *page) : QObject(page), m_page(page), m_timer(new QTimer(this)) {
            // «Телеметрия»: hidden until the core says it is on.
            m_explain = row(TelemetrySettings::tr("Telemetry of your provider"),
                            TelemetrySettings::tr("Your administrator issued the subscription, so Crown sends them reports of connection "
                                                  "failures and crashes. Server addresses of other subscriptions and your traffic are "
                                                  "not sent. There is no switch: you agreed to it when you got the subscription."));
            m_delivery = row(TelemetrySettings::tr("Last delivery"));
            m_waiting = row(TelemetrySettings::tr("Waiting to be sent"));
            m_failure = row(TelemetrySettings::tr("The last attempt failed"));
            m_logPending = row(TelemetrySettings::tr("A log waits to be sent"), TelemetrySettings::tr("It goes with the next delivery."));
            m_lastLog = row(TelemetrySettings::tr("Last log sent"));
            m_lastLog->setChevron(false);
            m_farewell = row(TelemetrySettings::tr("Farewell send in progress"),
                             TelemetrySettings::tr("The subscription was removed. The waiting reports are sent, then deleted from this "
                                                   "computer."));
            for (auto *r : {m_explain, m_delivery, m_waiting, m_failure, m_logPending, m_lastLog, m_farewell}) {
                r->hide();
                page->addRow(SettingsPage::Slot::Telemetry, r);
            }
            // A click on the last number copies it.
            connect(m_lastLog, &SettingsRow::clicked, this, [this] { copy(SupportLog::LastNumber()); });

            // «Поддержка».
            m_send = row(TelemetrySettings::tr("Send the log to support"));
            m_spinner = new CrownTelemetrySpinner(m_send);
            m_send->setTrailing(m_spinner);
            m_spinner->hide();
            m_send->hide();
            connect(m_send, &SettingsRow::clicked, this, [this] { send(); });
            page->addRow(SettingsPage::Slot::Support, m_send);
            auto *save = row(TelemetrySettings::tr("Save the log"), TelemetrySettings::tr("To a file, to give it to support yourself"));
            save->setChevron(true);
            connect(save, &SettingsRow::clicked, this, [this] { saveLog(); });
            page->addRow(SettingsPage::Slot::Support, save);

            auto *log = SupportLog::instance();
            connect(log, &SupportLog::busyChanged, this, [this] { updateSend(); });
            connect(log, &SupportLog::finished, this, [this](const SupportLog::Result &result) { showResult(result); });
            updateSend();
            updateLastLog();

            m_timer->setInterval(Crown::Ui::TelemetrySettings::StatusIntervalMs);
            connect(m_timer, &QTimer::timeout, this, [this] { poll(); });
            m_timer->start();
            page->installEventFilter(this);
            // Once at the start: a settings page opened later already knows whether the sections are there.
            QTimer::singleShot(0, this, [this] { poll(true); });
        }

    protected:
        bool eventFilter(QObject *watched, QEvent *event) override {
            if (watched == m_page && event->type() == QEvent::Show) poll();
            return QObject::eventFilter(watched, event);
        }

    private:
        SettingsRow *row(const QString &title, const QString &subtitle = {}) {
            return new SettingsRow(title, subtitle, m_page);
        }

        // Reads the status off the main thread; only while the settings are on screen, unless forced.
        void poll(bool force = false) {
            if (m_polling || (!force && (m_page == nullptr || !m_page->isVisible()))) return;
            m_polling = true;
            const QPointer<CrownTelemetryRows> self(this);
            runOnNewThread([self] {
                bool ok = false;
                const auto status = Crown::API::Telemetry::Status(::API::defaultClient, &ok);
                if (auto *app = QCoreApplication::instance()) {
                    QMetaObject::invokeMethod(app, [self, ok, status] {
                        if (self) self->apply(ok, status);
                    }, Qt::QueuedConnection);
                }
            });
        }

        void apply(bool ok, const crown::TelemetryStatus &status) {
            m_polling = false;
            // A core that does not answer (stopped, restarting, telemetry not built in) shows nothing.
            const bool wasEnabled = m_enabled;
            m_enabled = ok && status.enabled.value_or(false);
            const bool farewell = ok && status.farewell.value_or(false);
            const bool shown = m_enabled || farewell;
            // Telemetry came back (an own subscription again): a send may work now.
            if (m_enabled && !wasEnabled) m_unavailable = false;
            // The core says telemetry ended (no own subscription, no farewell): the number was for that provider. Only
            // once it has said so for a while without a break: a core just restarted answers "off" until the client
            // gives it the device.
            const bool gap = !m_lastAnswer.isValid() || m_lastAnswer.elapsed() > 2 * Crown::Ui::TelemetrySettings::StatusIntervalMs;
            m_lastAnswer.start();
            if (!ok || shown) {
                m_offSince.invalidate();
            } else {
                if (gap || !m_offSince.isValid()) m_offSince.start();
                if (m_offSince.elapsed() >= kCrownTelemetryForgetAfterMs) SupportLog::ForgetLastNumber();
            }
            m_explain->setVisible(shown);

            const qint64 delivered = status.last_delivery_t.value_or(0);
            m_delivery->setValue(delivered > 0 ? crownTelemetryTime(delivered) : TelemetrySettings::tr("Not yet"));
            m_delivery->setVisible(shown);
            m_waiting->setValue(QString::number(status.pending_events.value_or(0)));
            m_waiting->setVisible(shown);

            const qint64 failed = status.last_failure_t.value_or(0);
            const bool failing = failed > 0 && failed >= delivered;
            if (failing) {
                m_failure->setSubtitle(crownTelemetryFailure(QString::fromStdString(status.last_failure_kind.value_or(std::string())),
                                                             crownTelemetryTime(failed)));
            }
            m_failure->setVisible(shown && failing);
            m_logPending->setVisible(shown && status.log_pending.value_or(false));
            updateLastLog();
            m_lastLog->setVisible(shown && !SupportLog::LastNumber().isEmpty());
            m_farewell->setVisible(shown && farewell);
            updateSend();
        }

        void updateLastLog() {
            const QString number = SupportLog::LastNumber();
            if (number.isEmpty()) return;
            const qint64 t = SupportLog::LastNumberTime();
            m_lastLog->setSubtitle(t > 0 ? TelemetrySettings::tr("Number %1, %2. Click to copy.").arg(number, crownTelemetryTime(t))
                                         : TelemetrySettings::tr("Number %1. Click to copy.").arg(number));
            // Clickable, without a chevron: the click copies.
            m_lastLog->setClickable(true);
        }

        // The send row: hidden without telemetry; inactive with a spinner while a send is under way; inactive with a
        // reason after the core answered that no log can go.
        void updateSend() {
            const bool busy = SupportLog::instance()->busy();
            m_send->setVisible(m_enabled || busy);
            m_spinner->setVisible(busy);
            if (busy) {
                m_send->setChevron(false);
                m_send->setSubtitle(TelemetrySettings::tr("Sending… This can take up to two minutes."));
            } else if (m_unavailable) {
                m_send->setChevron(false);
                m_send->setSubtitle(TelemetrySettings::tr("Not available yet. Save the log to a file and give it to support."));
            } else {
                m_send->setChevron(true);
                m_send->setSubtitle(TelemetrySettings::tr("The log of the app and the core, cleaned of keys and addresses. Support "
                                                          "gets a number to find it."));
            }
        }

        void send() {
            // A second click while one is under way starts nothing (the row is inactive then anyway).
            if (!m_unavailable) SupportLog::instance()->start();
        }

        void showResult(const SupportLog::Result &result) {
            const bool button = result.reason == QLatin1String("button");
            // Only the button's own answer: a «Починка» archive can be refused for reasons of its own (too large).
            if (button && result.outcome == SupportLog::Outcome::Unavailable) m_unavailable = true;
            updateSend();
            updateLastLog();
            if (m_page == nullptr) return;
            if (result.outcome == SupportLog::Outcome::Sent) m_lastLog->setVisible(m_explain->isVisibleTo(m_page));
            // The report of «Починка» shows its answer there.
            if (!button) return;
            TelemetrySettings::ShowSendResult(m_page, result);
        }

        void copy(const QString &number) { crownTelemetryCopy(m_page, number); }

        void saveLog() {
            if (m_page == nullptr) return;
            const QString stamp = QDateTime::currentDateTime().toString(QStringLiteral("yyyyMMdd-HHmmss"));
            const QString name = QStringLiteral("Crown-log-%1.log").arg(stamp);
            const QString path = NativeFileDialog::getSaveFileName(m_page->window(), TelemetrySettings::tr("Save the log"),
                                                                   QDir::home().filePath(name),
                                                                   TelemetrySettings::tr("Log files (*.log);;All files (*)"));
            if (path.isEmpty() || m_page == nullptr) return;
            // Everything still on disk, not only the part that goes to support.
            const QByteArray log = SupportLog::Collect(std::numeric_limits<qint64>::max() / 2);
            QSaveFile out(path);
            const bool ok = !log.isEmpty() && out.open(QIODevice::WriteOnly) && out.write(log) == log.size() && out.commit();
            Crown::Ui::Snackbar::Show(m_page, ok ? TelemetrySettings::tr("Log saved: %1").arg(QDir::toNativeSeparators(path))
                                                 : TelemetrySettings::tr("Could not save the log"));
        }

        QPointer<Crown::Ui::SettingsPage> m_page;
        QTimer *m_timer;
        SettingsRow *m_explain;
        SettingsRow *m_delivery;
        SettingsRow *m_waiting;
        SettingsRow *m_failure;
        SettingsRow *m_logPending;
        SettingsRow *m_lastLog;
        SettingsRow *m_farewell;
        SettingsRow *m_send;
        QWidget *m_spinner;
        bool m_polling = false;
        bool m_enabled = false;
        // The core answered «unavailable» to a send: no cleaning or no own subscription. Until the next start.
        bool m_unavailable = false;
        // Since when the core keeps answering "telemetry is off"; when the last answer came.
        QElapsedTimer m_offSince;
        QElapsedTimer m_lastAnswer;
    };

} // namespace

    void TelemetrySettings::AddRows(SettingsPage *page) {
        new CrownTelemetryRows(page);
    }

    void TelemetrySettings::ShowSendResult(QWidget *parent, const Crown::Telemetry::SupportLog::Result &result) {
        if (parent == nullptr) return;
        auto *dialog = new Crown::Ui::InWindowDialog(parent);
        switch (result.outcome) {
            case SupportLog::Outcome::Sent: {
                dialog->setTitle(TelemetrySettings::tr("The log is sent"));
                dialog->addParagraph(TelemetrySettings::tr("Give this number to support:"));
                auto *number = Crown::Ui::MakeText(result.number, Crown::Ui::TextRole::Page, dialog);
                number->setTextInteractionFlags(Qt::TextSelectableByMouse);
                number->setAccessibleName(TelemetrySettings::tr("Number for support"));
                dialog->contentLayout()->addWidget(number);
                dialog->addButton(TelemetrySettings::tr("Close"));
                const QString text = result.number;
                const QPointer<QWidget> where(parent);
                dialog->addButton(TelemetrySettings::tr("Copy"), [where, text] { crownTelemetryCopy(where, text); },
                                  Crown::Ui::TextButton::Style::Filled);
                break;
            }
            case SupportLog::Outcome::Later:
                dialog->setTitle(TelemetrySettings::tr("We will send it when there is a connection"));
                dialog->addParagraph(TelemetrySettings::tr(
                    "The log is kept on this computer and goes to support with the next delivery."));
                dialog->addButton(TelemetrySettings::tr("OK"));
                break;
            case SupportLog::Outcome::Refused:
                dialog->setTitle(TelemetrySettings::tr("The server did not accept the log"));
                dialog->addParagraph(TelemetrySettings::tr("Save the log to a file and give it to support yourself."));
                dialog->addButton(TelemetrySettings::tr("OK"));
                break;
            case SupportLog::Outcome::Failed:
                dialog->setTitle(TelemetrySettings::tr("Could not collect the log"));
                dialog->addParagraph(TelemetrySettings::tr("Try again later, or save the log to a file and give it to support "
                                                           "yourself."));
                dialog->addButton(TelemetrySettings::tr("OK"));
                break;
            case SupportLog::Outcome::Unavailable:
                dialog->setTitle(TelemetrySettings::tr("Sending the log is not available"));
                dialog->addParagraph(TelemetrySettings::tr("Save the log to a file and give it to support yourself."));
                dialog->addButton(TelemetrySettings::tr("OK"));
                break;
        }
        dialog->open();
    }

}
