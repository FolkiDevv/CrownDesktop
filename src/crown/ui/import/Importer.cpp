#include "src/crown/ui/import/Importer.h"

#include <algorithm>
#include <memory>

#include <QBuffer>
#include <QClipboard>
#include <QCoreApplication>
#include <QDragEnterEvent>
#include <QDropEvent>
#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QGuiApplication>
#include <QImageReader>
#include <QJsonArray>
#include <QLabel>
#include <QUrl>
#include <QLineEdit>
#include <QMimeData>
#include <QStringConverter>
#include <QTextBoundaryFinder>
#include <QTimer>
#include <QVBoxLayout>

#include "3rdparty/QrDecoder.h"
#include "include/configs/sub/GroupUpdater.hpp"
#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/entities/Group.h"
#include "include/engine/services/GroupService.h"
#include "include/engine/services/ImportService.h"
#include "include/global/Logger.hpp"
#include "include/global/Utils.hpp"
#include "include/ui/utils/ScreenQrScanner.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/import/CrownLinks.h"
#include "src/crown/import/ImportText.h"
#include "src/crown/telemetry/SubscriptionTelemetry.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/servers/SubscriptionDialogs.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/Pressable.h"

namespace {

    // The clipboard text last offered (Import::Text::Digest): not offered again after a restart. Only a text that held a
    // subscription or servers is recorded; any other clipboard text is checked in memory and leaves no trace.
    const QString crownImportClipboardSeenKey = QStringLiteral("import_clipboard_seen");
    // The clipboard contents turned down (Import::Text::Fingerprint, the latest last): not offered again.
    const QString crownImportClipboardDeclinedKey = QStringLiteral("import_clipboard_declined");
    constexpr qsizetype crownImportMaxDeclined = 20;

    constexpr qint64 crownImportMaxFileBytes = 50LL * 1024 * 1024;
    // A larger clipboard is never offered: it would be parsed at every activation of the window.
    constexpr qsizetype crownImportMaxOfferChars = 1024 * 1024;
    // How long «Загружаем подписку…» waits for the first download; a slower one goes on behind a snackbar.
    constexpr int crownImportSubscribeTimeoutMs = 120 * 1000;
    // A confirmation takes no click this soon after it opened: a click aimed at what was under it does not answer it.
    constexpr int crownImportArmMs = 800;
    // Names, links and hosts in a dialog are cut to this many characters.
    constexpr qsizetype crownImportMaxShown = 80;
    // A subscription name from a link is cut to this many characters.
    constexpr qsizetype crownImportMaxName = 100;

    // One line without control or format characters (bidi overrides and the like), which could make it read as something
    // else, here or in the log.
    QString crownImportLine(const QString &text) {
        QString line = text.simplified();
        line.removeIf([](QChar c) { return c.category() == QChar::Other_Format || c.category() == QChar::Other_Control; });
        return line;
    }

    // A run without a space this long gets line break points: a long host or name wraps in the dialog instead of running
    // off its edge, where its end (the part that names the site) would be cut away.
    constexpr qsizetype crownImportUnbrokenRun = 16;

    // `text` with zero-width spaces as break points inside long runs, for display only. Only between whole characters
    // (grapheme clusters) of simple scripts: a break point inside a flag, an emoji sequence, a combining mark, or between
    // joining letters (Arabic, Devanagari, …) would change how the name is drawn. So a long name in such a script without
    // a space is not broken (crownImportMaxShown bounds it); a host is always ASCII here (crownImportAsciiHost).
    QString crownImportBreakable(const QString &text) {
        const auto simple = [](char32_t c) {
            const auto script = QChar::script(c);
            const auto joining = QChar::joiningType(c);
            // Common holds the Arabic tatweel, which joins.
            return (script == QChar::Script_Latin || script == QChar::Script_Common || script == QChar::Script_Cyrillic ||
                    script == QChar::Script_Greek) &&
                   (joining == QChar::Joining_None || joining == QChar::Joining_Transparent);
        };
        const auto codePoint = [&text](qsizetype i) -> char32_t {
            if (text.at(i).isHighSurrogate() && i + 1 < text.size() && text.at(i + 1).isLowSurrogate()) {
                return QChar::surrogateToUcs4(text.at(i), text.at(i + 1));
            }
            return text.at(i).unicode();
        };
        QString out;
        out.reserve(text.size() * 2);
        QTextBoundaryFinder finder(QTextBoundaryFinder::Grapheme, text);
        qsizetype start = 0;
        qsizetype run = 0;
        char32_t previous = 0;
        for (qsizetype end = finder.toNextBoundary(); end > 0; end = finder.toNextBoundary()) {
            const char32_t first = codePoint(start);
            // Only a plain space is a break point (simplified() made every other breaking space one); a no-break space is not.
            if (first == U' ') {
                run = 0;
            } else {
                if (run >= crownImportUnbrokenRun && simple(previous) && simple(first)) out += QChar(0x200B);
                run++;
            }
            out += QStringView(text).mid(start, end - start);
            previous = first;
            start = end;
        }
        return out;
    }

