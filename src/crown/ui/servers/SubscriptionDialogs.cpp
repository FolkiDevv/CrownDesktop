#include "src/crown/ui/servers/SubscriptionDialogs.h"
#include "include/ui/utils/SensitiveClipboard.h"

#include <algorithm>

#include <QCoreApplication>
#include <QDateTime>
#include <QGridLayout>
#include <QGuiApplication>
#include <QHBoxLayout>
#include <QImage>
#include <QLabel>
#include <QPixmap>
#include <QPointer>
#include <QVBoxLayout>

#include "3rdparty/qrcodegen.hpp"
#include "include/configs/sub/GroupUpdater.hpp"
#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/entities/Group.h"
#include "src/crown/managed/ManagedProfiles.h"
#include "src/crown/modes/TrafficModes.h"
#include "src/crown/servers/ServerCatalog.h"
#include "src/crown/servers/ServerChoice.h"
#include "src/crown/subscriptions/SubscriptionTexts.h"
#include "src/crown/ui/onboarding/OnboardingPage.h"
#include "src/crown/ui/widgets/Card.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/Pressable.h"

namespace {

    // The link as a QR code: black on white with a quiet zone, whatever the theme, so any camera reads it.
    QPixmap crownSubDialogQr(const QString &text, int side) {
        try {
            const auto qr = qrcodegen::QrCode::encodeText(text.toUtf8().constData(), qrcodegen::QrCode::Ecc::MEDIUM);
            constexpr int quiet = 4;
            const int modules = qr.getSize() + 2 * quiet;
            QImage image(modules, modules, QImage::Format_RGB32);
            image.fill(Qt::white);
            for (int y = 0; y < qr.getSize(); ++y) {
                for (int x = 0; x < qr.getSize(); ++x) {
                    if (qr.getModule(x, y)) image.setPixel(x + quiet, y + quiet, qRgb(0, 0, 0));
                }
            }
            // Whole pixels per module: a blurred edge is harder to read.
            const int scale = std::max(1, side / modules);
            return QPixmap::fromImage(image.scaled(modules * scale, modules * scale, Qt::IgnoreAspectRatio, Qt::FastTransformation));
        } catch (const std::exception &) {
            // Too long for a QR code: the link can still be copied.
            return {};
        }
    }

    // A row of the summary's «Мы включили:» list: a check and the text.
    QWidget *crownSubDialogCheckRow(const QString &text) {
        auto *row = new QWidget;
        auto *layout = new QHBoxLayout(row);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(10);
        layout->addWidget(new Crown::Ui::LineIcon(QStringLiteral("check"), 18, row), 0, Qt::AlignTop);
        layout->addWidget(Crown::Ui::MakeText(text, Crown::Ui::TextRole::DialogBody, row), 1);
        return row;
    }

}

namespace Crown::Ui::SubscriptionDialogs {

    bool OnlySubscription(int exceptGroupId) {
        const auto &groups = Configs::dataManager->groupsRepo;
        for (const int gid : groups->GetGroupsTabOrder()) {
            if (gid == exceptGroupId || Managed::IsServiceGroup(gid)) continue;
            const auto group = groups->GetGroup(gid);
            if (group != nullptr && !group->archive && !group->url.trimmed().isEmpty()) return false;
        }
        return true;
    }

