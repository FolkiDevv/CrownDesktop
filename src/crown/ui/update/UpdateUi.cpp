#include "src/crown/ui/update/UpdateUi.h"

#include <QCoreApplication>
#include <QDesktopServices>
#include <QDir>
#include <QEvent>
#include <QFileInfo>
#include <QLabel>
#include <QMessageBox>
#include <QPointer>
#include <QPushButton>
#include <QScrollArea>
#include <QUrl>
#include <QVBoxLayout>

#include "include/global/Utils.hpp"
#include "include/ui/app/dialog_update.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/update/Updater.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/Pressable.h"
#include "src/crown/ui/widgets/SettingsRow.h"

namespace {

    using Crown::Update::Offer;
    using Crown::Update::Updater;

    // CrownSettings: the version «Later» was chosen for; the background check does not offer it again.
    constexpr auto kCrownUpdateDismissedKey = "update_dismissed_version";

    // The simple window, when the simple interface is the active one and on screen.
    QWidget *crownUpdateVisibleSimple() {
        auto *window = Crown::Ui::Window();
        if (window == nullptr || !Crown::Ui::SimpleActive() || !window->isVisible() || window->isMinimized()) return nullptr;
        return window;
    }

    QWidget *crownUpdateClassicParent() {
        return GetMessageBoxParent();
    }

    QString crownUpdateTitle(const Offer &offer) {
        return offer.preview ? QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown %1 is available (preview)").arg(offer.version)
                             : QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown %1 is available").arg(offer.version);
    }

    // The release's changes, Markdown, in a scroll area of their own: a preview lists everything since the last stable
    // release.
    QWidget *crownUpdateNotesView(const QString &notes, QWidget *parent) {
        auto *scroll = new QScrollArea(parent);
        scroll->setFrameShape(QFrame::NoFrame);
        scroll->setWidgetResizable(true);
        scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        scroll->setMaximumHeight(260);
        scroll->viewport()->setAutoFillBackground(false);
        auto *label = Crown::Ui::MakeText(notes, Crown::Ui::TextRole::DialogBody);
        label->setTextFormat(Qt::MarkdownText);
        label->setWordWrap(true);
        label->setOpenExternalLinks(false);
        label->setTextInteractionFlags(Qt::TextSelectableByMouse);
        label->setAlignment(Qt::AlignTop | Qt::AlignLeft);
        label->setAutoFillBackground(false);
        scroll->setWidget(label);
        return scroll;
    }

    // The background check's offer, waiting for the simple window to be on screen.
    struct CrownUpdatePrompt {
        bool pending = false;
    };

    CrownUpdatePrompt &crownUpdatePrompt() {
        static CrownUpdatePrompt prompt;
        return prompt;
    }

    void crownUpdateOfferIfDue();

    // An offer the background check opens by itself waits before it takes clicks, as other dialogs that open by themselves.
    constexpr int kCrownUpdateArmMs = 800;