    QString crownImportShort(const QString &text) {
        QString line = crownImportLine(text);
        if (line.size() > crownImportMaxShown) {
            line = line.left(crownImportMaxShown - 1);
            if (line.back().isHighSurrogate()) line.chop(1);
            line += QChar(0x2026);
        }
        return crownImportBreakable(line);
    }

    // A host keeps its end, the part that names the site: «bank.example.com.attacker.net» must not read «bank.example…».
    // A host with letters beyond ASCII as punycode: «myvрn.com» with a Cyrillic «р» must not pass for «myvpn.com». One that
    // is no valid IDN (QUrl::toAce refuses it; it cannot be downloaded either) is percent-encoded: the host is always ASCII.
    QString crownImportAsciiHost(const QString &host) {
        QString line = crownImportLine(host);
        const bool ascii = std::all_of(line.cbegin(), line.cend(), [](QChar c) { return c.unicode() < 0x80; });
        if (!ascii) {
            const QByteArray ace = QUrl::toAce(line);
            line = QString::fromLatin1(ace.isEmpty() ? QUrl::toPercentEncoding(line, ".-[]:") : ace);
        }
        return line;
    }

    QString crownImportShortHost(const QString &host) {
        const QString line = crownImportAsciiHost(host);
        return crownImportBreakable(line.size() <= crownImportMaxShown ? line : QChar(0x2026) + line.right(crownImportMaxShown - 1));
    }

    // Onboarding (#174): no server at all, «Добро пожаловать» on «Главная». Only then is the clipboard read without the
    // user asking; later only «Вставить из буфера обмена», the tray's «Добавить из буфера обмена» and a drop read it.
    bool crownImportOnboarding() {
        return Configs::dataManager != nullptr && Configs::dataManager->profilesRepo->GetAllProfileIds().isEmpty();
    }

    bool crownImportDeclined(const QString &fingerprint) {
        const QJsonArray declined = Crown::CrownSettings::instance()->value(crownImportClipboardDeclinedKey).toArray();
        return declined.contains(QJsonValue(fingerprint));
    }

    void crownImportDecline(const QString &fingerprint) {
        QJsonArray declined = Crown::CrownSettings::instance()->value(crownImportClipboardDeclinedKey).toArray();
        if (declined.contains(QJsonValue(fingerprint))) return;
        declined.append(fingerprint);
        while (declined.size() > crownImportMaxDeclined) declined.removeFirst();
        Crown::CrownSettings::instance()->setValue(crownImportClipboardDeclinedKey, declined);
    }


