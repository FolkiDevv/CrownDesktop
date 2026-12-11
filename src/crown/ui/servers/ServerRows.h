#pragma once

#include <QWidget>

#include "src/crown/ui/widgets/Pressable.h"

class QHBoxLayout;
class QLabel;
class QVBoxLayout;

namespace Crown::Ui {

    class IconButton;
    class LineIcon;

    // The round badge at the start of a row (the mockup's .cc): a flag, or a line icon.
    class ServerBadge : public QWidget {
        Q_OBJECT

    public:
        explicit ServerBadge(QWidget *parent = nullptr);
        // An emoji flag on the neutral surface.
        void setFlag(const QString &flag);
        // A line icon; primary: on the primary colour («Авто»).
        void setIcon(const QString &icon, bool primary);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        QString m_flag;
        QString m_icon;
        bool m_primary = false;
    };

    // A row of «Серверы» (the mockup's .row): badge, title, subtitle, a check when chosen, the ping, an optional trailing
    // icon button. Clicking the row chooses it.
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
        // A server under an opened country: lighter, indented, no badge.
        void setChild(bool child);
        void setPing(const Ping &ping);
        // Takes the place at the end (40 px); a child row keeps that place empty so the pings line up.
        IconButton *addTrailingButton(const QString &icon, const QString &accessibleText);
        void addTrailingSpace();

        // Set by ServerListGroup: which outer corners are rounded.
        void setRoundedCorners(bool top, bool bottom);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        void applyPingStyle();
        // For screen readers: «chosen» and the ping, which only the check and the colour show.
        void updateDescription();

        QHBoxLayout *m_layout;
        ServerBadge *m_badge;
        QLabel *m_title;
        QLabel *m_subtitle;
        LineIcon *m_check;
        QLabel *m_ping;
        Ping m_pingValue;
        bool m_selected = false;
        bool m_child = false;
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

    // A subscription's card above its countries (the mockup's .subcard), minimal for #40: the name, the counts,
    // «Обновить» and «⋯». The traffic left, the term and the provider's messages come with #43.
    class SubscriptionCard : public QWidget {
        Q_OBJECT

    public:
        SubscriptionCard(const QString &name, const QString &counts, QWidget *parent = nullptr);
        IconButton *refreshButton() const { return m_refresh; }
        IconButton *moreButton() const { return m_more; }

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        IconButton *m_refresh;
        IconButton *m_more;
    };

}
