#include "src/crown/ui/routing/RoutingDialogs.h"

#include <memory>

#include <QDateTime>
#include <QDir>
#include <QFileInfo>
#include <QHBoxLayout>
#include <QLabel>
#include <QLocale>
#include <QPainter>
#include <QPointer>
#include <QScrollArea>
#include <QSettings>
#include <QTimer>
#include <QUrl>
#include <QVBoxLayout>

#include "include/api/RPC.h"
#include "include/configs/ProcessRules.h"
#include "include/database/DatabaseManager.h"
#include "include/database/TrafficStatsRepo.h"
#include "include/global/Utils.hpp"
#include "include/ui/utils/NativeFileDialog.h"
#include "include/ui/utils/ProcessIcon.h"
#ifdef Q_OS_WIN
#include <windows.h>

#include "include/sys/windows/guihelper.h"
#endif
#include "src/crown/routing/RoutingSettings.h"
#include "src/crown/routing/RuleInput.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/Switch.h"
#include "src/crown/ui/widgets/TextField.h"

namespace {

    using Crown::Routing::Direction;
    using Crown::Routing::ProgramEntry;
    using Crown::Routing::RoutingSettings;
    using Crown::Ui::RoutingDialogs;

    struct CrownPickerSnapshot {
        QList<ProgramEntry> programs;
        QString problem;
    };

    // Off the UI thread: what the core sees connecting and running, and what the traffic statistics remember.
    CrownPickerSnapshot crownCollectPrograms() {
        Crown::Routing::ProgramCollector collector;
        CrownPickerSnapshot snapshot;
        if (API::defaultClient == nullptr || !API::defaultClient->IsConnected()) {
            snapshot.problem = RoutingDialogs::tr("Crown's core is not running, so only programs seen before are listed.");
        } else {
            const qint64 now = QDateTime::currentSecsSinceEpoch();
            const auto connections = API::defaultClient->QueryConnections();
            const auto add = [&collector](const libcore::ConnectionMetaData &conn, bool live, qint64 seen) {
                collector.addConnection(QString::fromStdString(conn.process.value_or("")), QString::fromStdString(conn.process_path.value_or("")),
                                        live, seen);
            };
            for (const auto &conn : connections.active) add(conn, true, now);
            for (const auto &conn : connections.closed) add(conn, false, conn.closed_at.value_or(0) / 1000);
            bool rpcOK = false;
            const auto reply = API::defaultClient->ListProcesses(&rpcOK);
            if (rpcOK) {
                for (const auto &process : reply.processes) {
                    collector.addProcess(QString::fromStdString(process.name.value_or("")), QString::fromStdString(process.path.value_or("")));
                }
            } else {
                snapshot.problem = RoutingDialogs::tr("The core did not answer, so running programs are not listed.");
            }
        }
        // The bytes through the VPN since Crown started, closed connections included (ConnectionLister counts them).
        for (const auto &program : Crown::Routing::VpnTraffic::Snapshot()) collector.addVpnBytes(program.name, program.path, program.bytes);
        if (Configs::dataManager != nullptr && Configs::dataManager->trafficStatsRepo != nullptr) {
            for (const auto &row : Configs::dataManager->trafficStatsRepo->GetAllAppMeta()) {
                collector.addSeen(row.process_name, row.last_path, row.last_seen);
            }
        }

        const QString own = QDir::toNativeSeparators(QCoreApplication::applicationDirPath()) + QDir::separator();
        QStringList names, paths;
        for (const auto &program : collector.ranked()) {
            names << program.name;
            paths << program.path;
            // Crown and its core; system programs that never went online (svchost and the like run by the dozen).
            if (program.path.startsWith(own, Qt::CaseInsensitive)) continue;
            const bool online = program.vpnBytes > 0 || program.connectedNow || program.lastSeen > 0;
            if (!online && Configs::ProcessRules::IsSystemProgram(program.path)) continue;
            // A path no rule can be written for (control or format characters, a relative path): nothing to choose.
            if (!Crown::Routing::IsProgramPath(program.path)) continue;
            snapshot.programs << program;
        }
        // The core's spelling of each path, for RoutingSettings::addProgram (ProcessRules::KnownSpelling).
        Configs::ProcessRules::Learn(names, paths);
        return snapshot;
    }

