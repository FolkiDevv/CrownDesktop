#include "src/crown/ui/servers/ServersPage.h"
#include "include/ui/utils/SensitiveClipboard.h"

#include <algorithm>
#include <memory>

#include <QCoreApplication>
#include <QDateTime>
#include <QGuiApplication>
#include <QHBoxLayout>
#include <QLabel>
#include <QLocale>
#include <QPointer>
#include <QScrollBar>
#include <QTimer>
#include <QVBoxLayout>

#include "include/configs/sub/GroupUpdater.hpp"
#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/entities/Group.h"
#include "include/database/entities/Profile.h"
#include "include/engine/EngineEvents.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/engine/services/GroupService.h"
#include "include/engine/services/ProfileService.h"
#include "include/ui/group/dialog_edit_group.h"
#include "include/ui/profile/dialog_edit_profile.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/servers/Countries.h"
#include "src/crown/servers/CountryFromName.h"
#include "src/crown/servers/ServerChoice.h"
#include "src/crown/servers/WarmPings.h"
#include "src/crown/subscriptions/AnnounceLinks.h"
#include "src/crown/subscriptions/NoticeBoard.h"
#include "src/crown/subscriptions/NoticeTexts.h"
#include "src/crown/subscriptions/ProviderLinks.h"
#include "src/crown/subscriptions/SubscriptionTexts.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/home/SubscriptionNotice.h"
#include "src/crown/ui/servers/ProviderPages.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/servers/ServerRows.h"
#include "src/crown/ui/servers/SubscriptionDialogs.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/FlowLayout.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/PopupMenu.h"
#include "src/crown/ui/widgets/Pressable.h"
#include "src/crown/ui/widgets/TextField.h"

namespace {

    using Crown::Servers::Choice;
    using Crown::Ui::ServerRow;

    ServerRow::Ping crownServersPing(int latency, bool testing) {
        if (testing) return {ServerRow::Ping::Kind::Testing, 0};
        if (latency > 0) return {ServerRow::Ping::Kind::Ms, latency};
        if (latency == Crown::Servers::LatencyFreshness::kConnectOnly) return {ServerRow::Ping::Kind::ConnectOnly, 0};
        if (Configs::Profile::IsUnavailable(latency)) return {ServerRow::Ping::Kind::NoAnswer, 0};
        return {};
    }

    // «Обновлено …» of a subscription.
    QString crownServersUpdated(qint64 updatedAt) {
        if (updatedAt <= 0) return {};
        const qint64 ago = QDateTime::currentSecsSinceEpoch() - updatedAt;
        if (ago < 60) return QCoreApplication::translate("Crown::Ui::ServersPage", "Updated just now");
        if (ago < 3600) return QCoreApplication::translate("Crown::Ui::ServersPage", "Updated %n min ago", "", static_cast<int>(ago / 60));
        if (ago < 86400) return QCoreApplication::translate("Crown::Ui::ServersPage", "Updated %n h ago", "", static_cast<int>(ago / 3600));
        return QCoreApplication::translate("Crown::Ui::ServersPage", "Updated %1")
            .arg(QLocale().toString(QDateTime::fromSecsSinceEpoch(updatedAt).date(), QLocale::ShortFormat));
    }

    // What the subscription card shows from what the provider sends (#43).
    Crown::Ui::SubscriptionCard::Details crownServersCardDetails(int groupId) {
        Crown::Ui::SubscriptionCard::Details details;
        const auto group = Configs::dataManager->groupsRepo->GetGroup(groupId);
        if (group == nullptr) return details;
        namespace Texts = Crown::Subscriptions::Texts;
        const auto &info = group->sub_info;
        details.leftShare = Texts::LeftShare(info);
        QStringList parts;
        if (const auto traffic = Texts::Traffic(info); !traffic.isEmpty()) parts << traffic;
        if (const auto term = Texts::Term(info, QDateTime::currentSecsSinceEpoch()); !term.isEmpty()) parts << term;
        details.line = parts.join(QStringLiteral(" · "));
        details.announce = Texts::AnnounceLine(info);
        // A red or amber message that quotes the announcement shows it already (#44).
        const auto notice = Crown::Subscriptions::NoticeBoard::instance()->mainOf(groupId);
        if (notice && !notice->message.isEmpty() && notice->message == notice->facts.announce) details.announce.clear();
        return details;
    }

    // What the subscription's message changes on its card (#44): equal ones need no new rows.
    QString crownServersNoticeLayout(int groupId) {
        const auto notice = Crown::Subscriptions::NoticeBoard::instance()->mainOf(groupId);
        if (!notice) return QStringLiteral("-");
        const auto texts = Crown::Subscriptions::NoticeTexts::Of(*notice);
        return QStringList{QString::number(static_cast<int>(notice->level)), texts.body, texts.quote, texts.providerLabel, texts.providerUrl}
            .join(QChar(0x1E));
    }

    // What the rows show apart from the pings, the choice and the age of an update: equal signatures need no new rows.
    QString crownServersLayout(const Crown::Servers::ServerSections &sections) {
        QStringList parts;
        const auto add = [&parts](const QList<Crown::Servers::ServerEntry> &servers) {
            for (const auto &server : servers) parts << QString::number(server.id) << server.name << server.country;
        };
        for (const auto &section : sections.subscriptions) {
            parts << QStringLiteral("g") << QString::number(section.group.id) << section.group.name
                  << QString::number(section.group.updatedAt) << QString::number(section.whitelistCount)
                  << crownServersNoticeLayout(section.group.id);
            for (const auto &row : section.countries) {
                parts << QStringLiteral("c") << row.code;
                add(row.servers);
            }
        }
        parts << QStringLiteral("m");
        add(sections.mine);
        parts << QStringLiteral("w");
        add(sections.whitelist);
        return parts.join(QChar(0x1F));
    }

