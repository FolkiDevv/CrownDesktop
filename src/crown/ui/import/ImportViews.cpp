#include "src/crown/ui/import/ImportViews.h"

#include <functional>

#include <QGridLayout>
#include <QImage>
#include <QLabel>
#include <QPainter>
#include <QResizeEvent>
#include <QTimer>
#include <QVBoxLayout>

#include "include/database/DatabaseManager.h"
#include "include/database/ProfilesRepo.h"
#include "include/engine/EngineEvents.h"
#include "src/crown/ui/import/Importer.h"
#include "src/crown/ui/pages/HomePage.h"
#include "src/crown/ui/pages/Page.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Card.h"
#include "src/crown/ui/widgets/Icons.h"
#include "src/crown/ui/widgets/Pressable.h"

namespace {

    using Crown::Ui::Importer;

    struct CrownAddWay {
        QString icon;
        QString title;
        QString subtitle;
        std::function<void(Importer *)> run;
    };

    // The mockup's ADD table, in its order.
    QList<CrownAddWay> crownAddWays() {
        // Marked here, translated below: lupdate does not see through a helper's argument.
        static const char *const texts[][2] = {
            {QT_TRANSLATE_NOOP("Crown::Ui::AddWays", "Paste from the clipboard"),
             QT_TRANSLATE_NOOP("Crown::Ui::AddWays", "A copied subscription or server link")},
            {QT_TRANSLATE_NOOP("Crown::Ui::AddWays", "QR code on the screen"),
             QT_TRANSLATE_NOOP("Crown::Ui::AddWays", "Finds a QR code on the screen or in a picture")},
            {QT_TRANSLATE_NOOP("Crown::Ui::AddWays", "Enter a link"), QT_TRANSLATE_NOOP("Crown::Ui::AddWays", "Type or paste it yourself")},
            {QT_TRANSLATE_NOOP("Crown::Ui::AddWays", "Open a file"),
             QT_TRANSLATE_NOOP("Crown::Ui::AddWays", "A config, a WireGuard .conf or a picture with a QR code")},
        };
        const auto text = [](int way, int part) { return QCoreApplication::translate("Crown::Ui::AddWays", texts[way][part]); };
        return {
            {QStringLiteral("clip"), text(0, 0), text(0, 1), [](Importer *importer) { importer->pasteClipboard(); }},
            {QStringLiteral("qr"), text(1, 0), text(1, 1), [](Importer *importer) { importer->scanScreen(); }},
            {QStringLiteral("link"), text(2, 0), text(2, 1), [](Importer *importer) { importer->askLink(); }},
            {QStringLiteral("file"), text(3, 0), text(3, 1), [](Importer *importer) { importer->chooseFiles(); }},
        };
    }

    Crown::Ui::Card *crownAddTile(const CrownAddWay &way, QWidget *parent) {
        auto *tile = new Crown::Ui::Card(parent);
        tile->setRadius(16);
        tile->setContent(way.icon, {}, way.title, way.subtitle, false);
        const auto run = way.run;
        QObject::connect(tile, &Crown::Ui::Card::clicked, tile, [tile, run] { run(Importer::Of(tile)); });
        return tile;
    }

    // The welcome tiles: two columns, one when the column gets narrow (the mockup's .addgrid).
    class CrownAddGrid : public QWidget {
    public:
        explicit CrownAddGrid(QWidget *parent) : QWidget(parent), m_grid(new QGridLayout(this)) {
            m_grid->setContentsMargins(0, 0, 0, 0);
            m_grid->setSpacing(10);
            for (const auto &way : crownAddWays()) m_tiles << crownAddTile(way, this);
            place(false);
        }

    protected:
        void resizeEvent(QResizeEvent *event) override {
            QWidget::resizeEvent(event);
            place(event->size().width() < 520);
        }

    private:
        void place(bool single) {
            if (single == m_single && m_grid->count() > 0) return;
            m_single = single;
            for (auto *tile : m_tiles) m_grid->removeWidget(tile);
            for (int i = 0; i < m_tiles.size(); i++) {
                if (single) m_grid->addWidget(m_tiles[i], i, 0);
                else m_grid->addWidget(m_tiles[i], i / 2, i % 2);
            }
            m_grid->setColumnStretch(0, 1);
            m_grid->setColumnStretch(1, single ? 0 : 1);
        }

        QGridLayout *m_grid;
        QList<QWidget *> m_tiles;
        bool m_single = false;
    };

    // Crown's own app icon (res/crown/Crown.png, made from Crown Android's in #4) above «Добро пожаловать»: the mockup's
    // square there stands for it.
    class CrownWelcomeMark : public QWidget {
    public:
        explicit CrownWelcomeMark(QWidget *parent) : QWidget(parent) {
            setFixedSize(72, 72);
        }