    QString crownSize(qint64 bytes) {
        const QLocale locale;
        const auto number = [&locale](double value) { return locale.toString(value, 'f', value < 10 ? 1 : 0); };
        if (bytes < 1024) return RoutingDialogs::tr("%1 B").arg(bytes);
        double value = bytes / 1024.0;
        if (value < 1024) return RoutingDialogs::tr("%1 KB").arg(number(value));
        value /= 1024;
        if (value < 1024) return RoutingDialogs::tr("%1 MB").arg(number(value));
        return RoutingDialogs::tr("%1 GB").arg(number(value / 1024));
    }

    // The path a program rule takes for a file chosen in «Выбрать файл…»: the final path, as the core reports it.
    // A macOS app bundle runs the program its Info.plist names (as ProcessPicker's processPickerCanonical).
    QString crownChosenPath(QString file) {
#ifdef Q_OS_MACOS
        if (file.endsWith(QStringLiteral(".app"), Qt::CaseInsensitive) && QFileInfo(file).isDir()) {
            const QSettings info(file + QStringLiteral("/Contents/Info.plist"), QSettings::NativeFormat);
            const QString executable = info.value(QStringLiteral("CFBundleExecutable")).toString();
            if (!executable.isEmpty()) file += QStringLiteral("/Contents/MacOS/") + executable;
        }
#endif
#ifdef Q_OS_WIN
        if (const QString final = Windows_FinalPath(file); !final.isEmpty()) return final;
        return QDir::toNativeSeparators(QFileInfo(file).absoluteFilePath());
#else
        const QFileInfo info(file);
        const QString canonical = info.canonicalFilePath();
        return canonical.isEmpty() ? info.absoluteFilePath() : canonical;
#endif
    }

