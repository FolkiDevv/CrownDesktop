#pragma once

#include <QList>
#include <QWidget>

#include "src/crown/repair/RepairScreenModel.h"

class QHBoxLayout;
class QLabel;
class QVBoxLayout;

namespace Crown::Ui {

    class Card;
    class IconButton;
    class Page;
    class RepairStepView;
    class TextButton;

    // The «Починка» screen (connection-repair "Ход проверки", "Итоговый вердикт"; RepairScreen.kt in FolkiDevv/Crown):
    // the checks in their order, a spinner at the one in progress, the status and a short explanation at the finished
    // ones, buttons to the system settings where only the user can change something, and the verdict card on top at the
    // end. It only draws the model it is given (setModel) and asks for the run through its signals: the run (#94)
    // answers them, the report (#95) answers exportRequested. Opened in the simple window from «Настройки» and from
    // the home problem banner (SimpleWindow::showRepair); «Назад» goes back there.
    class RepairPage : public QWidget {
        Q_OBJECT

    public:
        explicit RepairPage(QWidget *parent = nullptr);

        void setModel(const Repair::RepairScreenModel &model);
        const Repair::RepairScreenModel &model() const { return m_model; }

        // While the report is made: «Сохранить отчёт» waits and says so.
        void setExportBusy(bool busy);
        // A line under the title, e.g. that the screen shows a demonstration.
        void setNote(const QString &note);
        // The model is made up (RepairDemo): buttons that change the system are not shown.
        void setDemonstration(bool demonstration);

        // The screen came up: a new run starts unless one is still going (a stopped one putting settings back).
        void enter();
        // The screen goes away («Назад», another section): a run in progress is stopped, as on Android.
        void leave();

        void setCompact(bool compact);

    signals:
        void startRequested();
        void stopRequested();
        void exportRequested();
        // «Назад» or Esc.
        void backRequested();

    protected:
        void keyPressEvent(QKeyEvent *event) override;

    private:
        void refresh();
        void rebuildVerdict();
        void rebuildSteps();
        void requestStop();
        TextButton *makeExportButton(bool main, QWidget *parent);

        Repair::RepairScreenModel m_model;
        Page *m_page;
        IconButton *m_back;
        QLabel *m_note;
        QLabel *m_status;
        QWidget *m_stoppedBox;
        QVBoxLayout *m_stoppedLayout;
        QWidget *m_verdictSlot;
        QVBoxLayout *m_verdictLayout;
        Card *m_verdict = nullptr;
        QVBoxLayout *m_stepsLayout;
        QList<RepairStepView *> m_steps;
        QWidget *m_bar;
        TextButton *m_mainButton;
        QList<TextButton *> m_exportButtons;
        bool m_stopAsked = false;
        bool m_exportBusy = false;
        bool m_demonstration = false;
    };

}
