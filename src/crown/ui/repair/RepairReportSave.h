#pragma once

#include <functional>

#include <QByteArray>
#include <QObject>
#include <QPointer>
#include <QString>

#include "src/crown/repair/RepairReport.h"

namespace Crown::Ui {

    class RepairPage;

    // The report of «Починка», made on the user's press only (connection-repair "Экспорт отчёта", "Отправка отчёта и
    // результатов проверок"): gathers the client's part off the main thread (Repair::Report::BuildRequest) and has the
    // core clean and pack it (CrownRepairExport, #93). Then
    // - «Сохранить отчёт» (#95) saves the archive where the user chooses, «Загрузки» by default, and offers «Показать в
    //   папке». Nothing goes to the network;
    // - «Отправить в поддержку» (#109) gives the archive as it is to CrownTelemetrySendLog with the reason "repair"
    //   (Crown::Telemetry::SupportLog) and shows the number, or why it did not go, as the button of «Настройки» does.
    //   Offered only while telemetry is on (CrownTelemetryStatus, asked off the main thread at each start of a run).
    // The page's report buttons wait while the report is made (setExportBusy) and the send button while a log goes
    // (setSupportBusy).
    class RepairReportSave : public QObject {
        Q_OBJECT

    public:
        // What the run gives the report, asked on the main thread at each click.
        using RunSource = std::function<Repair::Report::Run()>;

        // Answers page's exportRequested and supportRequested; lives as long as the page.
        static RepairReportSave *Attach(RepairPage *page, RunSource source);

    private:
        enum class Purpose { Save, Send };

        RepairReportSave(RepairPage *page, RunSource source);

        void start(Purpose purpose);
        void built(const QByteArray &archive, const QString &fileName, const QString &error);
        void save(const QByteArray &archive, const QString &fileName);
        void written(const QString &path, const QString &error);
        void finish();
        // Asks the core whether telemetry is on; the page shows «Отправить в поддержку» by the answer.
        void checkSupport();

        QPointer<RepairPage> m_page;
        RunSource m_source;
        bool m_busy = false;
        Purpose m_purpose = Purpose::Save;
        bool m_checking = false;
    };

}
