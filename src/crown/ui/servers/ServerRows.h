#pragma once

#include <QImage>
#include <QLabel>
#include <QWidget>

#include "src/crown/ui/widgets/Pressable.h"

class QHBoxLayout;
class QPainter;
class QVBoxLayout;

namespace Crown::Ui {

    class ElidedLabel;
    class IconButton;

    // The round badge at the start of a row (the mockup's .cc): a flag, or a line icon.
    class ServerBadge : public QWidget {
        Q_OBJECT

    public:
        explicit ServerBadge(QWidget *parent = nullptr);
        // An emoji flag on the neutral surface.
        void setFlag(const QString &flag);
        // A line icon; primary: on the primary colour («Авто»).
        void setIcon(const QString &icon, bool primary);
        // 30 px instead of 36 in a narrow window (the mockup's .cc at max-width 560px).
        void setCompact(bool compact);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        void paintFlag(QPainter &p);

        QString m_flag;
        QString m_icon;
        bool m_primary = false;
        bool m_compact = false;
        // The flag's glyph cut to its ink: emoji fonts (Noto Color Emoji, Twemoji) place the glyph off the centre of
        // their line box, so AlignCenter text sits low and to the right; the ink box is centred instead.
        QImage m_flagImage;
        qreal m_flagImageDpr = 0;
    };

    // The choice mark at the right edge of a row (the mockup's .radio): a 20 px ring, filled with a 10 px dot when chosen.
    // It takes no clicks: a click on it is the row's, so it chooses exactly as the row does.
    class ServerRadio : public QWidget {
        Q_OBJECT

    public:
        explicit ServerRadio(QWidget *parent = nullptr);
        void setChecked(bool checked);
        // A row that cannot be chosen keeps the place empty, so the marks of the other rows stay in one column.
        void setShown(bool shown);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        bool m_checked = false;
        bool m_shown = true;
    };

    // A row of «Серверы» (the mockup's .row): badge, title, subtitle, the ping, an optional trailing icon button, and the
    // radio of the choice last (Crown for Android's ChoiceRow). The title and the subtitle keep to one line each and end
    // in «…» when they do not fit, as in ChoiceRow. Clicking the row chooses it.
    class ServerRow : public Pressable {
        Q_OBJECT

    public:
        struct Ping {
            enum class Kind { None, Testing, Ms, NoAnswer, ConnectOnly };
            Kind kind = Kind::None;
            int ms = 0;
        };

        explicit ServerRow(QWidget *parent = nullptr);

        ServerBadge *badge() const { return m_badge; }
        void setTexts(const QString &title, const QString &subtitle = {});
        void setSelected(bool selected);
        bool isSelected() const { return m_selected; }
        // A row that only opens (a country that is not known): no radio, its place stays.
        void setSelectable(bool selectable);
        // A server under an opened country: lighter, indented, no badge.
        void setChild(bool child);
        void setPing(const Ping &ping);
        // Takes the place before the radio (40 px); a row without a button keeps that place empty so the pings line up.
        IconButton *addTrailingButton(const QString &icon, const QString &accessibleText);
        void addTrailingSpace();

        // Set by ServerListGroup: which outer corners are rounded.
        void setRoundedCorners(bool top, bool bottom);

    protected:
        void paintEvent(QPaintEvent *event) override;
        void resizeEvent(QResizeEvent *event) override;
        void showEvent(QShowEvent *event) override;

    private:
        // Margins, gaps, the ping's width and the badge, for the window's width (the mockup's max-width 560px rule).
        void applyMetrics();
        void updateCompact();
        void applyPingStyle();
        // For screen readers: «chosen» and the ping, which only the radio and the colour show.
        void updateDescription();

