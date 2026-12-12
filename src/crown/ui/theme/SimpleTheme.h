#pragma once

#include <QColor>
#include <QObject>
#include <QString>

namespace Crown::Ui {

    // The colour roles of the simple interface: the crimson Material 3 scheme of Crown for Android (SimpleTheme.kt,
    // LightColors / DarkColors) plus the amber warning, error and "good" colours of the approved mockup
    // (docs/design/desktop-mockup). Every colour of the simple interface comes from here.
    struct Palette {
        QColor primary, onPrimary, primaryContainer, onPrimaryContainer;
        QColor secondary, secondaryContainer, onSecondaryContainer;
        QColor tertiary;
        QColor surface, onSurface, surfaceVariant, onSurfaceVariant;
        QColor outline, outlineVariant;
        // surfaceContainerLowest .. surfaceContainerHighest; --c0 .. --c4 in the mockup.
        QColor containerLowest, containerLow, container, containerHigh, containerHighest;
        QColor warningContainer, onWarningContainer, warning;
        QColor errorContainer, onErrorContainer, error;
        QColor good;
        QColor inverseSurface, inverseOnSurface, inversePrimary;
        QColor scrim;

        static const Palette &Light();
        static const Palette &Dark();
    };

    enum class ThemeMode { System, Light, Dark };

    // The simple interface's own light/dark choice («Настройки › Общие › Тема»), kept in CrownSettings. It never
    // touches the classic interface's theme (Throne's "theme" key and ThemeManager).
    class SimpleTheme : public QObject {
        Q_OBJECT

    public:
        static SimpleTheme *instance();

        ThemeMode mode() const { return m_mode; }
        void setMode(ThemeMode mode);

        bool isDark() const { return m_dark; }
        const Palette &colors() const { return m_dark ? Palette::Dark() : Palette::Light(); }

        // The style sheet the simple window sets on itself: text roles, scroll areas and scroll bars.
        QString styleSheet() const;

    signals:
        // The colours changed: a new mode, or the system scheme changed while the mode follows it.
        void changed();

    private:
        explicit SimpleTheme(QObject *parent = nullptr);
        void refresh();

        ThemeMode m_mode = ThemeMode::System;
        bool m_dark = false;
    };

    inline const Palette &Colors() { return SimpleTheme::instance()->colors(); }

}