    // A name dialog: «Переименовать» of a server or a subscription. done gets the trimmed new name, never an empty or
    // unchanged one.
    void crownServersAskName(QWidget *inWindow, const QString &title, const QString &current, const QString &saveText,
                             const QString &cancelText, const std::function<void(const QString &)> &done) {
        auto *dialog = new Crown::Ui::InWindowDialog(inWindow);
        dialog->setTitle(title);
        auto *field = new Crown::Ui::TextField(current, dialog);
        // Never shorter than the name: a longer one would be cut and saved cut.
        field->setMaxLength(std::max(200, static_cast<int>(current.size())));
        dialog->contentLayout()->addWidget(field);
        auto text = std::make_shared<QString>(current);
        QObject::connect(field, &QLineEdit::textChanged, dialog, [text](const QString &value) { *text = value; });
        dialog->addButton(cancelText);
        auto *save = dialog->addButton(saveText, [text, current, done] {
            const auto name = text->trimmed();
            if (!name.isEmpty() && name != current) done(name);
        }, Crown::Ui::TextButton::Style::Filled);
        QObject::connect(field, &QLineEdit::returnPressed, save, &Crown::Ui::Pressable::clicked);
        dialog->open(field);
        field->selectAll();
    }

}

namespace Crown::Ui {

    ServersPage::ServersPage(QWidget *parent)
        : Page({}, Placement::Left, parent), m_reloadTimer(new QTimer(this)), m_shownTimer(new QTimer(this)) {
        // The title left and the actions right; in a narrow window the actions go under the title (the mockup's
        // .pagehead{flex-wrap:wrap}).
        auto *head = new QWidget(this);
        auto *headLayout = new FlowLayout(head, 12);
        headLayout->setPlacement(FlowLayout::Placement::SpreadEnds);
        auto *title = MakeText(tr("Servers"), TextRole::Page, head);
        title->setAccessibleName(tr("Servers"));
        headLayout->addWidget(title);
        auto *add = new TextButton(tr("Add"), TextButton::Style::Tonal, head);
        add->setIconName(QStringLiteral("plus"));
        connect(add, &TextButton::clicked, this, [this] {
            if (auto *window = qobject_cast<SimpleWindow *>(this->window())) window->showSection(SimpleWindow::Section::Add);
        });
        headLayout->addWidget(add);
        column()->addWidget(head);
        column()->addStretch(1);

        m_warm = new Servers::WarmPings([this] { return m_snapshot.sections; }, this);
        connect(m_warm, &Servers::WarmPings::resultArrived, this, [this](int id, int latency) {
            m_live.insert(id, latency);
            updatePings();
        });
        connect(m_warm, &Servers::WarmPings::testingChanged, this, &ServersPage::updatePings);
        connect(m_warm, &Servers::WarmPings::reloadWanted, this, &ServersPage::reload);

        m_reloadTimer->setSingleShot(true);
        m_reloadTimer->setInterval(300);
        connect(m_reloadTimer, &QTimer::timeout, this, &ServersPage::reload);
        m_shownTimer->setSingleShot(true);
        m_shownTimer->setInterval(150);
        connect(m_shownTimer, &QTimer::timeout, this, &ServersPage::checkShownRows);
        connect(verticalScrollBar(), &QScrollBar::valueChanged, m_shownTimer, qOverload<>(&QTimer::start));

        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::profilesChanged, this, &ServersPage::scheduleReload);
        connect(events, &Engine::EngineEvents::profilesRemoved, this, &ServersPage::scheduleReload);
        connect(events, &Engine::EngineEvents::groupsChanged, this, &ServersPage::scheduleReload);
        connect(events, &Engine::EngineEvents::subscriptionFinished, this, &ServersPage::scheduleReload);
        connect(events, &Engine::EngineEvents::subscriptionGroupChanged, this, &ServersPage::scheduleReload);
        connect(Subscriptions::NoticeBoard::instance(), &Subscriptions::NoticeBoard::changed, this, &ServersPage::scheduleReload);

