#pragma once

#include <optional>

#include <QList>
#include <QObject>
#include <QPointer>
#include <QStringList>

#include "src/crown/import/ImportPlan.h"

class QWidget;

namespace Crown::Ui {

    class InWindowDialog;

    // The universal add of the simple interface (#37, FolkiDevv/Crown AddViewModel): the clipboard, a QR code on the
    // screen, a link typed in, a file chosen or dropped on the window, a crown:// link or a file opened from another
    // program. The format is told apart by Import::MakePlan; nothing is added without the user's action: the clipboard is
    // read on its own only in onboarding (no server at all, #174), and then only offered; what another program sends is
    // added only after «Добавить подписку?» / «Добавить серверы?».
    // One import at a time; later requests wait in a queue.
    class Importer : public QObject {
        Q_OBJECT

    public:
        enum class Origin {
            // A button of the simple interface, a file dropped on the window, a QR code scanned here.
            User,
            // «Вставить из буфера обмена» or the clipboard offer: an empty clipboard says so instead of "not a link".
            Clipboard,
            // A browser or another program: a crown:// link, a file opened with Crown. Confirmed before anything is added.
            External,
            // The tray's «Добавить из буфера обмена» (#45): the clipboard, read from outside the window, so a subscription
            // or servers are added only after «Добавить из буфера обмена?» in it.
            TrayClipboard,
        };

        // The importer of the simple window `inWindow` belongs to; made on first use, it then watches the window for
        // activation (the clipboard offer, while there is no server) and for dropped files.
        static Importer *Of(QWidget *inWindow);

        void pasteClipboard();
        // pasteClipboard() with the confirmation: the tray's «Добавить из буфера обмена».
        void pasteClipboardConfirmed();
        void scanScreen();
        void askLink();
        void chooseFiles();

        void importText(const QString &text, Origin origin);
        void importFiles(const QStringList &paths, Origin origin);

    protected:
        bool eventFilter(QObject *watched, QEvent *event) override;

    private:
        struct Request {
            QString text;
            Origin origin = Origin::User;
        };

        explicit Importer(QWidget *window);

        void enqueue(const Request &request);
        void next();
        void done();
        void apply(const Request &request, const Import::Plan &plan);
        void confirm(const Import::Plan &plan, Origin origin);
        void readClipboard(Origin origin);
        void perform(const Import::Plan &plan);
        void subscribe(const Import::Plan &plan);
        void addServers(const Import::Plan &plan);

        void scheduleClipboardCheck();
        void checkClipboard();
        void offer(const QString &text, const QString &digest, const Import::Plan &plan);

        bool dialogOpen() const;
        // Opens `dialog` once no other dialog is on the window: one never replaces another, so no answer is lost and no
        // click meant for one lands on the next.
        void present(InWindowDialog *dialog);
        void showPending();
        void showBusy(const QString &text);
        void closeBusy();
        void showMessage(const QString &title, const QStringList &paragraphs);
        void showNotRecognized();
        void notify(const QString &text);

        QWidget *m_window;
        QList<Request> m_queue;
        bool m_running = false;
        QPointer<InWindowDialog> m_busy;
        QList<QPointer<InWindowDialog>> m_pending;
        // A subscription is being added: its first download runs.
        bool m_subscribing = false;
        // The clipboard text checked last (Import::Text::Digest), kept in memory only: it is not checked again.
        QString m_seen;
        bool m_checkScheduled = false;
    };

    // ---- Hooks: each is a single call in Throne's code (listed in src/crown/README.md). ----

    // MW_handle_deeplink (mainwindow_setup.cpp): a crown:// or throne:// link from a browser or another program. While
    // the simple interface is active it opens the window and confirms the link itself, and nullopt comes back. Otherwise,
    // and for routing profiles, the throne:// form comes back for MainWindow::handle_deeplink_impl. A throne:// link
    // reaches it as before; a crown:// one only for the commands it confirms (addsub, route, remoteroute), since it adds
    // throne://add servers without a question. A link with a line break is dropped.
    std::optional<QString> RouteDeeplink(const QString &url);

    // MW_import_files (mainwindow_setup.cpp): files opened with Crown from another program. True when the simple
    // interface took them; they are then confirmed like a link.
    bool TakeLaunchFiles(const QStringList &paths);

}