    void crownUpdateShowOffer(QWidget *inWindow, const Offer &offer, bool background) {
        auto *dialog = new Crown::Ui::InWindowDialog(inWindow);
        dialog->setTitle(crownUpdateTitle(offer));
        if (offer.preview) dialog->addParagraph(QCoreApplication::translate("Crown::Ui::UpdateUi", "A preview version can have bugs."));
        if (!offer.notes.trimmed().isEmpty()) dialog->contentLayout()->addWidget(crownUpdateNotesView(offer.notes, dialog));
#ifdef Q_OS_WIN
        dialog->addParagraph(QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown closes, installs the update and starts again. Windows asks for administrator rights."));
#else
        dialog->addParagraph(Updater::InstallsItself()
                                 ? QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown downloads the update, checks it, replaces its files and starts again.")
                                 : QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown downloads the archive and checks it. Then replace Crown with its contents yourself."));
#endif
        const QString version = offer.version;
        dialog->addButton(QCoreApplication::translate("Crown::Ui::UpdateUi", "Later"), [version] {
            Crown::CrownSettings::instance()->setValue(QString::fromLatin1(kCrownUpdateDismissedKey), version);
        });
        dialog->setDismissAction([version] {
            Crown::CrownSettings::instance()->setValue(QString::fromLatin1(kCrownUpdateDismissedKey), version);
        });
        // Another dialog took its place: the user did not answer, the offer comes back after that one.
        dialog->setReplacedAction([] {
            crownUpdatePrompt().pending = true;
            QMetaObject::invokeMethod(Updater::instance(), [] { crownUpdateOfferIfDue(); }, Qt::QueuedConnection);
        });
        if (background) dialog->setArmDelay(kCrownUpdateArmMs);
        dialog->addButton(Updater::InstallsItself() ? QCoreApplication::translate("Crown::Ui::UpdateUi", "Update") : QCoreApplication::translate("Crown::Ui::UpdateUi", "Download"),
                          [] {
                              // Answered: an offer this one replaced is not shown again.
                              crownUpdatePrompt().pending = false;
                              Updater::instance()->install();
                          },
                          Crown::Ui::TextButton::Style::Filled);
        dialog->open();
    }

    void crownUpdateRecovery(QWidget *parent, const QString &title, const QString &error,
                             const std::function<void()> &retry, const QString &page = {}) {
        const auto browser = [page] {
            // The updater validates the page against the exact repository and version.
            QDesktopServices::openUrl(QUrl(page.isEmpty() ? QStringLiteral("https://github.com/FolkiDevv/CrownDesktop/releases") : page));
        };
        const auto download = QCoreApplication::translate("Crown::Ui::UpdateUi", "Download in browser");
        const auto again = QCoreApplication::translate("Crown::Ui::UpdateUi", "Retry");
        if (Crown::Ui::SimpleActive() && parent) {
            auto *dialog = new Crown::Ui::InWindowDialog(parent);
            dialog->setTitle(title);
            dialog->addParagraph(error);
            dialog->addButton(QCoreApplication::translate("Crown::Ui::UpdateUi", "Cancel"));
            dialog->addButton(download, browser);
            dialog->addButton(again, retry, Crown::Ui::TextButton::Style::Filled);
            dialog->open();
            return;
        }
        auto *box = new QMessageBox(QMessageBox::Warning, title, {}, QMessageBox::Cancel, parent);
        box->setAttribute(Qt::WA_DeleteOnClose);
        box->setTextFormat(Qt::PlainText);
        box->setText(error);
        QObject::connect(box->addButton(download, QMessageBox::ActionRole), &QPushButton::clicked, box, browser);
        QObject::connect(box->addButton(again, QMessageBox::AcceptRole), &QPushButton::clicked, box, retry);
        box->open();
    }

    void crownUpdateOfferIfDue() {
        auto &prompt = crownUpdatePrompt();
        const auto &offer = Updater::instance()->offer();
        if (!prompt.pending || !offer || Updater::instance()->state() != Updater::State::Idle) return;
        // Dismissed meanwhile: in the offer a manual check opened while this one waited.
        if (offer->version == Crown::CrownSettings::instance()->stringValue(QString::fromLatin1(kCrownUpdateDismissedKey), {})) {
            prompt.pending = false;
            return;
        }
        auto *window = crownUpdateVisibleSimple();
        if (window == nullptr) return;
        // Opening would dismiss the dialog the user has open: the offer waits for it to close.
        for (auto *open : window->findChildren<Crown::Ui::InWindowDialog *>(QString(), Qt::FindDirectChildrenOnly)) {
            if (!open->isVisible()) continue;
            QObject::connect(open, &Crown::Ui::InWindowDialog::closed, open, [] {
                QMetaObject::invokeMethod(Updater::instance(), [] { crownUpdateOfferIfDue(); }, Qt::QueuedConnection);
            }, Qt::SingleShotConnection);
            return;
        }
        prompt.pending = false;
        crownUpdateShowOffer(window, *offer, true);
    }

    class CrownUpdateShowWatcher : public QObject {
    public:
        using QObject::QObject;

    protected:
        bool eventFilter(QObject *watched, QEvent *event) override {
            if (event->type() == QEvent::Show || event->type() == QEvent::WindowStateChange) {
                QMetaObject::invokeMethod(this, [] { crownUpdateOfferIfDue(); }, Qt::QueuedConnection);
            }
            return QObject::eventFilter(watched, event);
        }
    };

}

namespace Crown::Ui::UpdateUi {

    void Install() {
        auto *updater = Updater::instance();
        QObject::connect(updater, &Updater::checked, updater, [](bool manual, bool ok, const QString &) {
            const auto &offer = Updater::instance()->offer();
            if (manual || !ok || !offer) return;
            const auto dismissed = CrownSettings::instance()->stringValue(QString::fromLatin1(kCrownUpdateDismissedKey), {});
            if (offer->version == dismissed) return;
            crownUpdatePrompt().pending = true;
            crownUpdateOfferIfDue();
        });
        QObject::connect(updater, &Updater::installFailed, updater, [](const QString &error) {
            auto *u = Updater::instance();
            const auto page = u->offer() ? u->offer()->pageUrl : QString();
            if (SimpleActive()) ShowActive(nullptr);
            QWidget *parent = SimpleActive() ? static_cast<QWidget *>(Window()) : crownUpdateClassicParent();
            crownUpdateRecovery(parent, QCoreApplication::translate("Crown::Ui::UpdateUi", "The update was not installed"), error,
                                [u, page] {
                                    if (u->offer() && u->offer()->pageUrl == page) u->install();
                                }, page);
        });
        QObject::connect(updater, &Updater::saved, updater, [](const QString &path) {
            const QString folder = QFileInfo(path).absolutePath();
#ifdef Q_OS_MACOS
            const QString how = QCoreApplication::translate("Crown::Ui::UpdateUi", "Quit Crown, unpack the archive and move Crown.app to Applications in place of the old one.");
#else
            const QString how = QCoreApplication::translate("Crown::Ui::UpdateUi", "Quit Crown, unpack the archive and replace the files of the Crown folder with the ones from it.");
#endif
            const QString text = QCoreApplication::translate("Crown::Ui::UpdateUi", "The archive matches the release's checksum and is saved as %1.").arg(QDir::toNativeSeparators(path)) +
                                 QStringLiteral("\n\n") + how;
            if (auto *window = Crown::Ui::Window(); window != nullptr && Crown::Ui::SimpleActive()) {
                Crown::Ui::ShowActive(nullptr);
                auto *dialog = new InWindowDialog(window);
                dialog->setTitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "The update is downloaded"));
                dialog->addParagraph(text);
                dialog->addButton(QCoreApplication::translate("Crown::Ui::UpdateUi", "OK"));
                dialog->addButton(QCoreApplication::translate("Crown::Ui::UpdateUi", "Open folder"), [folder] { QDesktopServices::openUrl(QUrl::fromLocalFile(folder)); },
                                  TextButton::Style::Filled);
                dialog->open();
            } else {
                MessageBoxInfo(QCoreApplication::translate("Crown::Ui::UpdateUi", "The update is downloaded"), text);
                QDesktopServices::openUrl(QUrl::fromLocalFile(folder));
            }
        });
        if (auto *window = Crown::Ui::Window()) window->installEventFilter(new CrownUpdateShowWatcher(window));
        updater->start();
    }

