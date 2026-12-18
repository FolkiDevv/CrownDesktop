#include "src/crown/ui/theme/SimpleTheme.h"

#include <QCoreApplication>
#include <QGuiApplication>
#include <QPalette>
#include <QStyleHints>

#include "src/crown/CrownSettings.h"

namespace {

    const QString crownThemeKey = QStringLiteral("theme");

    QString crownThemeModeName(Crown::Ui::ThemeMode mode) {
        switch (mode) {
            case Crown::Ui::ThemeMode::Light: return QStringLiteral("light");
            case Crown::Ui::ThemeMode::Dark: return QStringLiteral("dark");
            case Crown::Ui::ThemeMode::System: break;
        }
        return QStringLiteral("system");
    }

    Crown::Ui::ThemeMode crownThemeModeFromName(const QString &name) {
        if (name == QLatin1String("light")) return Crown::Ui::ThemeMode::Light;
        if (name == QLatin1String("dark")) return Crown::Ui::ThemeMode::Dark;
        return Crown::Ui::ThemeMode::System;
    }

    bool crownSystemDark() {
#if QT_VERSION >= QT_VERSION_CHECK(6, 5, 0)
        return QGuiApplication::styleHints()->colorScheme() == Qt::ColorScheme::Dark;
#else
        // Qt 6.2-6.4 (the legacy and system-Qt builds) have no colour scheme: a dark palette counts as dark, read at start.
        const auto palette = QGuiApplication::palette();
        return palette.color(QPalette::Window).lightness() < palette.color(QPalette::WindowText).lightness();
#endif
    }

    QString crownCss(const QColor &c) {
        if (c.alpha() == 255) return c.name(QColor::HexRgb);
        return QStringLiteral("rgba(%1,%2,%3,%4)").arg(c.red()).arg(c.green()).arg(c.blue()).arg(c.alpha());
    }

}

namespace Crown::Ui {

    const Palette &Palette::Light() {
        static const Palette p{
            .primary = QColor(0xAC2253), .onPrimary = QColor(0xFFFFFF),
            .primaryContainer = QColor(0xF9E2EC), .onPrimaryContainer = QColor(0x961D4B),
            .secondary = QColor(0x74565F), .secondaryContainer = QColor(0xF8E4ED), .onSecondaryContainer = QColor(0x961D4B),
            .tertiary = QColor(0x7C5635),
            .surface = QColor(0xF7F7FA), .onSurface = QColor(0x202031),
            .surfaceVariant = QColor(0xE4E4EE), .onSurfaceVariant = QColor(0x58586E),
            .outline = QColor(0x807E92), .outlineVariant = QColor(0xDEDEE8),
            .containerLowest = QColor(0xFAFAFD), .containerLow = QColor(0xFFFFFF), .container = QColor(0xF3F1F7),
            .containerHigh = QColor(0xEEEEF3), .containerHighest = QColor(0xE4E4EE),
            .warningContainer = QColor(0xFFE6A6), .onWarningContainer = QColor(0x3A2A00), .warning = QColor(0x8A5A00),
            .errorContainer = QColor(0xFFDAD6), .onErrorContainer = QColor(0x410002), .error = QColor(0xBA1A1A),
            .good = QColor(0x1E6B3A),
            .inverseSurface = QColor(0x372E30), .inverseOnSurface = QColor(0xFDEDEF), .inversePrimary = QColor(0xFFB1C6),
            .scrim = QColor(34, 25, 28, 102),
        };
        return p;
    }

    const Palette &Palette::Dark() {
        static const Palette p{
            .primary = QColor(0xFFB1C6), .onPrimary = QColor(0x65002E),
            .primaryContainer = QColor(0x8E0D43), .onPrimaryContainer = QColor(0xFFD9E2),
            .secondary = QColor(0xE3BDC6), .secondaryContainer = QColor(0x5A3F47), .onSecondaryContainer = QColor(0xFFD9E2),
            .tertiary = QColor(0xEFBD94),
            .surface = QColor(0x191113), .onSurface = QColor(0xEFDFE1),
            .surfaceVariant = QColor(0x514347), .onSurfaceVariant = QColor(0xD5C2C6),
            .outline = QColor(0x9E8C90), .outlineVariant = QColor(0x514347),
            .containerLowest = QColor(0x140C0E), .containerLow = QColor(0x22191C), .container = QColor(0x261D20),
            .containerHigh = QColor(0x31282A), .containerHighest = QColor(0x3C3235),
            .warningContainer = QColor(0x4A3800), .onWarningContainer = QColor(0xFFE08F), .warning = QColor(0xFFC966),
            .errorContainer = QColor(0x93000A), .onErrorContainer = QColor(0xFFDAD6), .error = QColor(0xFFB4AB),
            .good = QColor(0x8FD8A4),
            .inverseSurface = QColor(0xEFDFE1), .inverseOnSurface = QColor(0x372E30), .inversePrimary = QColor(0xB0285A),
            .scrim = QColor(0, 0, 0, 140),
        };
        return p;
    }

    SimpleTheme *SimpleTheme::instance() {
        static auto *theme = new SimpleTheme(QCoreApplication::instance());
        return theme;
    }

    SimpleTheme::SimpleTheme(QObject *parent) : QObject(parent) {
        m_mode = crownThemeModeFromName(CrownSettings::instance()->stringValue(crownThemeKey, {}));
        // Follows Windows, macOS or the desktop's scheme live. A custom classic theme requests a scheme of its own
        // (ThemeManager), and then "system" follows that request.
#if QT_VERSION >= QT_VERSION_CHECK(6, 5, 0)
        connect(QGuiApplication::styleHints(), &QStyleHints::colorSchemeChanged, this, [this] { refresh(); });
#endif
        refresh();
    }

