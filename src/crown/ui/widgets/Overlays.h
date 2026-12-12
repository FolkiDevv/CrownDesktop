#pragma once

#include <functional>

#include <QPointer>
#include <QWidget>

#include "src/crown/ui/widgets/Buttons.h"

class QHBoxLayout;
class QLabel;
class QTimer;
class QVBoxLayout;

namespace Crown::Ui {

    // A Material 3 dialog inside the window: the window dims and a card with a title, text and buttons sits in the
    // middle. Every confirmation of the simple interface uses it, never QMessageBox. One per window: opening a dialog
    // closes the one already open. It deletes itself when closed.
    class InWindowDialog : public QWidget {
        Q_OBJECT

    public:
        // Any widget of the target window.
        explicit InWindowDialog(QWidget *inWindow);

        void setTitle(const QString &title);
        void addParagraph(const QString &text);
        // For content beyond paragraphs; it goes above the buttons.
        QVBoxLayout *contentLayout() const { return m_content; }

        // Buttons line up on the right in the order added. Clicking one closes the dialog, then runs `action`.
        TextButton *addButton(const QString &text, const std::function<void()> &action = {},
                              TextButton::Style style = TextButton::Style::Text);
        // A button that closes the dialog only when `accept` returns true; otherwise the dialog stays with what was
        // entered (a field that did not pass its check).
        TextButton *addCheckedButton(const QString &text, const std::function<bool()> &accept,
                                     TextButton::Style style = TextButton::Style::Filled);
        // The card is at most 480 px wide; a dialog with a list (the mockup's .dlg.wide) takes more.
        void setMaxWidth(int width) { m_maxWidth = width; }
        // What Esc and a click on the dimmed area do besides closing; nothing more by default.
        void setDismissAction(const std::function<void()> &action) { m_onDismiss = action; }
        // What closing it because another dialog opened does instead; the dismiss action when unset.
        void setReplacedAction(const std::function<void()> &action) { m_onReplaced = action; }
        // For a confirmation that may open by itself: for `ms` after open() neither its buttons nor the dimmed area take a
        // click, so a click aimed at what was under it answers nothing. The dialog holds the focus meanwhile (Esc closes
        // it), then its first button takes it.
        void setArmDelay(int ms) { m_armMs = ms; }

        // Shows the dialog and focuses `focus`, or its first button. Closes the dialogs already open on the window; one
        // made but not opened yet is left alone.
        void open(QWidget *focus = nullptr);
        void dismiss();

    signals:
        void closed();

    protected:
        void paintEvent(QPaintEvent *event) override;
        void mousePressEvent(QMouseEvent *event) override;
        void keyPressEvent(QKeyEvent *event) override;
        bool eventFilter(QObject *watched, QEvent *event) override;
        bool focusNextPrevChild(bool next) override;

    private:
        void finish(const std::function<void()> &then);
        void place();

        QWidget *m_host;
        QWidget *m_card;
        QLabel *m_title;
        QVBoxLayout *m_content;
        QHBoxLayout *m_actions;
        QList<TextButton *> m_buttons;
        std::function<void()> m_onDismiss;
        std::function<void()> m_onReplaced;
        int m_armMs = 0;
        int m_maxWidth = 480;
        bool m_armed = false;
        bool m_finished = false;
        // Focus goes back here when the dialog closes.
        QPointer<QWidget> m_returnFocus;
    };

    // A snackbar at the bottom of the window: a short message, an optional action («Вернуть»). It hides itself after a
    // few seconds; a new one replaces the one shown.
    class Snackbar : public QWidget {
        Q_OBJECT

    public:
        static Snackbar *Show(QWidget *inWindow, const QString &text, const QString &actionText = {},
                              const std::function<void()> &action = {});

    protected:
        void paintEvent(QPaintEvent *event) override;
        bool eventFilter(QObject *watched, QEvent *event) override;

    private:
        Snackbar(QWidget *host, const QString &text, const QString &actionText, const std::function<void()> &action);
        void place();

        QWidget *m_host;
        QTimer *m_timer;
        bool m_acted = false;
    };

    // A named place in a screen that a later task fills (see src/crown/README.md). Hidden while empty.
    class ContentSlot : public QWidget {
        Q_OBJECT

    public:
        explicit ContentSlot(QWidget *parent = nullptr);

        // Replaces the content; nullptr empties the slot. Takes ownership.
        void setContent(QWidget *content);
        QWidget *content() const { return m_content.data(); }

    private:
        // A QPointer: content that deletes itself leaves the slot empty, not dangling.
        QPointer<QWidget> m_content;
    };

}