    void BindRow(SettingsRow *row) {
        auto *updater = Updater::instance();
        const QString version = Updater::CurrentVersion();
        const auto refresh = [row, version] {
            auto *u = Updater::instance();
            switch (u->state()) {
            case Updater::State::Checking:
                row->setSubtitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "Checking for updates…"));
                return;
            case Updater::State::Downloading:
                row->setSubtitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "Downloading Crown %1…").arg(u->offer() ? u->offer()->version : QString()));
                return;
            case Updater::State::Installing:
                row->setSubtitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "Installing Crown %1…").arg(u->offer() ? u->offer()->version : QString()));
                return;
            case Updater::State::Idle:
                break;
            }
            if (version.isEmpty()) {
                row->setSubtitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "Development build"));
            } else if (u->offer()) {
                row->setSubtitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "Version %1 · Crown %2 is available").arg(version, u->offer()->version));
            } else {
                row->setSubtitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "Version %1").arg(version));
            }
        };
        refresh();
        QObject::connect(updater, &Updater::stateChanged, row, refresh);
        QObject::connect(updater, &Updater::checked, row, refresh);

        // The answer to this row's own check: the last click asked for it.
        auto *asked = new QObject(row);
        asked->setProperty("crownAsked", false);
        QObject::connect(updater, &Updater::checked, row, [row, asked](bool manual, bool ok, const QString &error) {
            if (!manual || !asked->property("crownAsked").toBool()) return;
            asked->setProperty("crownAsked", false);
            if (!ok) {
                crownUpdateRecovery(row, QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown update"),
                                    QCoreApplication::translate("Crown::Ui::UpdateUi", "Could not check for updates: %1").arg(error),
                                    [guard = QPointer<SettingsRow>(row)] { if (guard) emit guard->clicked(); });
            } else if (const auto &offer = Updater::instance()->offer()) {
                crownUpdateShowOffer(row, *offer, false);
            } else {
                Snackbar::Show(row, QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown is up to date"));
            }
        });
        row->setClickable(true);
        QObject::connect(row, &SettingsRow::clicked, row, [row, asked] {
            auto *u = Updater::instance();
            if (!Updater::Supported()) {
                Snackbar::Show(row, QCoreApplication::translate("Crown::Ui::UpdateUi", "This build does not check for updates"));
                return;
            }
            if (u->state() == Updater::State::Downloading || u->state() == Updater::State::Installing) return;
            asked->setProperty("crownAsked", true);
            Snackbar::Show(row, QCoreApplication::translate("Crown::Ui::UpdateUi", "Checking for updates…"));
            u->check(true);
        });
    }

    void CheckFromClassic(QWidget *parent) {
        auto *updater = Updater::instance();
        if (!Updater::Supported()) {
            MessageBoxInfo(QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown update"), QCoreApplication::translate("Crown::Ui::UpdateUi", "This build does not check for updates"));
            return;
        }
        const auto state = updater->state();
        if (state == Updater::State::Downloading || state == Updater::State::Installing) {
            const QString version = updater->offer() ? updater->offer()->version : QString();
            MessageBoxInfo(QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown update"),
                           state == Updater::State::Downloading
                               ? QCoreApplication::translate("Crown::Ui::UpdateUi", "Downloading Crown %1…").arg(version)
                               : QCoreApplication::translate("Crown::Ui::UpdateUi", "Installing Crown %1…").arg(version));
            return;
        }
        // One answer, to the check running: another click while it runs adds nothing.
        static QPointer<QObject> waiting;
        if (waiting) return;
        auto *once = new QObject(parent);
        waiting = once;
        QObject::connect(updater, &Updater::checked, once, [once, parent](bool manual, bool ok, const QString &error) {
            if (!manual) return;
            once->deleteLater();
            waiting = nullptr;
            if (!ok) {
                crownUpdateRecovery(parent, QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown update"),
                                    QCoreApplication::translate("Crown::Ui::UpdateUi", "Could not check for updates: %1").arg(error),
                                    [guard = QPointer<QWidget>(parent)] { CheckFromClassic(guard); });
                return;
            }
            const auto &offer = Updater::instance()->offer();
            if (!offer) {
                MessageBoxInfo(QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown update"), QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown is up to date"));
                return;
            }
            auto *dialog = new DialogUpdate(offer->version, offer->preview, offer->notes, QUrl(offer->pageUrl), true, {},
                                            parent != nullptr ? parent : crownUpdateClassicParent());
            dialog->setAttribute(Qt::WA_DeleteOnClose);
            QObject::connect(dialog, &DialogUpdate::updateRequested, dialog, [] {
                crownUpdatePrompt().pending = false;
                Updater::instance()->install();
            });
            dialog->open();
        });
        updater->check(true);
    }

}
