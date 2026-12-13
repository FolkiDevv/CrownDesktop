#pragma once

#include <QCoreApplication>

#include "src/crown/routing/RoutingModel.h"

class QWidget;

namespace Crown::Ui {

    class SegmentedButton;

    // The dialogs of «Свои правила» in «Маршрутизация» (#164, the mockup's dialogs pickApp and addSite), inside the
    // window. Each stores its rule through Routing::RoutingSettings and tells the outcome in a snackbar.
    class RoutingDialogs {
        Q_DECLARE_TR_FUNCTIONS(Crown::Ui::RoutingDialogs)

    public:
        // «Добавить программу»: the programs running and seen on the network (Routing::ProgramCollector), most through the
        // VPN on top, a search, «Напрямую» / «Через VPN», and «Выбрать файл…» for one not in the list.
        static void AddProgram(QWidget *inWindow);
        // «Выбрать заново» of a program rule whose file is gone: the same list; the rule keeps its place and direction.
        static void ChooseAgain(QWidget *inWindow, const Routing::OwnRule &rule);
        // «Добавить сайт»: a field that takes a site or a link to it, checked before the dialog closes.
        static void AddSite(QWidget *inWindow);

        // The snackbar after a change of «Маршрутизация»: the setter's error when it refused or could not apply the change
        // now, else `done` (nothing when empty).
        static void Report(QWidget *inWindow, bool stored, const QString &error, const QString &done = {});
        // "напрямую" / "через VPN", for «Steam: напрямую».
        static QString DirectionText(Routing::Direction direction);
        // «Напрямую» / «Через VPN» (the mockup's dirSeg), set to `current`.
        static SegmentedButton *DirectionSwitch(QWidget *parent, const QString &name, Routing::Direction current);
        // A path that a label may break after each separator, as the mockup's .mono does (overflow-wrap: anywhere).
        static QString Breakable(const QString &path);
        // A path on a network share (\\server\… or a mapped drive). The UI thread does not look such a file up: a share
        // that is gone or slow would hang the window.
        static bool IsNetworkPath(const QString &path);

    private:
        static void openPicker(QWidget *inWindow, const Routing::OwnRule *fix);
    };

}
