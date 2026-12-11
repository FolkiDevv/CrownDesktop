#include "src/crown/ui/telemetry/RemoteHistory.h"

#include <QDateTime>
#include <QEvent>
#include <QFrame>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLocale>
#include <QPointer>
#include <QScrollArea>
#include <QVBoxLayout>

#include <algorithm>
#include <functional>
#include <memory>
#include <thread>
#include <utility>

#include "include/api/RPC.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/engine/EngineHost.h"
#include "include/engine/supervisor/CoreSupervisor.h"
#include "include/global/Utils.hpp"
#include "src/crown/telemetry/RemoteChangeText.h"
#include "src/crown/telemetry/RemoteChanges.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/pages/SettingsPage.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/Pressable.h"
#include "src/crown/ui/widgets/SettingsRow.h"

namespace {

    // Runs onShow each time the watched widget is shown: the settings page opened.
    class CrownHistoryOnShow : public QObject {
    public:
        CrownHistoryOnShow(QWidget *watched, std::function<void()> onShow) : QObject(watched), m_onShow(std::move(onShow)) {
            watched->installEventFilter(this);
        }

    protected:
        bool eventFilter(QObject *watched, QEvent *event) override {
            if (event->type() == QEvent::Show) m_onShow();
            return QObject::eventFilter(watched, event);
        }

    private:
        std::function<void()> m_onShow;
    };

    struct CrownHistoryRead {
        bool ok = false;
        // Telemetry is on, or the farewell send runs.
        bool enabled = false;
        crown::TelemetryRemoteHistory history;
    };

    // Reads the history (and whether telemetry is on) off the main thread; done runs on guard's thread, unless guard is
    // gone by then.
    void crownHistoryRead(QObject *guard, const std::function<void(const CrownHistoryRead &)> &done) {
        const QPointer<QObject> target(guard);
        std::thread([target, done] {
            CrownHistoryRead read;
            bool statusOK = false;
            const auto status = Crown::API::Telemetry::Status(::API::defaultClient, &statusOK);
            read.enabled = statusOK && (status.enabled.value_or(false) || status.farewell.value_or(false));
            read.history = Crown::API::Telemetry::RemoteHistory(::API::defaultClient, &read.ok);
            QMetaObject::invokeMethod(qApp, [target, done, read] {
                if (target != nullptr) done(read);
            }, Qt::QueuedConnection);
        }).detach();
    }

    // The settings row's reads: one at a time; asked while one runs, it runs once more after it. A late answer never
    // overwrites a newer one, and quick page switches start no pile of threads. Main thread only.
    struct CrownHistoryRefresh {
        bool busy = false;
        bool again = false;
    };

    void crownHistoryRefresh(Crown::Ui::SettingsRow *row, const std::shared_ptr<CrownHistoryRefresh> &state) {
        if (state->busy) {
            state->again = true;
            return;
        }
        state->busy = true;
        crownHistoryRead(row, [row, state](const CrownHistoryRead &read) {
            state->busy = false;
            row->setVisible(read.enabled || (read.ok && !read.history.entries.empty()));
            if (std::exchange(state->again, false)) crownHistoryRefresh(row, state);
        });
    }

    QWidget *crownHistoryEntry(const crown::TelemetryRemoteHistoryEntry &entry, QWidget *parent) {
        using Crown::Telemetry::RemoteChangeText;
        auto *item = new QWidget(parent);
        auto *layout = new QVBoxLayout(item);
        layout->setContentsMargins(0, 8, 0, 8);
        layout->setSpacing(2);

        const auto when = QDateTime::fromMSecsSinceEpoch(entry.received_t.value_or(0)).toLocalTime();
        layout->addWidget(Crown::Ui::MakeText(QStringLiteral("%1 · %2").arg(QLocale().toString(when, QLocale::ShortFormat), RemoteChangeText::Author()),
                                              Crown::Ui::TextRole::Sub, item));
        const QString status = QString::fromStdString(entry.status.value_or(std::string()));
        layout->addWidget(Crown::Ui::MakeText(RemoteChangeText::Status(status), Crown::Ui::TextRole::Title, item));

        QList<Crown::Telemetry::RemoteSetting> settings;
        const auto document = QJsonDocument::fromJson(QByteArray::fromStdString(entry.settings_json.value_or(std::string())));
        if (document.isArray()) {
            // The record's form (remote.Record.Settings): [{key, before, after}].
            for (const auto &item : document.array()) {
                const auto row = item.toObject();
                settings.append({row.value(QLatin1String("key")).toString(), row.value(QLatin1String("before")), row.value(QLatin1String("after"))});
            }
        } else {
            // The change's form: {key: after}, the values after only.
            const auto object = document.object();
            for (const QString key : {QStringLiteral("traffic_mode"), QStringLiteral("remote_dns"), QStringLiteral("direct_dns"), QStringLiteral("mtu"),
                                      QStringLiteral("vpn_ipv6"), QStringLiteral("sub_auto_update")}) {
                if (object.contains(key)) settings.append({key, QJsonValue::Null, object.value(key)});
            }
        }
        const auto actions = QJsonDocument::fromJson(QByteArray::fromStdString(entry.actions_json.value_or(std::string()))).array();
        QStringList skipped;
        for (const auto &s : entry.skipped) skipped << QString::fromStdString(s);
        const QStringList lines = status == QLatin1String("rejected") ? QStringList() : RemoteChangeText::Lines(settings, actions, skipped);
        if (!lines.isEmpty()) {
            auto *text = Crown::Ui::MakeText(lines.join(QLatin1Char('\n')), Crown::Ui::TextRole::Body, item);
            text->setWordWrap(true);
            layout->addWidget(text);
        }
        return item;
    }

