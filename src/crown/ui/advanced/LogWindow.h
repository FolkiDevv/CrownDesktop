#pragma once

#include <QWidget>

class QPlainTextEdit;
class QTimer;

namespace Crown::Ui {

    // «Журнал» of the advanced mode: the user log (MW_show_log, the app's and the core's lines) as Throne's API serves
    // it from Logging::BufferedLinesAfter, read every half second while the window is on screen. In Throne the log is
    // part of MainWindow; this window only shows the same buffer.
    class LogWindow : public QWidget {
        Q_OBJECT

    public:
        explicit LogWindow(QWidget *parent = nullptr);

    protected:
        void showEvent(QShowEvent *event) override;
        void hideEvent(QHideEvent *event) override;

    private:
        void pull();
        void appendLines(const QStringList &lines);

        QPlainTextEdit *m_text;
        QTimer *m_timer;
        quint64 m_seq = 0;
    };

}