    // A BOM is dropped here: Qt's JSON parser rejects it. Binary data is no text.
    bool crownImportDecode(const QByteArray &bytes, QString &out) {
        if (const auto encoding = QStringConverter::encodingForData(bytes)) {
            QStringDecoder decoder(*encoding);
            out = decoder(bytes);
            return !decoder.hasError();
        }
        const qsizetype sample = std::min<qsizetype>(bytes.size(), 8192);
        qsizetype control = 0;
        for (qsizetype i = 0; i < sample; i++) {
            const auto c = static_cast<unsigned char>(bytes[i]);
            if (c == 0) return false;
            if (c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\v' && c != '\f' && c != 0x1B) control++;
        }
        if (control * 20 > sample) return false;
        out = QString::fromUtf8(bytes);
        return true;
    }

    struct CrownImportFiles {
        QStringList texts;
        QStringList problems;
    };

    // Worker thread: each file as the texts to import, a picture as the QR codes in it.
    CrownImportFiles crownImportReadFiles(const QStringList &paths) {
        CrownImportFiles result;
        for (const QString &path : paths) {
            const QString name = QFileInfo(path).fileName();
            QFile file(path);
            if (!file.open(QIODevice::ReadOnly)) {
                result.problems << QCoreApplication::translate("Crown::Ui::Importer", "«%1» could not be opened.").arg(name);
                continue;
            }
            if (file.size() > crownImportMaxFileBytes) {
                result.problems << QCoreApplication::translate("Crown::Ui::Importer", "«%1» is larger than 50 MB.").arg(name);
                continue;
            }
            const QByteArray bytes = file.readAll();
            file.close();

            QBuffer buffer;
            buffer.setData(bytes);
            buffer.open(QIODevice::ReadOnly);
            QImageReader reader(&buffer);
            reader.setDecideFormatFromContent(true);
            if (reader.canRead()) {
                const QImage image = reader.read();
                QStringList codes;
                if (!image.isNull()) {
                    for (const QString &code : QrDecoder().decode(image.convertToFormat(QImage::Format_Grayscale8))) {
                        codes << Crown::Import::Links::ToThrone(code);
                    }
                }
                if (codes.isEmpty()) {
                    result.problems << QCoreApplication::translate("Crown::Ui::Importer", "No QR code was found in «%1».").arg(name);
                    continue;
                }
                result.texts << Crown::Import::Text::ImportUnits(codes);
                continue;
            }

            QString text;
            if (!crownImportDecode(bytes, text) || text.trimmed().isEmpty()) {
                result.problems << QCoreApplication::translate("Crown::Ui::Importer", "«%1» is neither a config nor a picture with a QR code.").arg(name);
                continue;
            }
            result.texts << text.trimmed();
        }
        return result;
    }

    // A subscription group whose first download failed: removed, so adding it once more just works.
    void crownImportDropGroup(int gid) {
        if (const auto refusal = Engine::GroupService::CheckDelete(gid)) {
            LOG_WARN(QStringLiteral("crown import: the failed subscription group %1 stays: %2").arg(gid).arg(refusal->message));
            return;
        }
        if (const auto error = Engine::GroupService::Delete(gid)) {
            LOG_WARN(QStringLiteral("crown import: the failed subscription group %1 stays: %2").arg(gid).arg(error->message));
        }
    }

    // A subscription added by a link without a name of its own is named after the host; the provider's Profile-Title
    // names it better once the first download brought it (as Crown for Android does, SimpleImport.updateAutomatically).
    // A name the user gave it meanwhile (a slow first download leaves the card on «Серверы» already) stays.
    void crownImportNameByProvider(int gid, const QString &givenName) {
        const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
        if (group == nullptr || group->name != givenName) return;
        QString title = crownImportLine(group->sub_info.title).left(crownImportMaxName);
        if (!title.isEmpty() && title.back().isHighSurrogate()) title.chop(1);
        if (title.isEmpty() || title == group->name) return;
        group->name = title;
        if (const auto refusal = Engine::GroupService::Save(group)) {
            LOG_WARN(QStringLiteral("crown import: the subscription %1 keeps its name: %2").arg(gid).arg(refusal->message));
        }
    }

    // The text field of «Ввести ссылку», in the simple interface's colours (the window's style sheet strips QLineEdit).
    void crownImportStyleField(QLineEdit *field) {
        const auto &c = Crown::Ui::Colors();
        field->setStyleSheet(QStringLiteral("QLineEdit { font-size: 16px; padding: 9px 12px; border-radius: 8px; border: 1px solid %1;"
                                            " background: %2; color: %3; selection-background-color: %4; }"
                                            "QLineEdit:focus { border: 2px solid %5; padding: 8px 11px; }")
                                 .arg(c.outline.name(), c.containerLow.name(), c.onSurface.name(), c.primaryContainer.name(),
                                      c.primary.name()));
    }

}

namespace Crown::Ui {

    Importer *Importer::Of(QWidget *inWindow) {
        QWidget *window = inWindow->window();
        if (auto *existing = window->findChild<Importer *>(QString(), Qt::FindDirectChildrenOnly)) return existing;
        return new Importer(window);
    }

    Importer::Importer(QWidget *window) : QObject(window), m_window(window) {
        m_window->setAcceptDrops(true);
        m_window->installEventFilter(this);
    }

