#pragma once

#include <QObject>

#include "src/crown/repair/RepairScreenModel.h"

class QTimer;

namespace Crown::Ui {

    class RepairPage;

    // A demonstration of «Починка» on scripted data: «Исправили сами», «Причина найдена», «Причину определить не
    // удалось», one per run, with the progress, «Остановить» and the rollback. Until the run (#94) answers the screen it
    // plays there, marked as a demonstration; with CROWN_REPAIR_DEMO set it plays unmarked, for screenshots:
    // - "1" (or anything else): the three outcomes in turn, one per run;
    // - "fixed", "cause_found", "unknown": always that one.
    class RepairDemo : public QObject {
        Q_OBJECT

    public:
        static bool Requested();
        // Answers the page's start and stop (RepairReportSave answers the export). marked: the page says it shows a demonstration.
        static RepairDemo *Attach(RepairPage *page, bool marked);

    private:
        struct Scenario {
            QList<Repair::StepRow> results;
            Repair::Verdict verdict;
        };

        RepairDemo(RepairPage *page, bool marked);
        static QList<Scenario> Scenarios();

        void start();
        void stop();
        void advance();
        void publish();

        RepairPage *m_page;
        QTimer *m_timer;
        QList<Scenario> m_scenarios;
        int m_next = 0;
        Scenario m_scenario;
        Repair::RepairScreenModel m_model;
        int m_step = -1;
    };

}