    // A program of the list (the mockup's .mrow): its icon, name, path, and how much of it goes through the VPN.
    class CrownProgramRow : public Crown::Ui::Pressable {
    public:
        CrownProgramRow(const ProgramEntry &program, QWidget *parent)
            : Pressable(parent), m_program(program), m_iconPath(RoutingDialogs::IsNetworkPath(program.path) ? QString() : program.path) {
            using Crown::Ui::MakeText;
            using Crown::Ui::TextRole;
            auto *row = new QHBoxLayout(this);
            // The icon is painted in the left margin.
            row->setContentsMargins(58, 10, 14, 10);
            row->setSpacing(12);
            auto *texts = new QVBoxLayout;
            texts->setSpacing(1);
            // The texts wrap into whatever width the value leaves them: they never widen the row past the list, whose
            // horizontal overflow is cut off (the value was cut to «216 M» in the VM).
            const auto addText = [this, texts](const QString &text, TextRole role) {
                auto *label = MakeText(text, role, this);
                auto policy = label->sizePolicy();
                policy.setHorizontalPolicy(QSizePolicy::Ignored);
                label->setSizePolicy(policy);
                texts->addWidget(label);
            };
            const QString title = Crown::Routing::ProgramTitle(program.path);
            addText(title, TextRole::Title);
            addText(RoutingDialogs::Breakable(program.path), TextRole::Path);
            if (!RoutingSettings::CoveredFolder(program.path).isEmpty()) {
                addText(RoutingDialogs::tr("Its folder changes with updates, so the rule covers the program's whole folder"), TextRole::Sub);
            }
            row->addLayout(texts, 1);
            QStringList value;
            if (program.vpnBytes > 0) value << RoutingDialogs::tr("%1 through VPN").arg(crownSize(program.vpnBytes));
            if (program.running) value << RoutingDialogs::tr("Running");
            if (!value.isEmpty()) {
                auto *label = MakeText(value.join(u'\n'), TextRole::Label, this);
                label->setWordWrap(false);
                label->setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Preferred);
                label->setAlignment(Qt::AlignRight | Qt::AlignVCenter);
                row->addWidget(label, 0, Qt::AlignVCenter);
            }
            setAccessibleName(title);
            setAccessibleDescription(program.path);
            setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Minimum);
        }

        const ProgramEntry &program() const { return m_program; }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Crown::Ui::Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(Qt::NoPen);
            p.setBrush(isHovered() || isPressed() ? c.container : c.containerLow);
            p.drawRoundedRect(QRectF(rect()), 12, 12);
            // The icon is read when the row is first painted: a list of hundreds of programs opens without waiting for them.
            const QRect icon(16, (height() - 28) / 2, 28, 28);
            ProcessIcon::ForPath(m_iconPath).paint(&p, icon);
            if (isKeyboardFocused()) {
                p.setPen(QPen(c.primary, 2));
                p.setBrush(Qt::NoBrush);
                p.drawRoundedRect(QRectF(rect()).adjusted(1, 1, -1, -1), 11, 11);
            }
        }

    private:
        ProgramEntry m_program;
        // Empty for a network path: the generic icon.
        QString m_iconPath;
    };

    // The scrolling list inside the dialog: as tall as its rows, between 120 and 340 px, so the dialog fits the window.
    class CrownPickerList : public QScrollArea {
    public:
        explicit CrownPickerList(QWidget *parent) : QScrollArea(parent) {
            setWidgetResizable(true);
            setFrameShape(QFrame::NoFrame);
            setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
            viewport()->setAutoFillBackground(false);
        }

        QSize sizeHint() const override {
            const int rows = widget() != nullptr ? widget()->sizeHint().height() : 0;
            return {QScrollArea::sizeHint().width(), qBound(120, rows + 2, 340)};
        }

        QSize minimumSizeHint() const override { return {120, 120}; }
    };

    void crownApplyProgram(const QPointer<QWidget> &window, const std::optional<Crown::Routing::OwnRule> &fix, Direction direction,
                           const QString &path) {
        QString error;
        if (fix.has_value()) {
            const bool stored = RoutingSettings::instance()->replaceProgram(*fix, path, &error);
            RoutingDialogs::Report(window, stored, error, RoutingDialogs::tr("Rule updated: %1").arg(Crown::Routing::ProgramTitle(path)));
            return;
        }
        const bool stored = RoutingSettings::instance()->addProgram(path, direction, &error);
        RoutingDialogs::Report(window, stored, error,
                               RoutingDialogs::tr("%1: %2").arg(Crown::Routing::ProgramTitle(path), RoutingDialogs::DirectionText(direction)));
    }

    Crown::Ui::SegmentedButton *crownDirectionSwitch(QWidget *parent, const QString &name, Direction current) {
        auto *button = new Crown::Ui::SegmentedButton(parent);
        button->setAccessibleName(name);
        button->addOption(Crown::Routing::DirectionKey(Direction::Direct), RoutingDialogs::tr("Direct"));
        button->addOption(Crown::Routing::DirectionKey(Direction::Vpn), RoutingDialogs::tr("Through VPN"));
        button->setCurrent(Crown::Routing::DirectionKey(current));
        return button;
    }

} // namespace

namespace Crown::Ui {

    QString RoutingDialogs::DirectionText(Routing::Direction direction) {
        return direction == Routing::Direction::Direct ? tr("direct") : tr("through VPN");
    }

    SegmentedButton *RoutingDialogs::DirectionSwitch(QWidget *parent, const QString &name, Routing::Direction current) {
        return crownDirectionSwitch(parent, name, current);
    }

    bool RoutingDialogs::IsNetworkPath(const QString &path) {
        if (path.startsWith(QLatin1String("\\\\")) || path.startsWith(QLatin1String("//"))) return true;
#ifdef Q_OS_WIN
        if (path.size() >= 3 && path[1] == u':') return GetDriveTypeW(reinterpret_cast<LPCWSTR>(path.left(3).utf16())) == DRIVE_REMOTE;
#endif
        return false;
    }

