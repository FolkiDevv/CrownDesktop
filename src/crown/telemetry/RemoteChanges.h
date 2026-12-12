#pragma once

#include <functional>

#include <QObject>
#include <QStringList>

namespace Crown::Telemetry {

    // Удалённые изменения in the client (#105, spec remote-changes): the core checked and claimed them (#97, #100); the
    // client applies each the way a local edit does, reports what it did with CrownTelemetryRemoteChangeResult and
    // shows «Настройки изменены администратором». Ports the applying half of RemoteChanges.kt of FolkiDevv/Crown.
    //
    // A worker thread long-polls CrownTelemetryRemoteChanges. For each change, in order:
    //  1. the state blob goes to disk (SetStateSaver): the core claimed the change and moved last_n, and a crash before
    //     the blob is stored would bring the old last_n back and let the same change in again (PR #117);
    //  2. the settings, on the main thread, through Engine::SettingsService and TrafficModes as the settings screens do;
    //     a running VPN reconnects once, as after the user's edit; with the VPN off they are only written;
    //  3. the actions in their order: update_subscription, reconnect, select_server (service_off with the VPN off;
    //     never turns it on), run_repair («Починка» without the window, RepairRunner::startRemote, #109), send_log;
    //  4. the result, then the notification (none for a change of only send_log and update_subscription).
    // A change the client already answered in this process gets the same result again, never a second application.
    class RemoteChanges : public QObject {
        Q_OBJECT

    public:
        // Main thread.
        static RemoteChanges *instance();

        // Writes the telemetry state blob to disk now (#103's client): called on the worker thread right before a
        // change is applied. False when it could not; the change is then still applied after a few tries, so a disk that
        // stays read-only does not block the operator for good. install() sets TelemetryClient::SaveNow (#103).
        static void SetStateSaver(std::function<bool()> saver);

        // Main thread, from Crown::Ui::Install: the state saver, then the poll. A core connection stops the poll of
        // the old core; TelemetryClient::restored() (its RestoreState answered) starts the poll of the new one.
        void install();

    public slots:
        // (Re)starts the long poll for the current core process.
        void start();
        // Stops it: the core went away, or the app quits.
        void stop();

    signals:
        // Main thread: a change was applied or answered; the history screen reads the history again.
        void historyChanged();
        // Main thread: «Настройки изменены администратором» is due, with the lines of the change. The UI shows it
        // (RemoteHistory::Install).
        void notificationDue(const QStringList &lines);

    private:
        explicit RemoteChanges(QObject *parent = nullptr);
    };

}
