#pragma once

#ifndef Q_MOC_RUN
#include <core/crown/api/crown.pb.h>
#endif

#include <memory>
#include <optional>
#include <vector>

#include <QObject>
#include <QPointer>

#include "src/crown/repair/RepairEngine.h"
#include "src/crown/repair/RepairScreenModel.h"

namespace Crown::Ui {
    class RepairPage;
}

// The run of «Починка» in the client (#94; S/repair/RepairViewModel.kt of Crown for Android): answers the screen's
// start and stop (src/crown/ui/repair/RepairPage), runs RepairEngine over DesktopRepairChecks on a thread of its own,
// shows its progress, and asks the core for the verdict at the end. One run at a time: a start while a run goes (also
// while a stopped one puts its changes back) does nothing. Changes a run could not put back are tried again before the
// next run reads anything. Every run that ended goes to telemetry as repair_run (RecordRun, #109). Main thread.
//
// The remote change run_repair (#105, #109; S/repair/RemoteRepair.kt) runs the same engine without opening the window:
// only the checks and the fixes with their rollback journal, never the VPN started for the checks through it (they are
// «не проверено: VPN выключен» then) and so no dialog. A remote run asked for while a run goes starts after it. It stays
// off the screen: the screen keeps the user's last run (and its report), cannot stop the remote run, and a run the user
// starts meanwhile waits for it.
namespace Crown::Repair {

    class RepairRunner : public QObject {
        Q_OBJECT

    public:
        // Answers page's startRequested and stopRequested; lives as long as the page.
        static RepairRunner *Attach(Ui::RepairPage *page);
        // The runner of the simple window; nullptr without one (the classic interface only).
        static RepairRunner *Instance();

        bool running() const { return m_running; }

        // «Проверить снова», and the screen coming up.
        void start();
        // The remote change run_repair: starts a run without the window, or after the run that goes now.
        void startRemote();
        // «Остановить»: the check in flight and those after it are «не проверено: остановлено», and every change of the
        // run is put back.
        void stop();

        // The last run, for the report (#95): its results in the order of the plan (empty before the first run), its
        // verdict (none for a stopped run) and when it ended (epoch ms, 0 while none has).
        std::vector<crown::RepairStepResult> results() const;
        std::optional<crown::RepairVerdict> verdict() const { return m_verdict; }
        qint64 endedAtMs() const { return m_endedAtMs; }

    signals:
        void modelChanged(const Crown::Repair::RepairScreenModel &model);
        // A run ended: finished with a verdict, or stopped.
        void finished();

    private:
        explicit RepairRunner(Ui::RepairPage *page);

        // trigger: kRunTriggerUser or kRunTriggerRemote.
        void begin(const QString &trigger);
        void launch(quint64 run, const std::shared_ptr<StopSignal> &stop, bool mayStartVpn);
        void onProgress(quint64 run, const RepairProgress &progress);
        void onFinished(quint64 run, const RepairProgress &progress, const std::optional<crown::RepairVerdict> &verdict);
        void publish();

        QPointer<Ui::RepairPage> m_page;
        RepairScreenModel m_model;
        bool m_running = false;
        quint64 m_run = 0;
        std::shared_ptr<StopSignal> m_stop;
        Done m_results;
        std::optional<crown::RepairVerdict> m_verdict;
        qint64 m_endedAtMs = 0;
        // Who asked for the run that goes or went last.
        QString m_trigger;
        // run_repair came while a run went: a remote run starts once it ends.
        bool m_remotePending = false;
        // The user started a run while a remote one went: it starts once that ends.
        bool m_userPending = false;
    };

    // The screen's model of a progress (and the verdict of a finished run).
    RepairScreenModel ScreenModel(const RepairProgress &progress, bool running, const std::optional<crown::RepairVerdict> &verdict);

} // namespace Crown::Repair
