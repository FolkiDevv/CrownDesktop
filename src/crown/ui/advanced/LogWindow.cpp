#include "src/crown/ui/advanced/LogWindow.h"

#include <QClipboard>
#include <QGuiApplication>
#include <QHBoxLayout>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QScrollBar>
#include <QTimer>
#include <QVBoxLayout>

#include "include/global/Configs.hpp"
#include "include/global/LogBuffer.hpp"
#include "include/global/Utils.hpp"

namespace {

    constexpr int crownLogPollMs = 500;
    // Lines taken from the buffer per read; a backlog is read in several.
    constexpr int crownLogBatch = 1000;

    // As many lines as the classic interface's log keeps.
    int crownLogLineLimit() {
        const int limit = Configs::dataManager->settingsRepo->max_log_line;
        return limit > 0 ? limit : 500;
    }

}

namespace Crown::Ui {

    LogWindow::LogWindow(QWidget *parent) : QWidget(parent, Qt::Window) {
        setWindowTitle(tr("Log"));
        resize(860, 560);

        m_text = new QPlainTextEdit(this);
        m_text->setReadOnly(true);
        m_text->setLineWrapMode(QPlainTextEdit::NoWrap);
        m_text->setMaximumBlockCount(crownLogLineLimit());
        QFont font;
        font.setFamilies(LogFontFamilies(Configs::dataManager->settingsRepo->log_font_family));
        font.setStyleHint(QFont::Monospace);
        font.setFixedPitch(true);
        if (const int pt = Configs::dataManager->settingsRepo->log_font_size; pt > 0) font.setPointSize(pt);
        m_text->setFont(font);

        auto *copy = new QPushButton(tr("Copy"), this);
        connect(copy, &QPushButton::clicked, this, [this] {
            QString selected = m_text->textCursor().selectedText();
            // A selection comes with U+2029 between paragraphs.
            QGuiApplication::clipboard()->setText(selected.isEmpty() ? m_text->toPlainText()
                                                                     : selected.replace(QChar::ParagraphSeparator, u'\n'));
        });
        auto *clear = new QPushButton(tr("Clear"), this);
        // Only the view, as «Clear» in the classic interface: the buffer and the log file keep the lines.
        connect(clear, &QPushButton::clicked, m_text, &QPlainTextEdit::clear);

        auto *buttons = new QHBoxLayout;
        buttons->addStretch(1);
        buttons->addWidget(copy);
        buttons->addWidget(clear);
        auto *layout = new QVBoxLayout(this);
        layout->addWidget(m_text, 1);
        layout->addLayout(buttons);

        const auto tail = Logging::BufferedTail(crownLogLineLimit());
        QStringList lines;
        for (const auto &line : tail.lines) lines << line.text;
        appendLines(lines);
        m_seq = tail.newestSeq;

        m_timer = new QTimer(this);
        m_timer->setInterval(crownLogPollMs);
        connect(m_timer, &QTimer::timeout, this, &LogWindow::pull);
    }

    void LogWindow::showEvent(QShowEvent *event) {
        QWidget::showEvent(event);
        pull();
        m_timer->start();
    }

    void LogWindow::hideEvent(QHideEvent *event) {
        QWidget::hideEvent(event);
        m_timer->stop();
    }

    void LogWindow::pull() {
        for (;;) {
            const auto slice = Logging::BufferedLinesAfter(m_seq, crownLogBatch);
            if (slice.lines.isEmpty()) return;
            QStringList lines;
            for (const auto &line : slice.lines) lines << line.text;
            m_seq = slice.lines.last().seq;
            appendLines(lines);
            if (!slice.more) return;
        }
    }

    void LogWindow::appendLines(const QStringList &lines) {
        if (lines.isEmpty()) return;
        auto *bar = m_text->verticalScrollBar();
        // Follows new lines only while scrolled to the bottom, so reading older ones is not interrupted.
        const bool follow = bar->value() >= bar->maximum();
        const int keep = bar->value();
        m_text->appendPlainText(lines.join(u'\n'));
        if (follow) bar->setValue(bar->maximum());
        else bar->setValue(keep);
    }

}