    // ---- Requests ----

    void Importer::pasteClipboard() {
        readClipboard(Origin::Clipboard);
    }

    void Importer::pasteClipboardConfirmed() {
        readClipboard(Origin::TrayClipboard);
    }

    void Importer::readClipboard(Origin origin) {
        const QString text = QGuiApplication::clipboard()->text();
        if (text.trimmed().isEmpty()) {
            notify(tr("The clipboard is empty. Copy a link first"));
            return;
        }
        // Read on purpose here: no offer of the same text when the window comes back.
        m_seen = Import::Text::Digest(text);
        importText(text, origin);
    }

    void Importer::scanScreen() {
        bool captured = false;
        // The window steps aside meanwhile, so it neither hides a code nor is taken for one.
        const QStringList codes = ScreenQr::ScanScreens(m_window, captured);
        if (!captured) {
            showMessage(tr("Could not take a screenshot"), {tr("Save the picture with the QR code and open it as a file.")});
            return;
        }
        QStringList payloads;
        for (const QString &code : codes) payloads << Import::Links::ToThrone(code);
        const QStringList units = Import::Text::ImportUnits(payloads);
        if (units.isEmpty()) {
            showMessage(tr("No QR code found"), {tr("Open the QR code so that the whole of it is on the screen, then try again.")});
            return;
        }
        for (const QString &unit : units) importText(unit, Origin::User);
    }

    void Importer::askLink() {
        auto *dialog = new InWindowDialog(m_window);
        dialog->setTitle(tr("Enter a link"));
        dialog->addParagraph(tr("A subscription or server link from your VPN service."));
        auto *label = MakeText(tr("Link"), TextRole::Label);
        auto *field = new QLineEdit;
        field->setPlaceholderText(tr("https://… or vless://…"));
        field->setAccessibleName(tr("Link"));
        crownImportStyleField(field);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, field, [field] { crownImportStyleField(field); });
        dialog->contentLayout()->addSpacing(4);
        dialog->contentLayout()->addWidget(label);
        dialog->contentLayout()->addWidget(field);
        dialog->addButton(tr("Cancel"));
        auto *add = dialog->addButton(tr("Add"), [this, field = QPointer<QLineEdit>(field)] {
            // The button runs after the dialog closed; its field is deleted with it later, not yet.
            if (field != nullptr && !field->text().trimmed().isEmpty()) importText(field->text(), Origin::User);
        }, TextButton::Style::Filled);
        connect(field, &QLineEdit::returnPressed, add, &TextButton::clicked);
        dialog->open(field);
    }

    void Importer::chooseFiles() {
        const QStringList paths = QFileDialog::getOpenFileNames(m_window, tr("Open a file"));
        if (!paths.isEmpty()) importFiles(paths, Origin::User);
    }

    void Importer::importText(const QString &text, Origin origin) {
        enqueue({text, origin});
    }

    void Importer::importFiles(const QStringList &paths, Origin origin) {
        QPointer<Importer> guard(this);
        runOnNewThread([guard, paths, origin] {
            const auto files = crownImportReadFiles(paths);
            runOnUiThread([guard, files, origin] {
                if (guard == nullptr) return;
                for (const QString &text : files.texts) guard->importText(text, origin);
                if (files.problems.isEmpty()) return;
                if (files.texts.isEmpty()) guard->showMessage(Importer::tr("Could not read the file"), files.problems);
                else guard->notify(files.problems.first());
            });
        });
    }

    // ---- The queue ----

    void Importer::enqueue(const Request &request) {
        // The busy dialog closed (Esc, or the download is past its wait): otherwise nothing shows that the request waits.
        if (m_subscribing && (m_busy == nullptr || m_busy->isHidden())) notify(tr("Waiting for the previous subscription to load"));
        m_queue << request;
        next();
    }

    void Importer::next() {
        if (m_running || m_queue.isEmpty()) return;
        m_running = true;
        const Request request = m_queue.takeFirst();
        QPointer<Importer> guard(this);
        runOnNewThread([guard, request] {
            const auto plan = Import::MakePlan(request.text);
            runOnUiThread([guard, request, plan] {
                if (guard != nullptr) guard->apply(request, plan);
            });
        });
    }

    void Importer::done() {
        m_running = false;
        QTimer::singleShot(0, this, [this] { next(); });
    }