    QString RoutingDialogs::Breakable(const QString &path) {
        QString out;
        out.reserve(path.size() + path.size() / 8);
        for (const QChar c : path) {
            out += c;
            if (c == u'\\' || c == u'/') out += QChar(0x200B);
        }
        return out;
    }

    void RoutingDialogs::Report(QWidget *inWindow, bool stored, const QString &error, const QString &done) {
        if (inWindow == nullptr) return;
        if (!error.isEmpty()) Snackbar::Show(inWindow, error);
        else if (stored && !done.isEmpty()) Snackbar::Show(inWindow, done);
    }

    void RoutingDialogs::AddProgram(QWidget *inWindow) {
        openPicker(inWindow, nullptr);
    }

    void RoutingDialogs::ChooseAgain(QWidget *inWindow, const Routing::OwnRule &rule) {
        openPicker(inWindow, &rule);
    }

    void RoutingDialogs::openPicker(QWidget *inWindow, const Routing::OwnRule *fixRule) {
        const std::optional<Routing::OwnRule> fix = fixRule != nullptr ? std::optional(*fixRule) : std::nullopt;
        const QPointer<QWidget> window = inWindow->window();
        auto direction = std::make_shared<Direction>(Direction::Direct);

        auto *dialog = new InWindowDialog(inWindow);
        dialog->setMaxWidth(620);
        dialog->setTitle(fix.has_value() ? tr("Where is «%1» now?").arg(Routing::ProgramTitle(fix->value)) : tr("Add a program"));
        dialog->addParagraph(tr("Running programs and those that went online while Crown was on. Those that send the most through the "
                                "VPN are on top."));
        if (!fix.has_value()) {
            auto *switcher = crownDirectionSwitch(dialog, tr("Where the program goes"), *direction);
            QObject::connect(switcher, &SegmentedButton::currentChanged, dialog, [direction](const QString &key) {
                *direction = Routing::ParseDirection(key).value_or(Direction::Direct);
            });
            dialog->contentLayout()->addWidget(switcher, 0, Qt::AlignLeft);
        }
        auto *search = new TextField({}, dialog);
        search->setPlaceholderText(tr("Name or file name"));
        search->setAccessibleName(tr("Search"));
        search->setMinimumWidth(0);
        dialog->contentLayout()->addWidget(search);
        auto *status = MakeText(tr("Looking for programs…"), TextRole::Sub, dialog);
        dialog->contentLayout()->addWidget(status);

        auto *list = new CrownPickerList(dialog);
        auto *body = new QWidget(list);
        auto *rows = new QVBoxLayout(body);
        rows->setContentsMargins(0, 0, 0, 0);
        rows->setSpacing(2);
        rows->addStretch(1);
        list->setWidget(body);
        dialog->contentLayout()->addWidget(list, 1);

        // Why the list may be short (the core is not running), kept above the search result.
        auto problem = std::make_shared<QString>();
        // Until the programs come, the status says «Ищем программы…».
        auto loaded = std::make_shared<bool>(false);
        const auto filter = [search, status, body, list, problem, loaded] {
            if (!*loaded) return;
            int shown = 0, total = 0;
            // The rows are the body's only Pressable children (CrownProgramRow has no Q_OBJECT of its own).
            for (auto *child : body->findChildren<Pressable *>(QString(), Qt::FindDirectChildrenOnly)) {
                auto *row = static_cast<CrownProgramRow *>(child);
                const bool match = Routing::MatchesProgram(row->program(), search->text());
                row->setVisible(match);
                ++total;
                if (match) ++shown;
            }
            QStringList notes;
            if (!problem->isEmpty()) notes << *problem;
            if (total == 0) notes << tr("No programs yet. Choose the program's file.");
            else if (shown == 0) notes << tr("Nothing found. A program not in the list can be chosen as a file.");
            status->setText(notes.join(u'\n'));
            status->setVisible(!notes.isEmpty());
            list->updateGeometry();
        };
        QObject::connect(search, &QLineEdit::textChanged, dialog, filter);

        dialog->addButton(tr("Choose a file…"), [window, fix, direction] {
            // After the dialog is gone: the system's file dialog is modal.
            QTimer::singleShot(0, window, [window, fix, direction] {
                if (window == nullptr) return;
#ifdef Q_OS_WIN
                const QString filter = tr("Programs (*.exe)");
#else
                const QString filter;
#endif
                const QString file = NativeFileDialog::getOpenFileName(window, tr("Choose a program"), {}, filter);
                if (file.isEmpty() || window == nullptr) return;
                crownApplyProgram(window, fix, *direction, crownChosenPath(file));
            });
        });
        dialog->addButton(tr("Cancel"));

        const QPointer<InWindowDialog> alive = dialog;
        runOnNewThread([alive, window, fix, direction, rows, body, problem, loaded, filter] {
            auto snapshot = crownCollectPrograms();
            runOnUiThread([alive, window, fix, direction, rows, body, problem, loaded, filter, snapshot = std::move(snapshot)] {
                if (alive == nullptr) return;
                for (const auto &program : snapshot.programs) {
                    // The statistics still know the missing file: offering it again would fix nothing.
                    if (fix.has_value() && program.path.compare(fix->value, Qt::CaseInsensitive) == 0) continue;
                    auto *row = new CrownProgramRow(program, body);
                    rows->insertWidget(rows->count() - 1, row);
                    QObject::connect(row, &Pressable::clicked, alive, [alive, window, fix, direction, path = program.path] {
                        if (alive != nullptr) alive->dismiss();
                        crownApplyProgram(window, fix, *direction, path);
                    });
                }
                *problem = snapshot.problem;
                *loaded = true;
                filter();
            });
        });
        dialog->open(search);
    }

