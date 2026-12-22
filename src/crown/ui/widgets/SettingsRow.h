#pragma once

#include "src/crown/ui/widgets/Pressable.h"

class QGridLayout;
class QHBoxLayout;
class QLabel;
class QVBoxLayout;

namespace Crown::Ui {

    class LineIcon;
    class Switch;

    // A settings row: title, subtitle, an optional value, a trailing control (switch, segmented button) and a chevron.
    // A row with a chevron or a switch is clickable; clicking a switch row toggles the switch. A wide trailing control
    // moves under the texts when the row gets narrow.
    class SettingsRow : public Pressable {
        Q_OBJECT

    public:
        explicit SettingsRow(const QString &title, const QString &subtitle = {}, QWidget *parent = nullptr);

        void setTitle(const QString &title);
        void setSubtitle(const QString &subtitle);
        // TextRole::Path for a path or a file name.
        void setSubtitleRole(TextRole role);
        // Takes ownership: an icon left of the texts (a program's icon in «Маршрутизация»).
        void setLeading(QWidget *widget);
        // A row inside an expanded group: indented, on the lowest surface (the mockup's .srow.child).
        void setNested(bool nested);
        void setValue(const QString &value);
        void addBelow(QWidget *widget);
        void setChevron(bool chevron);
        // Takes ownership. A row has at most one trailing control.
        void setTrailing(QWidget *widget);
        // Adds a switch as the trailing control and returns it.
        Switch *addSwitch(bool checked);

        // Set by SettingsGroup: which outer corners are rounded.
        void setRoundedCorners(bool top, bool bottom);

    protected:
        // A trailing control whose size hint changed (a part of it shown or hidden) is placed again.
        bool event(QEvent *event) override;
        void paintEvent(QPaintEvent *event) override;
        void resizeEvent(QResizeEvent *event) override;
        void activate() override;

    private:
        void updateClickable();
        void placeTrailing();

        QGridLayout *m_grid;
        QLabel *m_title;
        QLabel *m_subtitle;
        QLabel *m_value;
        LineIcon *m_chevron;
        QWidget *m_trailing = nullptr;
        Switch *m_switch = nullptr;
        bool m_trailingBelow = false;
        bool m_roundTop = true;
        bool m_roundBottom = true;
        bool m_nested = false;
        QWidget *m_leading = nullptr;
        QHBoxLayout *m_head;
    };

    // Rows on one rounded surface with separators (the mockup's .group). Hidden rows are skipped when rounding.
    class SettingsGroup : public QWidget {
        Q_OBJECT

    public:
        explicit SettingsGroup(QWidget *parent = nullptr);

        void addRow(QWidget *row);
        // Inserts before `before`, or appends when it is not in the group.
        void insertRow(QWidget *row, QWidget *before);

    protected:
        bool eventFilter(QObject *watched, QEvent *event) override;

    private:
        void updateCorners();

        QVBoxLayout *m_layout;
    };

    // A settings section: its header and a group of rows.
    class SettingsSection : public QWidget {
        Q_OBJECT

    public:
        explicit SettingsSection(const QString &title, QWidget *parent = nullptr);

        void addRow(QWidget *row) const;
        void insertRow(QWidget *row, QWidget *before) const;
        SettingsGroup *group() const { return m_group; }

    private:
        SettingsGroup *m_group;
    };

}