    void Importer::apply(const Request &request, const Import::Plan &plan) {
        using Kind = Import::Plan::Kind;
        switch (plan.kind) {
            case Kind::Empty:
                if (request.origin == Origin::Clipboard || request.origin == Origin::TrayClipboard) {
                    notify(tr("The clipboard is empty. Copy a link first"));
                } else {
                    showNotRecognized();
                }
                done();
                return;
            case Kind::NotRecognized:
                showNotRecognized();
                done();
                return;
            case Kind::Route:
                // A routing profile: the classic interface imports it, after its own confirmation (RouteDeeplink passes it on).
                if (!plan.text.contains(QLatin1Char('\n')) && MW_handle_deeplink) MW_handle_deeplink(plan.text);
                else showNotRecognized();
                done();
                return;
            case Kind::Subscription:
            case Kind::Servers:
                break;
        }
        if (plan.added) {
            notify(plan.kind == Kind::Subscription ? tr("This subscription has already been added") : tr("These servers have already been added"));
            done();
            return;
        }
        if (request.origin == Origin::External || request.origin == Origin::TrayClipboard) confirm(plan, request.origin);
        else perform(plan);
    }

    void Importer::confirm(const Import::Plan &plan, Origin origin) {
        auto *dialog = new InWindowDialog(m_window);
        if (origin == Origin::TrayClipboard) {
            // The words of the clipboard offer: the user asked for the clipboard, only not from the window.
            dialog->setTitle(tr("Add from the clipboard?"));
            if (plan.kind == Import::Plan::Kind::Subscription) {
                dialog->addParagraph(tr("The clipboard holds a subscription link (%1).").arg(crownImportShortHost(Import::Text::HostOf(plan.url))));
            } else {
                dialog->addParagraph(tr("The clipboard holds %n server(s).", nullptr, plan.count));
            }
        } else if (plan.kind == Import::Plan::Kind::Subscription) {
            const QString host = crownImportShortHost(Import::Text::HostOf(plan.url));
            dialog->setTitle(tr("Add a subscription?"));
            dialog->addParagraph(plan.name.trimmed().isEmpty()
                                     ? tr("Another program asks to add a subscription from the site %1.").arg(host)
                                     : tr("Another program asks to add the subscription «%1» from the site %2.")
                                           .arg(crownImportShort(plan.name), host));
            dialog->addParagraph(tr("Add it only if you trust its source. Nothing is downloaded until you answer."));
        } else {
            dialog->setTitle(tr("Add servers?"));
            dialog->addParagraph(tr("Another program asks to add %n server(s).", nullptr, plan.count));
            dialog->addParagraph(tr("Add them only if you trust their source."));
        }
        // «Отмена» first, so it has the focus: Enter pressed for something else never adds.
        dialog->addButton(tr("Cancel"), [this] { done(); });
        dialog->addButton(tr("Add"), [this, plan] { perform(plan); }, TextButton::Style::Filled);
        // Esc or a click beside it cancels. Pushed aside by a dialog of another page, it comes back after that one.
        dialog->setDismissAction([this] { done(); });
        // Later: the other dialog is not on screen yet while this one closes for it.
        dialog->setReplacedAction([this, plan, origin] { QTimer::singleShot(0, this, [this, plan, origin] { confirm(plan, origin); }); });
        dialog->setArmDelay(crownImportArmMs);
        present(dialog);
    }

    void Importer::perform(const Import::Plan &plan) {
        if (plan.kind == Import::Plan::Kind::Subscription) subscribe(plan);
        else addServers(plan);
    }