    void RoutingDialogs::AddSite(QWidget *inWindow) {
        const QPointer<QWidget> window = inWindow->window();
        auto direction = std::make_shared<Direction>(Direction::Direct);
        auto *dialog = new InWindowDialog(inWindow);
        dialog->setTitle(tr("Add a site"));
        dialog->addParagraph(tr("The rule covers the site and all its subdomains."));
        auto *switcher = crownDirectionSwitch(dialog, tr("Where the site goes"), *direction);
        QObject::connect(switcher, &SegmentedButton::currentChanged, dialog, [direction](const QString &key) {
            *direction = Routing::ParseDirection(key).value_or(Direction::Direct);
        });
        dialog->contentLayout()->addWidget(switcher, 0, Qt::AlignLeft);
        auto *field = new TextField({}, dialog);
        field->setPlaceholderText(QStringLiteral("example.com"));
        field->setAccessibleName(tr("Site"));
        field->setMinimumWidth(0);
        field->setMaxLength(2048);
        dialog->contentLayout()->addWidget(field);
        auto *problem = MakeText({}, TextRole::Error, dialog);
        problem->hide();
        dialog->contentLayout()->addWidget(problem);
        QObject::connect(field, &QLineEdit::textChanged, problem, &QWidget::hide);

        dialog->addButton(tr("Cancel"));
        auto *add = dialog->addCheckedButton(tr("Add"), [window, direction, field, problem] {
            const QString site = Routing::SiteFromText(field->text());
            QString error;
            const bool stored = !site.isEmpty() && RoutingSettings::instance()->addDomain(site, *direction, &error);
            if (!stored) {
                problem->setText(site.isEmpty() ? tr("This does not look like a site's address. Example: example.com") : error);
                problem->show();
                field->setFocus(Qt::OtherFocusReason);
                return false;
            }
            Report(window, stored, error, tr("%1: %2").arg(QUrl::fromAce(site.toLatin1()), DirectionText(*direction)));
            return true;
        });
        QObject::connect(field, &QLineEdit::returnPressed, add, &Pressable::clicked);
        dialog->open(field);
    }

}