    void Share(QWidget *inWindow, int groupId) {
        const auto group = Configs::dataManager->groupsRepo->GetGroup(groupId);
        if (group == nullptr || group->url.trimmed().isEmpty()) return;
        const QString link = group->url.trimmed();
        auto *dialog = new InWindowDialog(inWindow);
        dialog->setTitle(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Share the subscription"));
        dialog->addParagraph(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs",
                                                         "The link is personal: whoever has it uses your subscription and its traffic. "
                                                         "Share it only with your own devices."));
        const QPixmap qr = crownSubDialogQr(link, 220);
        if (!qr.isNull()) {
            auto *image = new QLabel;
            image->setPixmap(qr);
            image->setAlignment(Qt::AlignCenter);
            image->setAccessibleName(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "QR code of the subscription link"));
            dialog->contentLayout()->addWidget(image);
        }
        dialog->addButton(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Close"));
        QPointer<QWidget> window(inWindow->window());
        dialog->addButton(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Copy the link"), [window, link] {
            SensitiveClipboard::Copy(link);
            if (window) Snackbar::Show(window, QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "The link is copied"));
        }, TextButton::Style::Filled);
        dialog->open();
    }

    InWindowDialog *Summary(QWidget *inWindow, int groupId) {
        const auto group = Configs::dataManager->groupsRepo->GetGroup(groupId);
        if (group == nullptr) return nullptr;
        const auto &info = group->sub_info;

        int servers = 0;
        int countries = 0;
        for (const auto &section : Servers::ServerCatalog::Load().sections.subscriptions) {
            if (section.group.id != groupId) continue;
            servers = section.serverCount() + section.whitelistCount;
            countries = section.countryCount();
        }

        auto *dialog = new InWindowDialog(inWindow);
        dialog->setTitle(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Subscription added"));

        auto *facts = new QWidget;
        auto *grid = new QGridLayout(facts);
        grid->setContentsMargins(0, 0, 0, 0);
        grid->setHorizontalSpacing(16);
        grid->setVerticalSpacing(6);
        grid->setColumnStretch(1, 1);
        const auto addFact = [grid, facts](const QString &key, const QString &value) {
            if (value.isEmpty()) return;
            const int row = grid->rowCount();
            grid->addWidget(MakeText(key, TextRole::Sub, facts), row, 0, Qt::AlignTop);
            grid->addWidget(MakeText(value, TextRole::DialogBody, facts), row, 1);
        };
        addFact(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Subscription"), group->name);
        QString counts = QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "%n server(s)", nullptr, servers);
        if (countries > 0) counts += QLatin1Char(' ') + QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "in %n country(ies)", nullptr, countries);
        addFact(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Servers"), counts);
        addFact(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Traffic"), Subscriptions::Texts::TrafficShort(info));
        addFact(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Term"),
                Subscriptions::Texts::Term(info, QDateTime::currentSecsSinceEpoch()));
        dialog->contentLayout()->addWidget(facts);

        QList<QWidget *> enabled;
        if (Servers::ServerChoice::instance()->current().kind == Servers::Choice::Kind::Auto) {
            enabled << crownSubDialogCheckRow(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "«Auto»: the best server is chosen by itself"));
        }
        // Off when the user switched automatic updates off: then nothing is promised.
        if (const auto plan = Subscription::ResolveAutoUpdate(*group); plan.interval > 0) {
            enabled << crownSubDialogCheckRow(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Subscription updates: %1")
                                                  .arg(Subscriptions::Texts::UpdateEvery(plan.interval)));
        }
        // The mockup's «Режим трафика «Авто»» comes with #33; until then a clean profile runs «Умный».
        if (TrafficModes::instance()->current() == TrafficModes::Mode::Smart) {
            enabled << crownSubDialogCheckRow(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Standard mode: Russian sites go directly"));
        }
        if (!enabled.isEmpty()) {
            dialog->contentLayout()->addSpacing(4);
            auto *heading = MakeText(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "We turned on:"), TextRole::Title);
            dialog->contentLayout()->addWidget(heading);
            for (auto *row : enabled) dialog->contentLayout()->addWidget(row);
        }
        // A new installation (#166): «Далее» into «Как подключаться?»; closed another way, the onboarding follows all the same.
        if (OnboardingPage::MethodPending()) {
            dialog->addButton(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Next"), [] { OnboardingPage::AfterSummary(); },
                              TextButton::Style::Filled);
            dialog->setDismissAction([] { OnboardingPage::AfterSummary(); });
        } else {
            dialog->addButton(QCoreApplication::translate("Crown::Ui::SubscriptionDialogs", "Done"), {}, TextButton::Style::Filled);
        }
        return dialog;
    }

}
