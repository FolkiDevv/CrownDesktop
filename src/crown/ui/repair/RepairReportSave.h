#pragma once

#include <functional>

#include <QByteArray>
#include <QObject>
#include <QPointer>
#include <QString>

#include "src/crown/repair/RepairReport.h"

namespace Crown::Ui {

    class RepairPage;

    // «Сохранить отчёт» of «Починка» (#95; connection-repair "Экспорт отчёта", "Без автоматической отправки"): gathers
    // the client's part of the report off the main thread (Repair::Report::BuildRequest), has the core clean and pack it
    // (CrownRepairExport, #93), and saves the archive where the user chooses, «Загрузки» by default; then offers «Показать
    // в папке». Nothing goes to the network. The page's buttons wait while the report is made (setExportBusy).
    class RepairReportSave : public QObject {
        Q_OBJECT

    public:
        // What the run gives the report, asked on the main thread at each click.
        using RunSource = std::function<Repair::Report::Run()>;

        // Answers page's exportRequested; lives as long as the page.
        static RepairReportSave *Attach(RepairPage *page, RunSource source);

    private:
        RepairReportSave(RepairPage *page, RunSource source);

        void start();
        void built(const QByteArray &archive, const QString &fileName, const QString &error);
        void written(const QString &path, const QString &error);
        void finish();

        QPointer<RepairPage> m_page;
        RunSource m_source;
        bool m_busy = false;
    };

}