        auto *choice = Servers::ServerChoice::instance();
        connect(choice, &Servers::ServerChoice::changed, this, &ServersPage::updateSelection);
        connect(choice, &Servers::ServerChoice::runningPickChanged, this, &ServersPage::updateAutoRow);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &ServersPage::updateAutoRow);
    }

    void ServersPage::showEvent(QShowEvent *event) {
        Page::showEvent(event);
        if (!m_watchingWindow && window() != nullptr) {
            // A minimized window shows nothing either; its children get no hide event for it.
            window()->installEventFilter(this);
            m_watchingWindow = true;
        }
        updateVisibility();
    }

    void ServersPage::hideEvent(QHideEvent *event) {
        Page::hideEvent(event);
        updateVisibility();
    }

    bool ServersPage::eventFilter(QObject *watched, QEvent *event) {
        if (watched == window()) {
            switch (event->type()) {
                case QEvent::WindowStateChange:
                case QEvent::Show:
                case QEvent::Hide:
                    // After the change took effect.
                    QTimer::singleShot(0, this, &ServersPage::updateVisibility);
                    break;
                default: break;
            }
        }
        return Page::eventFilter(watched, event);
    }

    void ServersPage::updateVisibility() {
        const bool onScreen = isVisible() && window() != nullptr && window()->isVisible() && !window()->isMinimized();
        if (onScreen == m_warm->isVisible()) return;
        if (onScreen && m_dirty) reload();
        m_warm->setVisible(onScreen);
        if (onScreen) m_shownTimer->start();
    }

    void ServersPage::scheduleReload() {
        m_dirty = true;
        if (isVisible()) m_reloadTimer->start();
    }

    void ServersPage::reload() {
        if (!isVisible()) {
            m_dirty = true;
            return;
        }
        m_dirty = false;
        m_reloadTimer->stop();
        m_snapshot = Servers::ServerCatalog::Load();
        m_live.clear();
        const auto layout = crownServersLayout(m_snapshot.sections);
        if (m_content != nullptr && layout == m_layout) {
            // Only the pings (or their age) changed: the rows stay, and so do the focus, a menu and the scroll position.
            for (const auto &section : std::as_const(m_snapshot.sections.subscriptions)) {
                if (auto *header = m_subscriptionHeaders.value(section.group.id)) header->setNote(crownServersUpdated(section.group.updatedAt));
                // The days left are counted anew at each reload.
                if (auto *card = m_subscriptionCards.value(section.group.id)) card->setDetails(crownServersCardDetails(section.group.id));
            }
            updateSelection();
            updatePings();
            return;
        }
        m_layout = layout;
        rebuild();
    }

    void ServersPage::rebuild() {
        const int scroll = verticalScrollBar()->value();
        if (m_content != nullptr) {
            // Deleted later: a click on one of its rows may be what started this.
            m_content->hide();
            m_content->deleteLater();
        }
        m_autoRow = nullptr;
        m_serverRows.clear();
        m_countryRows.clear();
        m_refreshButtons.clear();
        m_subscriptionHeaders.clear();
        m_subscriptionCards.clear();

        m_content = new QWidget(this);
        auto *layout = new QVBoxLayout(m_content);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(8);
        column()->insertWidget(1, m_content);

        const auto &sections = m_snapshot.sections;
        // A subscription without servers still shows its card: it is how one updates or deletes it.
        if (sections.isEmpty() && sections.subscriptions.isEmpty()) {
            auto *empty = new QWidget(m_content);
            auto *emptyLayout = new QVBoxLayout(empty);
            emptyLayout->setContentsMargins(16, 40, 16, 40);
            emptyLayout->setSpacing(12);
            auto *text = MakeText(tr("No servers yet."), TextRole::Sub, empty);
            text->setAlignment(Qt::AlignCenter);
            emptyLayout->addWidget(text);
            auto *add = new TextButton(tr("Add a server"), TextButton::Style::Filled, empty);
            connect(add, &TextButton::clicked, this, [this] {
                if (auto *window = qobject_cast<SimpleWindow *>(this->window())) window->showSection(SimpleWindow::Section::Add);
            });
            emptyLayout->addWidget(add, 0, Qt::AlignHCenter);
            layout->addWidget(empty);
        } else {
            if (!sections.isEmpty()) buildAuto(m_content, layout);
            for (const auto &section : sections.subscriptions) buildSubscription(section, m_content, layout);
            buildMine(m_content, layout);
            buildWhitelist(m_content, layout);
        }

        updateSelection();
        updatePings();
        QTimer::singleShot(0, this, [this, scroll] {
            verticalScrollBar()->setValue(scroll);
            m_shownTimer->start();
        });
    }

    void ServersPage::buildAuto(QWidget *host, QVBoxLayout *layout) {
        auto *group = new ServerListGroup(host);
        m_autoRow = new ServerRow(group);
        m_autoRow->badge()->setIcon(QStringLiteral("spark"), true);
        // Its radio stands in one column with those of the rows that have a button.
        m_autoRow->addTrailingSpace();
        connect(m_autoRow, &ServerRow::clicked, this, [this] { choose(Choice::Auto()); });
        group->addRow(m_autoRow);
        layout->addWidget(group);
    }

    void ServersPage::buildSubscription(const Servers::SubscriptionSection &section, QWidget *host, QVBoxLayout *layout) {
        auto *header = new ServerSectionHeader(tr("Subscription"), crownServersUpdated(section.group.updatedAt), host);
        m_subscriptionHeaders.insert(section.group.id, header);
        layout->addWidget(header);

        QString counts = tr("%n server(s)", "", section.serverCount()) + QLatin1Char(' ') + tr("in %n country(ies)", "", section.countryCount());
        if (section.whitelistCount > 0) counts += QStringLiteral(" · ") + tr("%n for whitelists", "", section.whitelistCount);
        auto *card = new SubscriptionCard(section.group.name, counts, host);
        const int gid = section.group.id;
        card->setDetails(crownServersCardDetails(gid));
        m_subscriptionCards.insert(gid, card);
        auto *refresh = card->refreshButton();
        refresh->setEnabled(!m_updating.contains(gid));
        m_refreshButtons.insert(gid, refresh);
        connect(refresh, &IconButton::clicked, this, [this, gid] { updateSubscription(gid); });
        auto *more = card->moreButton();
        const auto openMenu = [this, gid, more] { subscriptionMenu(gid, more); };
        connect(more, &IconButton::clicked, this, openMenu);
        card->setContextMenuPolicy(Qt::CustomContextMenu);
        connect(card, &QWidget::customContextMenuRequested, this, openMenu);
        connect(card, &SubscriptionCard::announceClicked, this, [this, gid] {
            if (const auto whole = Subscriptions::NoticeBoard::instance()->announcementOf(gid)) AnnouncementDialog::Open(this, *whole);
        });
        layout->addWidget(card);

        // #44: a red subscription says why instead of its countries, which the VPN cannot use; an amber one is marked.
        if (const auto notice = Subscriptions::NoticeBoard::instance()->mainOf(gid)) {
            const bool blocked = notice->level == Subscriptions::Notices::Level::Blocked;
            card->setAccent(blocked ? SubscriptionCard::Accent::Error : SubscriptionCard::Accent::Warning);
            card->setNoticePart(noticePart(*notice));
            if (blocked) return;
        }

        if (section.countries.isEmpty()) return;
        auto *group = new ServerListGroup(host);
        for (const auto &country : section.countries) {
            auto *row = new ServerRow(group);
            const auto key = country.key();
            CountryRowRef ref;
            ref.groupId = country.groupId;
            ref.code = country.code;
            ref.row = row;
            ref.group = group;
            for (const auto &server : country.servers) ref.members << server.id;
            const QString name = country.code.isEmpty() ? tr("Other") : Servers::Countries::Name(country.code);
            if (country.code.isEmpty()) row->badge()->setIcon(QStringLiteral("globe"), false);
            else row->badge()->setFlag(Servers::Countries::Flag(country.code));
            row->setTexts(name, tr("%n server(s)", "", static_cast<int>(country.servers.size())));
            const bool open = m_expanded.contains(key);
            ref.expand = row->addTrailingButton(open ? QStringLiteral("chevU") : QStringLiteral("chevD"),
                                                (open ? tr("Hide the servers: %1") : tr("Show the servers: %1")).arg(name));
            connect(ref.expand, &IconButton::clicked, this, [this, key] { toggleCountry(key); });
            if (country.code.isEmpty()) {
                // Servers of no known country cannot be chosen as a whole: the row opens them, and has no radio.
                row->setSelectable(false);
                connect(row, &ServerRow::clicked, this, [this, key] { toggleCountry(key); });
            } else {
                const auto choice = Choice::Country(country.groupId, country.code);
                connect(row, &ServerRow::clicked, this, [this, choice] { choose(choice); });
            }
            group->addRow(row);
            m_countryRows.insert(key, ref);
            if (open) openCountry(key, m_countryRows[key]);
        }
        layout->addWidget(group);
    }

    QWidget *ServersPage::noticePart(const Subscriptions::Notices::Notice &notice) {
        using Subscriptions::Notices::Level;
        const auto texts = Subscriptions::NoticeTexts::Of(notice);
        const bool blocked = notice.level == Level::Blocked;
        auto *part = new QWidget;
        auto *column = new QVBoxLayout(part);
        column->setContentsMargins(0, 2, 6, 0);
        column->setSpacing(8);
        auto *row = new QHBoxLayout;
        row->setSpacing(8);
        auto *icon = new LineIcon(QStringLiteral("warn"), 16, part);
        row->addWidget(icon, 0, Qt::AlignTop);
        auto *body = MakeText(texts.body, TextRole::Sub, part);
        row->addWidget(body, 1);
        column->addLayout(row);
        // The colours follow the theme, as the card's edge does; the quote reads its own when painted.
        const auto paint = [icon, body, blocked] {
            const auto &now = Colors();
            const QColor tone = blocked ? now.error : now.warning;
            icon->setColor(tone);
            body->setStyleSheet(QStringLiteral("color: %1;").arg(tone.name()));
        };
        paint();
        connect(SimpleTheme::instance(), &SimpleTheme::changed, part, paint);
        if (!texts.quote.isEmpty()) {
            auto *quote = new NoticeQuote(part);
            quote->setText(texts.quote);
            if (texts.quote == notice.facts.announce) {
                quote->setClickable(true);
                const int gid = notice.groupId();
                connect(quote, &NoticeQuote::clicked, this, [this, gid] {
                    if (const auto whole = Subscriptions::NoticeBoard::instance()->announcementOf(gid)) AnnouncementDialog::Open(this, *whole);
                });
            }
            column->addWidget(quote);
        }
        if (!blocked) return part;
        // «Проверить снова» and the provider's page, as Crown for Android's BlockedPart.
        auto *buttons = new QHBoxLayout;
        buttons->setSpacing(8);
        buttons->addStretch(1);
        const int gid = notice.groupId();
        auto *recheck = new TextButton(Subscriptions::NoticeWords::CheckAgain(), TextButton::Style::Tonal, part);
        connect(recheck, &TextButton::clicked, this, [this, gid] { updateSubscription(gid); });
        buttons->addWidget(recheck);
        if (!texts.providerLabel.isEmpty()) {
            auto *provider = new TextButton(texts.providerLabel, TextButton::Style::Filled, part);
            const QString url = texts.providerUrl;
            const bool support = texts.providerIsSupport;
            connect(provider, &TextButton::clicked, this, [this, gid, url, support] {
                if (!ProviderPages::Open(this, gid, url, support)) Snackbar::Show(this, tr("Could not open the page"));
            });
            buttons->addWidget(provider);
        }
        column->addLayout(buttons);
        return part;
    }

    void ServersPage::buildMine(QWidget *host, QVBoxLayout *layout) {
        const auto &mine = m_snapshot.sections.mine;
        if (mine.isEmpty()) return;
        layout->addWidget(new ServerSectionHeader(tr("My servers"), tr("Added by a link"), host));
        auto *group = new ServerListGroup(host);
        for (const auto &server : mine) {
            auto *row = makeServerRow(server, group, true);
            const int id = server.id;
            auto *more = row->addTrailingButton(QStringLiteral("more"), tr("Server actions: %1").arg(server.name));
            const auto openMenu = [this, id, more] { serverMenu(id, more); };
            connect(more, &IconButton::clicked, this, openMenu);
            row->setContextMenuPolicy(Qt::CustomContextMenu);
            connect(row, &QWidget::customContextMenuRequested, this, openMenu);
            group->addRow(row);
        }
        layout->addWidget(group);
    }

    void ServersPage::buildWhitelist(QWidget *host, QVBoxLayout *layout) {
        // A red subscription's servers cannot work (#44): its card says why, and they are not offered here.
        auto whitelist = m_snapshot.sections.whitelist;
        whitelist.removeIf([](const auto &server) {
            const auto notice = Subscriptions::NoticeBoard::instance()->mainOf(server.groupId);
            return notice.has_value() && notice->level == Subscriptions::Notices::Level::Blocked;
        });
        if (whitelist.isEmpty()) return;
        layout->addWidget(new ServerSectionHeader(tr("For whitelists"), {}, host));
        auto *hint = MakeText(tr("They work when the network lets only whitelisted sites through, for example mobile internet "
                                 "through a modem or a phone. Choose «Auto» in Servers to use them automatically."),
                              TextRole::Sub, host);
        hint->setWordWrap(true);
        hint->setContentsMargins(4, 0, 4, 0);
        layout->addWidget(hint);
        auto *group = new ServerListGroup(host);
        for (const auto &server : whitelist) {
            auto *row = makeServerRow(server, group, true);
            bool subscription = false;
            for (const auto &g : m_snapshot.groups) {
                if (g.id == server.groupId) subscription = g.subscription;
            }
            row->setTexts(Servers::CountryFromName::WithoutLeadingFlag(server.name),
                          subscription ? m_snapshot.groupName(server.groupId) : tr("My servers"));
            if (!subscription) {
                // An own server keeps its menu here too: this is the only place it is listed.
                const int id = server.id;
                auto *more = row->addTrailingButton(QStringLiteral("more"), tr("Server actions: %1").arg(server.name));
                const auto openMenu = [this, id, more] { serverMenu(id, more); };
                connect(more, &IconButton::clicked, this, openMenu);
                row->setContextMenuPolicy(Qt::CustomContextMenu);
                connect(row, &QWidget::customContextMenuRequested, this, openMenu);
            } else {
                // The ping stays in line with the own servers' rows.
                row->addTrailingSpace();
            }
            group->addRow(row);
        }
        layout->addWidget(group);
    }

    ServerRow *ServersPage::makeServerRow(const Servers::ServerEntry &server, QWidget *parent, bool badge) {
        auto *row = new ServerRow(parent);
        if (badge) {
            if (server.country.isEmpty()) row->badge()->setIcon(QStringLiteral("globe"), false);
            else row->badge()->setFlag(Servers::Countries::Flag(server.country));
        }
        row->setTexts(Servers::CountryFromName::WithoutLeadingFlag(server.name));
        const int id = server.id;
        connect(row, &ServerRow::clicked, this, [this, id] { choose(Choice::Server(id)); });
        m_serverRows.insert(id, row);
        return row;
    }

    void ServersPage::toggleCountry(const QString &key) {
        auto it = m_countryRows.find(key);
        if (it == m_countryRows.end()) return;
        auto &ref = *it;
        const QString name = ref.code.isEmpty() ? tr("Other") : Servers::Countries::Name(ref.code);
        if (m_expanded.contains(key)) {
            m_expanded.remove(key);
            for (auto *child : std::as_const(ref.children)) {
                for (auto rowIt = m_serverRows.begin(); rowIt != m_serverRows.end();) {
                    if (rowIt.value() == child) rowIt = m_serverRows.erase(rowIt);
                    else ++rowIt;
                }
                child->hide();
                child->deleteLater();
            }
            ref.children.clear();
            ref.expand->setIconName(QStringLiteral("chevD"));
            ref.expand->setAccessibleName(tr("Show the servers: %1").arg(name));
            ref.expand->setToolTip(ref.expand->accessibleName());
            ref.group->updateCorners();
            return;
        }
        m_expanded.insert(key);
        ref.expand->setIconName(QStringLiteral("chevU"));
        ref.expand->setAccessibleName(tr("Hide the servers: %1").arg(name));
        ref.expand->setToolTip(ref.expand->accessibleName());
        openCountry(key, ref);
        updateSelection();
        updatePings();
        m_shownTimer->start();
    }

    void ServersPage::openCountry(const QString &, CountryRowRef &ref) {
        const auto *country = m_snapshot.sections.findCountry(ref.groupId, ref.code);
        if (country == nullptr) return;
        QWidget *after = ref.row;
        for (const auto &server : country->servers) {
            auto *row = makeServerRow(server, ref.group, false);
            row->setChild(true);
            row->addTrailingSpace();
            ref.group->insertAfter(row, after);
            ref.children << row;
            after = row;
        }
    }

    void ServersPage::choose(const Choice &choice) {
        QString error;
        if (!Servers::ServerChoice::instance()->choose(choice, &error)) Snackbar::Show(this, error);
        updateSelection();
    }

    void ServersPage::updateSelection() {
        const auto choice = Servers::ServerChoice::instance()->current();
        if (m_autoRow != nullptr) m_autoRow->setSelected(choice.kind == Choice::Kind::Auto);
        for (const auto &ref : std::as_const(m_countryRows)) {
            const bool selected = choice.kind == Choice::Kind::Country && choice.groupId == ref.groupId && choice.code == ref.code;
            ref.row->setSelected(selected);
            const QString name = ref.code.isEmpty() ? tr("Other") : Servers::Countries::Name(ref.code);
            ref.row->setTexts(name, selected ? tr("Best server of the country") : tr("%n server(s)", "", static_cast<int>(ref.members.size())));
        }
        for (auto it = m_serverRows.cbegin(); it != m_serverRows.cend(); ++it) {
            it.value()->setSelected(choice.kind == Choice::Kind::Server && choice.serverId == it.key());
        }
        updateAutoRow();
    }

    void ServersPage::updateAutoRow() {
        auto *choice = Servers::ServerChoice::instance();
        const auto current = choice->current();
        auto *model = ConnectionModel::instance();
        const bool connected = model->phase() == ConnectionModel::Phase::Protected;
        const auto target = connected ? model->targetProfile() : nullptr;

        if (m_autoRow != nullptr) {
            QString subtitle = tr("The best working server is chosen by itself");
            if (current.kind == Choice::Kind::Auto && target != nullptr && choice->isAutoSelector(target->id)) {
                if (const auto pick = choice->runningPick(); pick != nullptr) {
                    subtitle = tr("Now: %1").arg(choice->displayName(pick));
                }
            }
            m_autoRow->setTexts(tr("Auto"), subtitle);
        }

        if (current.kind == Choice::Kind::Country) {
            const auto key = Servers::CountryRow{current.groupId, current.code, {}}.key();
            if (const auto it = m_countryRows.constFind(key); it != m_countryRows.constEnd()) {
                const auto pick = target != nullptr && target->id == choice->countryProfileId() ? choice->runningPick() : nullptr;
                const QString name = it->code.isEmpty() ? tr("Other") : Servers::Countries::Name(it->code);
                const QString subtitle = pick != nullptr
                    ? tr("Now: %1").arg(Servers::CountryFromName::WithoutLeadingFlag(choice->displayName(pick)))
                    : tr("Best server of the country");
                it->row->setTexts(name, subtitle);
            }
        }
    }

    int ServersPage::shownLatency(const Servers::ServerEntry &server) const {
        return m_live.value(server.id, server.latency);
    }

    void ServersPage::updatePings() {
        for (auto it = m_serverRows.cbegin(); it != m_serverRows.cend(); ++it) {
            const auto *server = m_snapshot.sections.find(it.key());
            if (server == nullptr) continue;
            it.value()->setPing(crownServersPing(shownLatency(*server), m_warm->isTesting(server->id)));
        }
        for (const auto &ref : std::as_const(m_countryRows)) {
            const auto *country = m_snapshot.sections.findCountry(ref.groupId, ref.code);
            if (country == nullptr) continue;
            int best = 0;
            bool testing = false;
            bool failed = false;
            for (const auto &server : country->servers) {
                const int latency = shownLatency(server);
                if (latency > 0 && (best == 0 || latency < best)) best = latency;
                if (Configs::Profile::IsUnavailable(latency)) failed = true;
                if (m_warm->isTesting(server.id)) testing = true;
            }
            // The best answer so far; «…» until one comes in.
            if (best > 0) ref.row->setPing({ServerRow::Ping::Kind::Ms, best});
            else if (testing) ref.row->setPing({ServerRow::Ping::Kind::Testing, 0});
            else if (failed) ref.row->setPing({ServerRow::Ping::Kind::NoAnswer, 0});
            else ref.row->setPing({});
        }
    }

    void ServersPage::checkShownRows() {
        if (!m_warm->isVisible()) return;
        const QRect view = viewport()->rect();
        for (auto it = m_serverRows.cbegin(); it != m_serverRows.cend(); ++it) {
            auto *row = it.value();
            if (!row->isVisible()) continue;
            const QRect rect(row->mapTo(viewport(), QPoint(0, 0)), row->size());
            if (rect.intersects(view)) m_warm->rowShown(it.key());
        }
    }

    void ServersPage::serverMenu(int profileId, QWidget *anchor) {
        QList<PopupMenu::Item> items;
        items << PopupMenu::Item{tr("Connect"), [this, profileId] { connectTo(profileId); }, QStringLiteral("power")};
        items << PopupMenu::Item{tr("Check the ping"), [this, profileId] {
            if (!m_warm->testNow(profileId)) Snackbar::Show(this, tr("Another check is running. Try again in a moment."));
        }, QStringLiteral("pulse")};
        items << PopupMenu::Item{tr("Edit the parameters"), [profileId] {
            if (!Configs::dataManager->profilesRepo->GetProfile(profileId)) return;
            auto *dialog = new DialogEditProfile(QString(), profileId, nullptr);
            QObject::connect(dialog, &QDialog::finished, dialog, &QObject::deleteLater);
        }, QStringLiteral("sliders")};
        items << PopupMenu::Item{tr("Rename"), [this, profileId] { renameServer(profileId); }, QStringLiteral("edit")};
        items << PopupMenu::Item{tr("Share link"), [this, profileId] { shareServer(profileId); }, QStringLiteral("share")};
        items << PopupMenu::Item{tr("Delete"), [this, profileId] { deleteServer(profileId); }, QStringLiteral("trash"), true};
        PopupMenu::Show(anchor, items);
    }

    void ServersPage::connectTo(int profileId) {
        QString error;
        if (!Servers::ServerChoice::instance()->choose(Choice::Server(profileId), &error)) {
            Snackbar::Show(this, error);
            return;
        }
        // On already: choose() reconnected to it.
        if (ConnectionModel::instance()->phase() != ConnectionModel::Phase::Off) return;
        ConnectionMethod::BeforeConnect(this, [] { ConnectionModel::instance()->connectNow(); });
    }

    void ServersPage::renameServer(int profileId) {
        const auto profile = Configs::dataManager->profilesRepo->GetProfile(profileId);
        if (profile == nullptr || profile->outbound == nullptr) return;
        QPointer<ServersPage> self(this);
        crownServersAskName(this, tr("Rename the server"), profile->outbound->name, tr("Save"), tr("Cancel"), [self, profileId](const QString &name) {
            const auto live = Configs::dataManager->profilesRepo->GetProfile(profileId);
            if (live == nullptr || live->outbound == nullptr) return;
            live->outbound->name = name;
            live->name = name;
            if (auto refusal = Engine::ProfileService::Save({live}); refusal && self) {
                Snackbar::Show(self, tr("Could not rename the server: %1").arg(refusal->message));
            }
        });
    }

    void ServersPage::shareServer(int profileId) {
        const auto config = Engine::ProfileService::ReadConfig(profileId);
        if (!config.has_value() || config->link.isEmpty()) {
            Snackbar::Show(this, tr("This server has no link to share."));
            return;
        }
        SensitiveClipboard::Copy(config->link);
        Snackbar::Show(this, tr("The link is copied"));
    }

    void ServersPage::deleteServer(int profileId) {
        const auto config = Engine::ProfileService::ReadConfig(profileId);
        const auto profile = Configs::dataManager->profilesRepo->GetProfile(profileId);
        if (!config.has_value() || profile == nullptr) return;
        const int gid = profile->gid;
        const auto name = Servers::ServerChoice::instance()->displayName(profile);
        const bool wasChosen = Servers::ServerChoice::instance()->current() == Choice::Server(profileId);
        int deleted = 0;
        // The running server itself stops with it, as a subscription update deleting it does.
        if (auto refusal = Engine::ProfileService::Delete({profileId}, &deleted, {.stopRunning = true, .interactive = false}); refusal || deleted == 0) {
            Snackbar::Show(this, tr("Could not delete the server: %1").arg(refusal ? refusal->message : QString()));
            return;
        }
        QPointer<ServersPage> self(this);
        const QString type = config->type;
        const QJsonObject outbound = config->outbound;
        Snackbar::Show(this, tr("«%1» is deleted").arg(name), tr("Undo"), [self, type, outbound, gid, wasChosen] {
            // A new copy of it, chosen again if it was.
            auto copy = Configs::ProfilesRepo::NewProfile(type);
            if (copy == nullptr || copy->outbound == nullptr) return;
            copy->outbound->ParseFromJson(outbound);
            copy->name = copy->outbound->name;
            if (auto refusal = Engine::ProfileService::Add(copy, gid)) {
                if (self) Snackbar::Show(self, tr("Could not bring the server back: %1").arg(refusal->message));
                return;
            }
            if (wasChosen) Servers::ServerChoice::instance()->choose(Choice::Server(copy->id));
        });
    }

    void ServersPage::subscriptionMenu(int groupId, QWidget *anchor) {
        const auto group = Configs::dataManager->groupsRepo->GetGroup(groupId);
        if (!group || group->archive || group->url.trimmed().isEmpty()) return;
        QList<PopupMenu::Item> items;
        items << PopupMenu::Item{tr("Update now"), [this, groupId] { updateSubscription(groupId); }, QStringLiteral("refresh"), false, !m_updating.contains(groupId)};
        // The provider's pages only when it names one Crown opens (Subscriptions::ProviderLinks).
        const QString cabinet = Subscriptions::ProviderLinks::Safe(group->sub_info.web_url, false);
        const QString support = Subscriptions::ProviderLinks::Safe(group->sub_info.support_url, true);
        QPointer<ServersPage> self(this);
        const auto open = [self, groupId](const QString &link, bool allowTg) {
            if (self != nullptr && !ProviderPages::Open(self, groupId, link, allowTg)) {
                Snackbar::Show(self, tr("Could not open the page"));
            }
        };
        if (!cabinet.isEmpty()) items << PopupMenu::Item{tr("Personal account"), [open, cabinet] { open(cabinet, false); }, QStringLiteral("globe")};
        if (!support.isEmpty()) items << PopupMenu::Item{tr("Support"), [open, support] { open(support, true); }, QStringLiteral("support")};
        items << PopupMenu::Item{tr("Rename"), [this, groupId] { renameSubscription(groupId); }, QStringLiteral("edit"), !cabinet.isEmpty() || !support.isEmpty()};
        items << PopupMenu::Item{tr("Share link"), [this, groupId] { SubscriptionDialogs::Share(this, groupId); }, QStringLiteral("share")};
        items << PopupMenu::Item{tr("All parameters"), [this, groupId] { subscriptionParameters(groupId); }, QStringLiteral("sliders")};
        items << PopupMenu::Item{tr("Delete the subscription"), [this, groupId] { deleteSubscription(groupId); }, QStringLiteral("trash"), true};
        // The menu can outlive a group refresh. Keep its original target or do nothing.
        for (auto &item : items) {
            item.action = [self, groupId, url = group->url.trimmed(), run = item.action] {
                if (!self) return;
                const auto current = Configs::dataManager->groupsRepo->GetGroup(groupId);
                if (current && !current->archive && current->url.trimmed() == url) run();
            };
        }
        PopupMenu::Show(anchor, items, isAncestorOf(anchor) ? PopupMenu::Placement::Below : PopupMenu::Placement::Beside);
    }

    void ServersPage::subscriptionParameters(int groupId) {
        auto group = Configs::dataManager->groupsRepo->GetGroup(groupId);
        if (group == nullptr) return;
        // Throne's editor (the link, the update interval, HWID and User-Agent under «Advanced»), as a window of its own:
        // the simple window's style sheet stays off it. Committed as the classic interface commits it (GroupItem.cpp).
        auto *dialog = new DialogEditGroup(group, nullptr);
        QPointer<ServersPage> self(this);
        QObject::connect(dialog, &QDialog::finished, dialog, [self, dialog, group] {
            dialog->deleteLater();
            if (dialog->result() != QDialog::Accepted) return;
            if (Engine::GroupService::Save(group, dialog->RestartNeeded())) {
                if (self) Snackbar::Show(self, tr("The subscription was deleted while you were editing it"));
                return;
            }
            if (dialog->RefreshNeeded()) Subscription::updater()->RefreshGroup(group->id, nullptr, true);
        });
        dialog->show();
    }

    void ServersPage::updateSubscription(int groupId) {
        if (m_updating.contains(groupId)) return;
        m_updating.insert(groupId);
        // The button of the moment: a reload while the update runs makes a new one.
        const auto setEnabled = [this, groupId](bool enabled) {
            if (auto *button = m_refreshButtons.value(groupId)) button->setEnabled(enabled);
        };
        setEnabled(false);
        QPointer<ServersPage> self(this);
        const auto refusal = Engine::GroupService::Update(groupId, [self, groupId](const Subscription::UpdateOutcome &outcome) {
            if (self == nullptr) return;
            self->m_updating.remove(groupId);
            if (auto *button = self->m_refreshButtons.value(groupId)) button->setEnabled(true);
            if (outcome.ok()) Snackbar::Show(self, tr("The subscription is updated"));
            // The error may quote the provider's announcement (#44): one cleaned line of it.
            else Snackbar::Show(self, tr("Could not update the subscription: %1").arg(Subscriptions::AnnounceLinks::OneLine(outcome.error)));
        });
        if (refusal.has_value()) {
            m_updating.remove(groupId);
            setEnabled(true);
            Snackbar::Show(this, tr("Could not update the subscription: %1").arg(refusal->message));
        }
    }

    void ServersPage::renameSubscription(int groupId) {
        const auto group = Configs::dataManager->groupsRepo->GetGroup(groupId);
        if (group == nullptr) return;
        QPointer<ServersPage> self(this);
        crownServersAskName(this, tr("Rename the subscription"), group->name, tr("Save"), tr("Cancel"), [self, groupId](const QString &name) {
            const auto live = Configs::dataManager->groupsRepo->GetGroup(groupId);
            if (live == nullptr) return;
            live->name = name;
            if (auto refusal = Engine::GroupService::Save(live); refusal && self) {
                Snackbar::Show(self, tr("Could not rename the subscription: %1").arg(refusal->message));
            }
        });
    }

    void ServersPage::deleteSubscription(int groupId) {
        const auto group = Configs::dataManager->groupsRepo->GetGroup(groupId);
        if (group == nullptr) return;
        auto *dialog = new InWindowDialog(this);
        dialog->setTitle(tr("Delete the subscription?"));
        dialog->addParagraph(tr("«%1» and its servers will be deleted from Crown.").arg(group->name));
        dialog->addButton(tr("Cancel"));
        QPointer<ServersPage> self(this);
        dialog->addButton(tr("Delete"), [self, groupId] {
            if (self == nullptr) return;
            const auto running = Engine::host()->connection()->runningSnapshot();
            // Its server runs directly, or Crown's selector runs on it: «Авто» on one of its servers, or its country.
            auto *choice = Servers::ServerChoice::instance();
            bool busy = running != nullptr && running->gid == groupId;
            if (running != nullptr && choice->isManagedSelector(running->id)) {
                // Its pick if known; else any group the selector draws from.
                const auto pick = choice->runningPick();
                const auto *selector = running->AutoSelector();
                busy = busy || (pick != nullptr ? pick->gid == groupId : selector != nullptr && selector->gids.contains(groupId));
            }
            if (busy) {
                Snackbar::Show(self, tr("Disconnect first: a server of this subscription is connected."));
                return;
            }
            auto refusal = Engine::GroupService::CheckDelete(groupId);
            if (!refusal) refusal = Engine::GroupService::Delete(groupId);
            if (refusal) Snackbar::Show(self, tr("Could not delete the subscription: %1").arg(refusal->message));
            else Snackbar::Show(self, tr("The subscription is deleted"));
        }, TextButton::Style::Filled);
        dialog->open();
    }

}