    void Importer::subscribe(const Import::Plan &plan) {
        Engine::GroupService::NewGroup spec;
        // The name came with the link: one clean line of sane length, as everywhere it is shown later.
        QString name = crownImportLine(plan.name).left(crownImportMaxName);
        if (!name.isEmpty() && name.back().isHighSurrogate()) name.chop(1);
        // Without a name, the host as the confirmation showed it.
        spec.name = name.isEmpty() ? crownImportAsciiHost(Import::Text::HostOf(plan.url)) : name;
        spec.url = plan.url;
        int gid = -1;
        if (const auto refusal = Engine::GroupService::Add(spec, &gid)) {
            showMessage(tr("Could not add the subscription"), {refusal->message});
            done();
            return;
        }
        m_subscribing = true;
        showBusy(tr("Loading the subscription…"));

        // The queue waits for the download however long it takes: until then the group is neither "already added" to a second
        // add nor removed under it.
        auto finished = std::make_shared<bool>(false);
        QTimer::singleShot(crownImportSubscribeTimeoutMs, this, [this, finished] {
            if (*finished) return;
            LOG_WARN(QStringLiteral("crown import: the first download of a subscription takes over %1 s").arg(crownImportSubscribeTimeoutMs / 1000));
            closeBusy();
            notify(tr("The subscription is still loading. It is added once it loads"));
        });

        QPointer<Importer> guard(this);
        // Without a name of its own: the name it got here, which the provider's title replaces unless the user renamed it meanwhile.
        const QString givenName = name.isEmpty() ? spec.name : QString();
        // The first download of a new subscription: its subscription_update says "first".
        Crown::Telemetry::MarkNextTrigger(gid, QStringLiteral("first"));
        // The outcome always comes: GroupUpdater::drain() answers every queued refresh, and the download has a timeout.
        Subscription::updater()->RefreshWithOutcome(gid, Subscription::GroupUpdater::Surface::Log,
                                                    [guard, finished, gid, givenName](const Subscription::UpdateOutcome &outcome) {
            runOnUiThread([guard, finished, gid, givenName, outcome] {
                *finished = true;
                const bool loaded = outcome.ok();
                if (!loaded) crownImportDropGroup(gid);
                if (loaded && !givenName.isEmpty()) crownImportNameByProvider(gid, givenName);
                if (guard == nullptr) return;
                guard->m_subscribing = false;
                guard->closeBusy();
                // The first subscription gets its summary (#43): what it holds and what Crown turned on for it.
                InWindowDialog *summary = nullptr;
                if (loaded && SubscriptionDialogs::OnlySubscription(gid)) summary = SubscriptionDialogs::Summary(guard->m_window, gid);
                if (summary != nullptr) {
                    guard->present(summary);
                } else if (loaded) {
                    guard->notify(Importer::tr("Subscription added: %n server(s)", nullptr, outcome.added + outcome.updated + outcome.kept));
                } else {
                    QStringList paragraphs{Importer::tr("The subscription did not load, so nothing was added. Check the link and the "
                                                        "internet connection, then try again.")};
                    if (!outcome.error.trimmed().isEmpty()) paragraphs << outcome.error.trimmed();
                    guard->showMessage(Importer::tr("Could not add the subscription"), paragraphs);
                }
                guard->done();
            });
        });
    }

    void Importer::addServers(const Import::Plan &plan) {
        int gid = Import::MyServersGroup();
        if (gid < 0) {
            Engine::GroupService::NewGroup spec;
            spec.name = tr("My servers");
            if (const auto refusal = Engine::GroupService::Add(spec, &gid)) {
                showMessage(tr("Could not add the servers"), {refusal->message});
                done();
                return;
            }
        }
        QPointer<Importer> guard(this);
        // Either a refusal comes back here, or the import is queued and its callback runs on the main thread
        // (ImportService.h), so done() is reached on every path.
        const auto refusal = Engine::ImportService::Import({Engine::ImportService::Source::Text, plan.text, gid},
                                                           [guard](const Subscription::UpdateOutcome &outcome) {
            if (guard == nullptr) return;
            const int added = static_cast<int>(outcome.addedIds.size());
            if (outcome.ok() && added > 0) {
                guard->notify(Importer::tr("Added %n server(s)", nullptr, added));
            } else {
                QStringList paragraphs{Importer::tr("Nothing was added.")};
                if (!outcome.error.trimmed().isEmpty()) paragraphs << outcome.error.trimmed();
                guard->showMessage(Importer::tr("Could not add the servers"), paragraphs);
            }
            guard->done();
        });
        if (refusal) {
            showMessage(tr("Could not add the servers"), {refusal->message});
            done();
        }
    }

    // ---- The clipboard offer: onboarding only (#174) ----

    void Importer::scheduleClipboardCheck() {
        if (m_checkScheduled || !crownImportOnboarding()) return;
        m_checkScheduled = true;
        // After the window settled: a click through a passing activation does not get a dialog under the cursor.
        QTimer::singleShot(400, this, [this] {
            m_checkScheduled = false;
            checkClipboard();
        });
    }