        QHBoxLayout *m_layout;
        // The trailing button or its empty place, then the radio, side by side as in the mockup.
        QHBoxLayout *m_trailing;
        ServerBadge *m_badge;
        ElidedLabel *m_title;
        ElidedLabel *m_subtitle;
        ServerRadio *m_radio;
        QLabel *m_ping;
        Ping m_pingValue;
        // The ping's place in a wide window: «0000 ms», so the pings of all rows line up.
        int m_pingWidth = 0;
        bool m_selected = false;
        bool m_child = false;
        bool m_compact = false;
        bool m_roundTop = true;
        bool m_roundBottom = true;
    };

    // Rows on one rounded surface with 2 px gaps (the mockup's .list). Hidden rows are skipped when rounding.
    class ServerListGroup : public QWidget {
        Q_OBJECT

    public:
        explicit ServerListGroup(QWidget *parent = nullptr);
        void addRow(ServerRow *row);
        // Right after `after`, or at the end when it is not in the group.
        void insertAfter(ServerRow *row, QWidget *after);
        void updateCorners();

    protected:
        bool eventFilter(QObject *watched, QEvent *event) override;

    private:
        QVBoxLayout *m_layout;
    };

    // The heading of a part of the list (the mockup's .sec-h): a title and an optional note on the right.
    class ServerSectionHeader : public QWidget {
        Q_OBJECT

    public:
        ServerSectionHeader(const QString &title, const QString &note = {}, QWidget *parent = nullptr);
        void setNote(const QString &note);

    private:
        QLabel *m_note;
    };

    // One line of text cut to the width with «…»; the whole text is its tool tip and accessible name.
    class ElidedLabel : public QLabel {
        Q_OBJECT

    public:
        explicit ElidedLabel(QWidget *parent = nullptr);
        void setFullText(const QString &text);
        // The tool tip only while the text is cut (a server row's title), not always (an announcement's line).
        void setToolTipOnlyWhenCut(bool onlyWhenCut);
        QSize minimumSizeHint() const override;

    protected:
        void resizeEvent(QResizeEvent *event) override;
        // A font from the window's style sheet (crownText) changes the width the text needs.
        void changeEvent(QEvent *event) override;

    private:
        void elide();

        QString m_full;
        bool m_tipOnlyWhenCut = false;
    };

    // The traffic meter of a subscription card (the mockup's .meter): the share left, on the primary colour.
    class SubscriptionMeter : public QWidget {
        Q_OBJECT

    public:
        explicit SubscriptionMeter(QWidget *parent = nullptr);
        // 0..1.
        void setShare(double share);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        double m_share = 0;
    };

    // A subscription's card above its countries (the mockup's .subcard): the name and the counts, «Обновить» and «⋯»;
    // under them what the provider sends (#43): the traffic meter, the traffic left and the term, one line of its
    // announcement, which opens it whole (#44). Its message (#44): an amber or red edge, and a part under the rest.
    class SubscriptionCard : public QWidget {
        Q_OBJECT

    public:
        enum class Accent { None, Warning, Error };

        struct Details {
            // Subscriptions::Texts::LeftShare: negative hides the meter.
            double leftShare = -1;
            // The traffic and the term in one line; empty hides it.
            QString line;
            // One line of the announcement, cut to the width; empty hides it.
            QString announce;
        };

        SubscriptionCard(const QString &name, const QString &counts, QWidget *parent = nullptr);
        IconButton *refreshButton() const { return m_refresh; }
        IconButton *moreButton() const { return m_more; }
        void setDetails(const Details &details);
        // The edge of an amber or red subscription, and the colour of its traffic and term line.
        void setAccent(Accent accent);
        // The message's part under the rest of the card; nullptr removes it. Takes ownership.
        void setNoticePart(QWidget *part);

    signals:
        // The line of the announcement was clicked: it opens whole.
        void announceClicked();

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        void applyAccent();

        IconButton *m_refresh;
        IconButton *m_more;
        SubscriptionMeter *m_meter;
        QLabel *m_line;
        Pressable *m_announceRow;
        ElidedLabel *m_announce;
        QVBoxLayout *m_column;
        QWidget *m_noticePart = nullptr;
        Accent m_accent = Accent::None;
    };

}
