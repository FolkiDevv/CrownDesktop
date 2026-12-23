#pragma once

#include <QObject>

#ifndef Q_MOC_RUN
#include <core/crown/api/crown.pb.h>
#endif

class QTimer;

namespace Crown::AutoSelector {

    // «Авто» учится (ADR 0014): the switch, the copy of the core's memory on disk (the core may run elevated and never
    // writes the user's files).
    class AutoMemory : public QObject {
        Q_OBJECT

    public:
        // CrownSettings: whether «Авто» learns; on until the user turns it off. Takes effect with the next connection.
        static constexpr auto Key = "auto_learning";
        // In the data directory, apart from crown.json: a backup does not carry it to another device and its networks.
        static constexpr auto StoragePath = "crown/auto-memory.json";

        // Main thread; created by Ui::Install.
        static AutoMemory *instance();
        // Main thread: the switch.
        static bool Enabled();
        // Any thread, for StartPrepare: the switch and the kept memory for this Start.
        static void PrepareStart(crown::PrepareStartRequest &request);
        // The same thread: the core took request.
        static void Started(const crown::PrepareStartRequest &request);
        // Any thread: the running connection was started with learning on.
        static bool Running();

    private:
        explicit AutoMemory(QObject *parent = nullptr);
        void onPhase();
        // Asks the core for what is new and writes it down, on a thread of its own.
        void keep();

        QTimer *m_timer;
        bool m_connected = false;
    };

}
