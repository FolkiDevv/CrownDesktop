#include "src/crown/ui/update/UpdateUi.h"

#include <QCoreApplication>
#include <QDesktopServices>
#include <QDir>
#include <QEvent>
#include <QFileInfo>
#include <QLabel>
#include <QMessageBox>
#include <QProgressBar>
#include <QPushButton>
#include <QScrollArea>
#include <QUrl>
#include <QVBoxLayout>

#include "include/global/Utils.hpp"
#include "include/ui/app/dialog_update.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/theme/SimpleTheme.h"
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

    QString crownUpdateAction() {
        if (Updater::instance()->ready()) {
            return Updater::InstallsItself() ? QCoreApplication::translate("Crown::Ui::UpdateUi", "Install")
                                            : QCoreApplication::translate("Crown::Ui::UpdateUi", "Save archive");
        }
        return Updater::InstallsItself() ? QCoreApplication::translate("Crown::Ui::UpdateUi", "Update")
                                        : QCoreApplication::translate("Crown::Ui::UpdateUi", "Download");
    }

    void crownActOnOffer(const QString &version, const QString &hash) {
        auto *updater = Updater::instance();
        const auto &current = updater->offer();
        if (!current || version != current->version || hash != current->sha256) {
            updater->check(true);
            return;
        }
        crownUpdatePrompt().pending = false;
        updater->install();
    }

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
        auto *action = dialog->addButton(crownUpdateAction(), [version, hash = offer.sha256] {
            crownActOnOffer(version, hash);
        }, Crown::Ui::TextButton::Style::Filled);
        QObject::connect(Updater::instance(), &Updater::stateChanged, action, [action] { action->setText(crownUpdateAction()); });
        dialog->open();
    }

    void crownUpdateRecovery(const QString &title, const QString &error,
                             const std::function<void()> &retry, const QString &page = {}) {
        const auto browser = [page] {
            // The updater validates the page against the exact repository and version.
            QDesktopServices::openUrl(QUrl(page.isEmpty() ? QStringLiteral("https://github.com/FolkiDevv/CrownDesktop/releases") : page));
        };
        const auto download = QCoreApplication::translate("Crown::Ui::UpdateUi", "Download in browser");
        const auto again = QCoreApplication::translate("Crown::Ui::UpdateUi", "Retry");
        if (auto *window = Crown::Ui::Window(); window && Crown::Ui::SimpleActive()) {
            Crown::Ui::ShowActive(nullptr);
            auto *dialog = new Crown::Ui::InWindowDialog(window);
            dialog->setTitle(title);
            dialog->addParagraph(error);
            dialog->addButton(QCoreApplication::translate("Crown::Ui::UpdateUi", "Cancel"));
            dialog->addButton(download, browser);
            dialog->addButton(again, retry, Crown::Ui::TextButton::Style::Filled);
            dialog->open();
            return;
        }
        auto *box = new QMessageBox(QMessageBox::Warning, title, {}, QMessageBox::Cancel, crownUpdateClassicParent());
        box->setAttribute(Qt::WA_DeleteOnClose);
        box->setTextFormat(Qt::PlainText);
        box->setText(error);
        QObject::connect(box->addButton(download, QMessageBox::ActionRole), &QPushButton::clicked, box, browser);
        QObject::connect(box->addButton(again, QMessageBox::AcceptRole), &QPushButton::clicked, box, retry);
        box->open();
    }

    // A check can outlive the settings row or the interface that started it.
    // Present each answer once, in whichever interface is active now.
    void crownManualResult(bool ok, const QString &error) {
        const auto title = QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown update");
        if (!ok) {
            crownUpdateRecovery(title, QCoreApplication::translate("Crown::Ui::UpdateUi", "Could not check for updates: %1").arg(error),
                                [] { Updater::instance()->check(true); });
            return;
        }
        const auto &offer = Updater::instance()->offer();
        const auto current = QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown is up to date");
        if (auto *window = Crown::Ui::Window(); window && Crown::Ui::SimpleActive()) {
            if (offer) crownUpdateShowOffer(window, *offer, false);
            else Crown::Ui::Snackbar::Show(window, current);
            return;
        }
        if (!offer) {
            MessageBoxInfo(title, current);
            return;
        }
        auto *dialog = new DialogUpdate(offer->version, offer->preview, offer->notes, QUrl(offer->pageUrl), true, {},
                                        crownUpdateClassicParent());
        dialog->setAttribute(Qt::WA_DeleteOnClose);
        dialog->setUpdateText(crownUpdateAction());
        QObject::connect(Updater::instance(), &Updater::stateChanged, dialog, [dialog] { dialog->setUpdateText(crownUpdateAction()); });
        QObject::connect(dialog, &DialogUpdate::updateRequested, dialog, [version = offer->version, hash = offer->sha256] {
            crownActOnOffer(version, hash);
        });
        dialog->open();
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
        QObject::connect(updater, &Updater::checked, updater, [](bool manual, bool ok, const QString &error) {
            if (manual) return crownManualResult(ok, error);
            const auto &offer = Updater::instance()->offer();
            if (!ok || !offer) return;
            const auto dismissed = CrownSettings::instance()->stringValue(QString::fromLatin1(kCrownUpdateDismissedKey), {});
            if (offer->version == dismissed) return;
            crownUpdatePrompt().pending = true;
            crownUpdateOfferIfDue();
        });
        // If the window returned during prefetch, its Show event found
        // the updater busy. Retry after the completion handler has unwound.
        QObject::connect(updater, &Updater::stateChanged, updater, [] {
            if (Updater::instance()->state() == Updater::State::Idle) crownUpdateOfferIfDue();
        }, Qt::QueuedConnection);
        QObject::connect(updater, &Updater::installFailed, updater, [](const QString &error) {
            auto *u = Updater::instance();
            const auto page = u->offer() ? u->offer()->pageUrl : QString();
            crownUpdateRecovery(QCoreApplication::translate("Crown::Ui::UpdateUi", "The update was not installed"), error,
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
        auto *bar = new QProgressBar(row);
        bar->setTextVisible(false);
        bar->setFixedHeight(5);
        bar->setAccessibleName(row->accessibleName());
        row->addBelow(bar);
        const auto styleBar = [bar] {
            bar->setStyleSheet(QStringLiteral(
                "QProgressBar { border: none; border-radius: 2px; background: %1; }"
                "QProgressBar::chunk { border-radius: 2px; background: %2; }")
                .arg(Colors().outlineVariant.name(), Colors().primary.name()));
        };
        styleBar();
        QObject::connect(SimpleTheme::instance(), &SimpleTheme::changed, bar, styleBar);
        const auto showProgress = [row, bar, updater] {
            const auto percent = updater->downloadPercent();
            const bool known = percent && *percent >= 0;
            row->setValue(known ? QString::number(*percent) + QLatin1Char('%') : QString());
            bar->setRange(0, known ? 100 : 0);
            if (known) bar->setValue(*percent);
            bar->setVisible(percent.has_value());
        };
        showProgress();
        QObject::connect(updater, &Updater::downloadProgressChanged, bar, showProgress);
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
            } else if (u->ready() && u->offer()) {
                row->setSubtitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown %1 is ready · %2").arg(u->offer()->version, crownUpdateAction()));
            } else if (u->offer()) {
                row->setSubtitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "Version %1 · Crown %2 is available").arg(version, u->offer()->version));
            } else {
                row->setSubtitle(QCoreApplication::translate("Crown::Ui::UpdateUi", "Version %1").arg(version));
            }
        };
        refresh();
        QObject::connect(updater, &Updater::stateChanged, row, refresh);
        QObject::connect(updater, &Updater::checked, row, refresh);

        row->setClickable(true);
        QObject::connect(row, &SettingsRow::clicked, row, [row] {
            auto *u = Updater::instance();
            if (!Updater::Supported()) {
                Snackbar::Show(row, QCoreApplication::translate("Crown::Ui::UpdateUi", "This build does not check for updates"));
                return;
            }
            if (u->prefetching() || u->ready()) return crownManualResult(true, {});
            if (u->state() == Updater::State::Downloading || u->state() == Updater::State::Installing) return;
            Snackbar::Show(row, QCoreApplication::translate("Crown::Ui::UpdateUi", "Checking for updates…"));
            u->check(true);
        });
    }

    void CheckFromClassic(QWidget *) {
        auto *updater = Updater::instance();
        if (!Updater::Supported()) {
            MessageBoxInfo(QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown update"), QCoreApplication::translate("Crown::Ui::UpdateUi", "This build does not check for updates"));
            return;
        }
        if (updater->prefetching() || updater->ready()) return crownManualResult(true, {});
        const auto state = updater->state();
        if (state == Updater::State::Downloading || state == Updater::State::Installing) {
            const QString version = updater->offer() ? updater->offer()->version : QString();
            MessageBoxInfo(QCoreApplication::translate("Crown::Ui::UpdateUi", "Crown update"),
                           state == Updater::State::Downloading
                               ? QCoreApplication::translate("Crown::Ui::UpdateUi", "Downloading Crown %1…").arg(version)
                               : QCoreApplication::translate("Crown::Ui::UpdateUi", "Installing Crown %1…").arg(version));
            return;
        }
        updater->check(true);
    }

}