    protected:
        void paintEvent(QPaintEvent *) override {
            const qreal ratio = devicePixelRatioF();
            if (m_icon.isNull() || m_icon.devicePixelRatio() != ratio) {
                // Scaled once per screen density: a 512 px picture drawn straight at 72 px comes out jagged.
                m_icon = QImage(QStringLiteral(":/Throne/Crown.png"))
                             .scaled(QSize(72, 72) * ratio, Qt::KeepAspectRatio, Qt::SmoothTransformation);
                m_icon.setDevicePixelRatio(ratio);
            }
            QPainter p(this);
            p.drawImage(QPointF(0, 0), m_icon);
        }

    private:
        QImage m_icon;
    };

    // «Где взять ссылку?»: an outlined box (the mockup's .whereis).
    class CrownWhereIs : public QWidget {
    public:
        explicit CrownWhereIs(QWidget *parent) : QWidget(parent) {
            auto *layout = new QVBoxLayout(this);
            layout->setContentsMargins(16, 14, 16, 14);
            layout->setSpacing(4);
            layout->addWidget(Crown::Ui::MakeText(QCoreApplication::translate("Crown::Ui::WelcomePane", "Where do I get a link?"),
                                                  Crown::Ui::TextRole::Title, this));
            layout->addWidget(Crown::Ui::MakeText(
                QCoreApplication::translate("Crown::Ui::WelcomePane",
                                            "Your VPN service gives it after you sign up or pay: in your account on its website, in a "
                                            "Telegram bot or in an email. Copy it, and the app will offer to add it. A file or a "
                                            "picture with a QR code can be dragged into this window."),
                Crown::Ui::TextRole::Sub, this));
            QObject::connect(Crown::Ui::SimpleTheme::instance(), &Crown::Ui::SimpleTheme::changed, this, [this] { update(); });
        }

    protected:
        void paintEvent(QPaintEvent *) override {
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(QPen(Crown::Ui::Colors().outlineVariant, 1));
            p.setBrush(Qt::NoBrush);
            p.drawRoundedRect(QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5), 16, 16);
        }
    };

}

namespace Crown::Ui {

    void FillAddPage(Page *page) {
        // The window's importer watches it for the clipboard offer and dropped files from the start.
        Importer::Of(page);
        auto *column = page->column();
        column->addWidget(MakeText(QCoreApplication::translate("Crown::Ui::AddPage",
                                                               "The format is detected by itself: a subscription, a server link "
                                                               "or a config."),
                                   TextRole::Sub, page));
        auto *list = new QWidget(page);
        auto *listLayout = new QVBoxLayout(list);
        listLayout->setContentsMargins(0, 6, 0, 6);
        listLayout->setSpacing(8);
        for (const auto &way : crownAddWays()) listLayout->addWidget(crownAddTile(way, list));
        column->addWidget(list);
        column->addWidget(MakeText(QCoreApplication::translate("Crown::Ui::AddPage",
                                                               "You can also drag a file or a picture with a QR code into this window."),
                                   TextRole::Sub, page));
        column->addStretch(1);
    }

    WelcomePane::WelcomePane(HomePage *home) : QWidget(home), m_home(home) {
        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 6, 0, 0);
        layout->setSpacing(10);
        auto *mark = new CrownWelcomeMark(this);
        layout->addWidget(mark, 0, Qt::AlignHCenter);
        layout->addSpacing(6);
        auto *title = MakeText(tr("Welcome"), TextRole::Page, this);
        title->setAlignment(Qt::AlignHCenter);
        // Two lines in a narrow window rather than cut off.
        title->setWordWrap(true);
        layout->addWidget(title);
        auto *intro = MakeText(tr("To connect, add a server. The quickest way is a link from your VPN service."), TextRole::Sub, this);
        intro->setAlignment(Qt::AlignHCenter);
        layout->addWidget(intro);
        layout->addSpacing(10);
        layout->addWidget(new CrownAddGrid(this));
        layout->addSpacing(4);
        layout->addWidget(new CrownWhereIs(this));

        // Servers come and go through imports, subscription updates, the classic interface and the API alike.
        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::profilesChanged, this, &WelcomePane::scheduleRefresh);
        connect(events, &Engine::EngineEvents::profilesRemoved, this, &WelcomePane::scheduleRefresh);
        connect(events, &Engine::EngineEvents::groupsChanged, this, &WelcomePane::scheduleRefresh);
        connect(events, &Engine::EngineEvents::subscriptionGroupChanged, this, &WelcomePane::scheduleRefresh);
        connect(events, &Engine::EngineEvents::subscriptionFinished, this, &WelcomePane::scheduleRefresh);
        refresh();
    }

    void WelcomePane::scheduleRefresh() {
        if (m_refreshScheduled) return;
        m_refreshScheduled = true;
        QTimer::singleShot(0, this, [this] {
            m_refreshScheduled = false;
            refresh();
        });
    }

    void WelcomePane::refresh() {
        if (m_home == nullptr || Configs::dataManager == nullptr) return;
        m_home->showWelcome(Configs::dataManager->profilesRepo->GetAllProfileIds().isEmpty());
    }

}