    void SimpleTheme::setMode(ThemeMode mode) {
        if (mode == m_mode) return;
        m_mode = mode;
        CrownSettings::instance()->setValue(crownThemeKey, crownThemeModeName(mode));
        refresh();
    }

    void SimpleTheme::refresh() {
        bool dark = false;
        switch (m_mode) {
            case ThemeMode::Light: dark = false; break;
            case ThemeMode::Dark: dark = true; break;
            case ThemeMode::System: dark = crownSystemDark(); break;
        }
        // A system change also arrives while the mode is fixed, and "system" may resolve to the colours already shown.
        if (dark == m_dark) return;
        m_dark = dark;
        emit changed();
    }

    QString SimpleTheme::styleSheet() const {
        const auto &c = colors();
        // Set on the simple window, so it outranks the classic theme's application sheet (qdarkstyle gives every QWidget a
        // background, a border and padding): widgets under the window paint their own backgrounds.
        return QStringLiteral(R"(
#CrownSimpleWindow { background: %1; }
#CrownSimpleWindow QWidget { color: %2; font-size: 15px; background: transparent; border: none; padding: 0; }
#CrownSimpleWindow QLabel { background: transparent; border: none; padding: 0; }
#CrownSimpleWindow QLabel[crownText="page"] { font-size: 25px; font-weight: 600; }
#CrownSimpleWindow QLabel[crownText="section"] { font-size: 15px; font-weight: 600; color: %2; }
#CrownSimpleWindow QLabel[crownText="title"] { font-size: 15px; font-weight: 600; }
#CrownSimpleWindow QLabel[crownText="body"] { font-size: 15px; }
#CrownSimpleWindow QLabel[crownText="sub"] { font-size: 14px; color: %3; }
#CrownSimpleWindow QLabel[crownText="label"] { font-size: 13px; color: %3; }
#CrownSimpleWindow QLabel[crownText="dialogTitle"] { font-size: 22px; font-weight: 600; }
#CrownSimpleWindow QLabel[crownText="dialogBody"] { font-size: 14px; color: %3; }
#CrownSimpleWindow QLabel[crownText="mono"] { font-family: "Cascadia Mono", Consolas, Menlo, "DejaVu Sans Mono", monospace; font-size: 14px; color: %3; }
#CrownSimpleWindow QLabel[crownText="path"] { font-family: "Cascadia Mono", Consolas, Menlo, "DejaVu Sans Mono", monospace; font-size: 12px; color: %3; }
#CrownSimpleWindow QLabel[crownText="error"] { font-size: 13px; color: %12; }
#CrownSimpleWindow QTextBrowser[crownText="dialogBody"] { font-size: 14px; color: %3; }
#CrownSimpleWindow [crownTone="warning"] QLabel { color: %4; }
#CrownSimpleWindow [crownTone="error"] QLabel { color: %10; }
#CrownSimpleWindow [crownTone="info"] QLabel { color: %11; }
#CrownSimpleWindow [crownTone="inverse"] QLabel { color: %5; font-size: 14px; }
#CrownSimpleWindow [crownTone="selected"] QLabel { color: %6; }
#CrownSimpleWindow QRadioButton { spacing: 0; padding: 3px; border: 2px solid transparent; }
#CrownSimpleWindow QRadioButton:focus { border-color: %13; border-radius: 6px; }
#CrownSimpleWindow QRadioButton::indicator { width: 16px; height: 16px; border: 2px solid %8; border-radius: 10px; }
#CrownSimpleWindow QRadioButton::indicator:checked {
    border-color: %13;
    background: qradialgradient(cx: 0.5, cy: 0.5, radius: 0.5, fx: 0.5, fy: 0.5, stop: 0.59 %13, stop: 0.66 transparent);
}
#CrownSimpleWindow #CrownTabs QToolButton {
    font-size: 14px; font-weight: 600; color: %3; padding: 6px 4px; border: 2px solid transparent;
}
#CrownSimpleWindow #CrownTabs QToolButton:hover { background: %7; }
#CrownSimpleWindow #CrownTabs QToolButton:checked { color: %13; border-bottom-color: %13; }
#CrownSimpleWindow #CrownTabs QToolButton:focus { border-color: %13; border-radius: 5px; }
#CrownSimpleWindow QScrollArea { background: transparent; border: none; }
#CrownSimpleWindow QScrollArea > QWidget > QWidget { background: transparent; }
#CrownSimpleWindow QScrollBar:vertical { background: transparent; width: 12px; margin: 2px 2px 2px 0; border: none; }
#CrownSimpleWindow QScrollBar::handle:vertical { background: %7; border-radius: 4px; min-height: 32px; margin: 0 2px; }
#CrownSimpleWindow QScrollBar::handle:vertical:hover { background: %8; }
#CrownSimpleWindow QScrollBar::add-line:vertical, #CrownSimpleWindow QScrollBar::sub-line:vertical { height: 0; border: none; background: none; }
#CrownSimpleWindow QScrollBar::add-page:vertical, #CrownSimpleWindow QScrollBar::sub-page:vertical { background: none; }
#CrownSimpleWindow QToolTip { color: %5; background: %9; border: none; padding: 4px 8px; }
)")
            .arg(crownCss(c.surface), crownCss(c.onSurface), crownCss(c.onSurfaceVariant), crownCss(c.onWarningContainer),
                 crownCss(c.inverseOnSurface), crownCss(c.onSecondaryContainer), crownCss(c.outlineVariant),
                 crownCss(c.outline), crownCss(c.inverseSurface))
            .arg(crownCss(c.onErrorContainer))
            .arg(crownCss(c.onSecondaryContainer))
            .arg(crownCss(c.error))
            .arg(crownCss(c.primary));
    }

}
