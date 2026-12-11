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
// next run reads anything. Main thread.
namespace Crown::Repair {

    class RepairRunner : public QObject {
        Q_OBJECT

    public:
        // Answers page's startRequested and stopRequested; lives as long as the page.
        static RepairRunner *Attach(Ui::RepairPage *page);

        bool running() const { return m_running; }

        // «Проверить снова», and the screen coming up.
        void start();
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

        void launch(quint64 run, const std::shared_ptr<StopSignal> &stop);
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
    };

    // The screen's model of a progress (and the verdict of a finished run).
    RepairScreenModel ScreenModel(const RepairProgress &progress, bool running, const std::optional<crown::RepairVerdict> &verdict);

} // namespace Crown::Repair