    void crownHistoryShow(QWidget *inWindow, const crown::TelemetryRemoteHistory &history) {
        auto *dialog = new Crown::Ui::InWindowDialog(inWindow);
        dialog->setTitle(Crown::Ui::RemoteHistory::tr("Administrator changes"));
        if (history.entries.empty()) {
            dialog->addParagraph(Crown::Ui::RemoteHistory::tr("No changes yet"));
        } else {
            auto *scroll = new QScrollArea(dialog);
            scroll->setFrameShape(QFrame::NoFrame);
            scroll->setWidgetResizable(true);
            scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
            auto *body = new QWidget(scroll);
            body->setAttribute(Qt::WA_TranslucentBackground);
            auto *column = new QVBoxLayout(body);
            column->setContentsMargins(0, 0, 0, 0);
            column->setSpacing(0);
            for (const auto &entry : history.entries) column->addWidget(crownHistoryEntry(entry, body));
            column->addStretch(1);
            scroll->setWidget(body);
            scroll->viewport()->setAutoFillBackground(false);
            scroll->setMinimumWidth(420);
            scroll->setMinimumHeight(std::min<int>(360, 90 * static_cast<int>(history.entries.size())));
            scroll->setMaximumHeight(480);
            dialog->contentLayout()->addWidget(scroll);
        }
        dialog->addButton(Crown::Ui::RemoteHistory::tr("Close"));
        dialog->open();
    }

}

namespace Crown::Ui {

    void RemoteHistory::Install() {
        QObject::connect(Telemetry::RemoteChanges::instance(), &Telemetry::RemoteChanges::notificationDue, qApp, [](const QStringList &lines) {
            if (lines.isEmpty()) return;
            ShowNotification(Telemetry::RemoteChangeText::Title(), lines.join(QLatin1Char('\n')), [] { OpenFromNotification(); });
        });
    }

    SettingsRow *RemoteHistory::MakeRow(QWidget *parent) {
        auto *row = new SettingsRow(tr("Administrator changes"), tr("What the administrator of your subscription changed on this computer"), parent);
        row->setChevron(true);
        row->hide();
        QObject::connect(row, &SettingsRow::clicked, row, [row] { Open(row); });
        const auto refresh = [row, state = std::make_shared<CrownHistoryRefresh>()] { crownHistoryRefresh(row, state); };
        refresh();
        QObject::connect(Telemetry::RemoteChanges::instance(), &Telemetry::RemoteChanges::historyChanged, row, refresh);
        // Telemetry turns on with an own subscription, which the core learns after each connection.
        QObject::connect(Engine::host()->supervisor(), &Engine::CoreSupervisor::rpcConnected, row, refresh);
        // The core knows whether telemetry is on only once the client gave it the device; the settings opened later ask again.
        if (parent != nullptr) new CrownHistoryOnShow(parent, refresh);
        return row;
    }

    void RemoteHistory::Open(QWidget *inWindow) {
        crownHistoryRead(inWindow, [inWindow](const CrownHistoryRead &read) {
            if (!read.ok) {
                Snackbar::Show(inWindow, tr("Could not read the history of changes"));
                return;
            }
            crownHistoryShow(inWindow, read.history);
        });
    }

    void RemoteHistory::OpenFromNotification() {
        // The simple interface's screen, whatever interface is active (as on the phone).
        if (!SimpleActive()) OpenSimple();
        auto *window = Window();
        if (window == nullptr) return;
        window->showSection(SimpleWindow::Section::Settings);
        ActivateWindow(window);
        Open(window->settingsPage());
    }

}