    void Importer::checkClipboard() {
        if (m_running || !m_queue.isEmpty() || !m_pending.isEmpty() || dialogOpen() || !m_window->isActiveWindow() || !SimpleActive()) return;
        // Asked again after the wait: a server may have come meanwhile. Outside onboarding the clipboard is not even read.
        if (!crownImportOnboarding()) return;
        const QString text = QGuiApplication::clipboard()->text();
        if (text.trimmed().isEmpty() || text.size() > crownImportMaxOfferChars) return;
        const QString digest = Import::Text::Digest(text);
        if (digest == m_seen) return;
        m_seen = digest;
        if (CrownSettings::instance()->stringValue(crownImportClipboardSeenKey, {}) == digest) return;
        QPointer<Importer> guard(this);
        runOnNewThread([guard, text, digest] {
            const auto plan = Import::MakePlan(text);
            runOnUiThread([guard, text, digest, plan] {
                if (guard != nullptr) guard->offer(text, digest, plan);
            });
        });
    }

    void Importer::offer(const QString &text, const QString &digest, const Import::Plan &plan) {
        const bool addable = (plan.kind == Import::Plan::Kind::Subscription || plan.kind == Import::Plan::Kind::Servers) && !plan.added;
        if (!addable || !crownImportOnboarding()) return;
        const QString fingerprint = Import::Text::Fingerprint(text);
        if (crownImportDeclined(fingerprint)) return;
        if (m_running || !m_queue.isEmpty() || !m_pending.isEmpty() || dialogOpen()) {
            // Busy meanwhile: offered at a later activation instead.
            if (m_seen == digest) m_seen.clear();
            return;
        }
        CrownSettings::instance()->setValue(crownImportClipboardSeenKey, digest);
        auto *dialog = new InWindowDialog(m_window);
        dialog->setTitle(tr("Add from the clipboard?"));
        if (plan.kind == Import::Plan::Kind::Subscription) {
            dialog->addParagraph(tr("The clipboard holds a subscription link (%1).").arg(crownImportShortHost(Import::Text::HostOf(plan.url))));
        } else {
            dialog->addParagraph(tr("The clipboard holds %n server(s).", nullptr, plan.count));
        }
        dialog->addButton(tr("Not now"), [fingerprint] { crownImportDecline(fingerprint); });
        dialog->addButton(tr("Add"), [this, text] { importText(text, Origin::Clipboard); }, TextButton::Style::Filled);
        // Esc or a click beside it is «Не сейчас». Pushed aside by another dialog, it was not answered: offered again later.
        dialog->setDismissAction([fingerprint] { crownImportDecline(fingerprint); });
        dialog->setReplacedAction([this, digest] {
            if (m_seen == digest) m_seen.clear();
            CrownSettings::instance()->setValue(crownImportClipboardSeenKey, QString());
        });
        dialog->setArmDelay(crownImportArmMs);
        present(dialog);
    }

    // ---- The window ----

    bool Importer::eventFilter(QObject *watched, QEvent *event) {
        if (watched != m_window) return QObject::eventFilter(watched, event);
        switch (event->type()) {
            case QEvent::WindowActivate:
                scheduleClipboardCheck();
                break;
            case QEvent::DragEnter:
            case QEvent::DragMove: {
                auto *drag = static_cast<QDropEvent *>(event);
                const QMimeData *mime = drag->mimeData();
                const QList<QUrl> urls = mime->hasUrls() ? mime->urls() : QList<QUrl>{};
                const bool files = std::any_of(urls.cbegin(), urls.cend(), [](const QUrl &url) { return url.isLocalFile(); });
                if (files || mime->hasText()) {
                    drag->acceptProposedAction();
                    return true;
                }
                break;
            }
            case QEvent::Drop: {
                auto *drop = static_cast<QDropEvent *>(event);
                const QMimeData *mime = drop->mimeData();
                QStringList paths;
                if (mime->hasUrls()) {
                    for (const QUrl &url : mime->urls()) {
                        if (url.isLocalFile()) paths << url.toLocalFile();
                    }
                }
                if (!paths.isEmpty()) importFiles(paths, Origin::User);
                else if (mime->hasText()) importText(mime->text(), Origin::User);
                else break;
                drop->acceptProposedAction();
                return true;
            }
            default:
                break;
        }
        return QObject::eventFilter(watched, event);
    }

