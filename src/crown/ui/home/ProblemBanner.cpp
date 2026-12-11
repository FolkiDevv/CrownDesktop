#include "src/crown/ui/home/ProblemBanner.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QTimer>
#include <QVBoxLayout>

#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace Crown::Ui {

    // A text button in the banner's own colour (the mockup's .tbtn: `color: inherit`), unlike TextButton's primary.
    class BannerAction : public Pressable {
    public:
        BannerAction(const QString &text, Card *banner, QWidget *parent) : Pressable(parent), m_text(text), m_banner(banner) {
            setAccessibleName(text);
            setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
        }

        QSize sizeHint() const override {
            return {QFontMetrics(actionFont()).horizontalAdvance(m_text) + 20, 32};
        }

        QSize minimumSizeHint() const override { return sizeHint(); }

        void setText(const QString &text) {
            m_text = text;
            setAccessibleName(text);
            updateGeometry();
            update();
        }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Colors();
            const QColor fg = m_banner->tone() == Card::Tone::Error ? c.onErrorContainer : c.onWarningContainer;
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            if (isHovered() || isPressed()) {
                QColor layer = fg;
                layer.setAlphaF(isPressed() ? 0.14 : 0.10);
                p.setPen(Qt::NoPen);
                p.setBrush(layer);
                p.drawRoundedRect(QRectF(rect()), 16, 16);
            }
            p.setFont(actionFont());
            p.setPen(fg);
            p.drawText(rect(), Qt::AlignCenter, m_text);
            paintFocusRing(p, rect(), 16);
        }

    private:
        QFont actionFont() const {
            QFont font = this->font();
            font.setPixelSize(14);
            font.setBold(true);
            return font;
        }

        QString m_text;
        Card *m_banner;
    };

    ProblemBanner::ProblemBanner(QWidget *parent) : Card(parent) {
        setClickable(false);
        setRadius(16);
        auto *row = contentLayout();
        row->setContentsMargins(14, 12, 14, 12);
        row->setSpacing(12);
        m_icon = new LineIcon(QStringLiteral("warn"), 22, this);
        row->addWidget(m_icon, 0, Qt::AlignTop);

        auto *texts = new QVBoxLayout;
        texts->setSpacing(2);
        m_title = MakeText({}, TextRole::Title, this);
        m_title->setWordWrap(true);
        m_text = MakeText({}, TextRole::Body, this);
        m_text->setWordWrap(true);
        m_text->setTextInteractionFlags(Qt::TextSelectableByMouse);
        texts->addWidget(m_title);
        texts->addWidget(m_text);

        auto *actions = new QHBoxLayout;
        actions->setContentsMargins(0, 6, 0, 0);
        actions->setSpacing(4);
        // «Починить» (#88) opens «Починка»; first, as in Crown for Android.
        m_repair = new BannerAction(tr("Repair"), this, this);
        connect(m_repair, &BannerAction::clicked, this, [this] {
            if (auto *window = qobject_cast<SimpleWindow *>(this->window())) window->showRepair();
        });
        m_primary = new BannerAction({}, this, this);
        m_dismiss = new BannerAction(tr("Hide"), this, this);
        actions->addWidget(m_repair);
        actions->addWidget(m_primary);
        actions->addWidget(m_dismiss);
        actions->addStretch(1);
        texts->addLayout(actions);
        row->addLayout(texts, 1);

        auto *model = ConnectionModel::instance();
        connect(m_dismiss, &BannerAction::clicked, model, &ConnectionModel::dismissProblem);
        connect(m_primary, &BannerAction::clicked, this, [this, model] {
            switch (model->problem()) {
                case ConnectionModel::Problem::ServerNotResponding:
                    if (auto *window = qobject_cast<SimpleWindow *>(this->window())) window->showSection(SimpleWindow::Section::Servers);
                    break;
                case ConnectionModel::Problem::ConnectionLost:
                case ConnectionModel::Problem::StartFailed:
                    model->connectNow();
                    break;
                case ConnectionModel::Problem::None:
                    break;
            }
        });
        connect(model, &ConnectionModel::problemChanged, this, &ProblemBanner::refresh);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &ProblemBanner::refresh);
        // Once HomePage put it into its insertion point, which it hides while there is no problem.
        QTimer::singleShot(0, this, &ProblemBanner::refresh);
    }

    void ProblemBanner::refresh() {
        auto *model = ConnectionModel::instance();
        const auto problem = model->problem();
        const bool show = problem != ConnectionModel::Problem::None;
        // Hiding the focused action would hand the focus, with its keyboard ring, to the server card below.
        if (QWidget *focused = window()->focusWidget(); !show && focused != nullptr && isAncestorOf(focused)) focused->clearFocus();
        if (auto *slot = qobject_cast<ContentSlot *>(parentWidget())) slot->setVisible(show);
        setVisible(show);
        if (!show) return;

        const auto &c = Colors();
        switch (problem) {
            case ConnectionModel::Problem::ServerNotResponding: {
                setTone(Tone::Warning);
                const QString name = model->problemText();
                m_title->setText(name.isEmpty() ? tr("The server stopped answering") : tr("Server \"%1\" stopped answering").arg(name));
                m_text->setText(tr("VPN is on, but sites may not open through this server."));
                m_primary->setText(tr("Change server"));
                break;
            }
            case ConnectionModel::Problem::ConnectionLost:
                setTone(Tone::Error);
                m_title->setText(tr("Connection lost"));
                m_text->setText(tr("VPN went off unexpectedly. Apps go online directly, without VPN."));
                m_primary->setText(tr("Connect again"));
                break;
            case ConnectionModel::Problem::StartFailed:
                setTone(Tone::Error);
                m_title->setText(tr("Could not connect"));
                m_text->setText(model->problemText());
                m_primary->setText(tr("Try again"));
                break;
            case ConnectionModel::Problem::None:
                break;
        }
        m_dismiss->setVisible(problem != ConnectionModel::Problem::ConnectionLost);
        // While the engine brings a lost connection back by itself, the round button cancels; a second start would race it.
        m_primary->setVisible(problem != ConnectionModel::Problem::ConnectionLost || model->phase() == ConnectionModel::Phase::Off);
        m_icon->setIconName(problem == ConnectionModel::Problem::ServerNotResponding ? QStringLiteral("warn") : QStringLiteral("info"));
        m_icon->setColor(tone() == Tone::Error ? c.onErrorContainer : c.onWarningContainer);
    }

}