    bool Importer::dialogOpen() const {
        const auto dialogs = m_window->findChildren<InWindowDialog *>(QString(), Qt::FindDirectChildrenOnly);
        // Not hidden rather than visible: while the window is in the tray its dialogs are open all the same (as open() sees them).
        return std::any_of(dialogs.cbegin(), dialogs.cend(), [](const InWindowDialog *d) { return !d->isHidden(); });
    }

    void Importer::present(InWindowDialog *dialog) {
        m_pending << dialog;
        showPending();
    }

    void Importer::showPending() {
        m_pending.removeIf([](const QPointer<InWindowDialog> &pending) { return pending == nullptr; });
        if (m_pending.isEmpty()) return;
        const auto dialogs = m_window->findChildren<InWindowDialog *>(QString(), Qt::FindDirectChildrenOnly);
        for (auto *open : dialogs) {
            if (open->isHidden()) continue;
            // Queued: the closed dialog is hidden by then.
            connect(open, &InWindowDialog::closed, this, &Importer::showPending,
                    static_cast<Qt::ConnectionType>(Qt::QueuedConnection | Qt::SingleShotConnection));
            return;
        }
        m_pending.takeFirst()->open();
    }

    void Importer::showBusy(const QString &text) {
        closeBusy();
        auto *dialog = new InWindowDialog(m_window);
        dialog->setTitle(text);
        dialog->addParagraph(tr("This can take up to two minutes."));
        m_busy = dialog;
        present(dialog);
    }

    void Importer::closeBusy() {
        if (m_busy == nullptr) return;
        // Maybe still waiting for its turn: it must not open after this.
        m_pending.removeIf([this](const QPointer<InWindowDialog> &pending) { return pending == m_busy; });
        m_busy->dismiss();
        m_busy = nullptr;
        showPending();
    }

    void Importer::showMessage(const QString &title, const QStringList &paragraphs) {
        auto *dialog = new InWindowDialog(m_window);
        dialog->setTitle(title);
        for (const QString &paragraph : paragraphs) dialog->addParagraph(paragraph);
        dialog->addButton(tr("OK"));
        present(dialog);
    }

    void Importer::showNotRecognized() {
        showMessage(tr("This is not a VPN service link"),
                    {tr("It does not look like a link from a VPN service, so nothing was added. Copy the subscription or server "
                        "link your VPN service gave you.")});
    }

    void Importer::notify(const QString &text) {
        Snackbar::Show(m_window, text);
    }

    // ---- Hooks ----

    std::optional<QString> RouteDeeplink(const QString &url) {
        const auto link = Import::Links::ViewLink(url);
        if (!link) {
            // Not the link itself: it may carry a subscription token.
            LOG_WARN(QStringLiteral("crown import: dropped a link with a line break"));
            return std::nullopt;
        }
        auto *window = Window();
        if (window == nullptr || !SimpleActive()) {
            // throne:// reaches the classic interface as before. It asks before a subscription or a routing profile, but
            // adds throne://add servers without a question, so a crown:// link reaches it only for the commands it confirms.
            if (!url.trimmed().startsWith(QLatin1String("crown://"), Qt::CaseInsensitive)) return *link;
            const QString command = QUrl(*link).host();
            if (command == QLatin1String("addsub") || command == QLatin1String("route") || command == QLatin1String("remoteroute")) {
                return *link;
            }
            LOG_WARN(QStringLiteral("crown import: a crown:// link was not handed to the classic interface: it would add without a question"));
            MW_show_log(QCoreApplication::translate("Crown::Ui::Importer",
                                                    "A crown:// link was ignored: servers from crown:// links are added in the simple interface, "
                                                    "after a confirmation."));
            return std::nullopt;
        }
        if (Import::Text::KindOf(*link) == Import::Text::Kind::RouteLink) return *link;
        ActivateWindow(window);
        Importer::Of(window)->importText(*link, Importer::Origin::External);
        return std::nullopt;
    }

    bool TakeLaunchFiles(const QStringList &paths) {
        auto *window = Window();
        if (window == nullptr || !SimpleActive()) return false;
        if (paths.isEmpty()) return true;
        ActivateWindow(window);
        Importer::Of(window)->importFiles(paths, Importer::Origin::External);
        return true;
    }

}
