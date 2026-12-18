// VM-only fixture. The date comes from argv so changing season never requires changing the system clock.
#include "../Game.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/servers/Countries.h"
#include "src/crown/ui/theme/SimpleTheme.h"

#include <QApplication>
#include <QDir>
#include <QLabel>
#include <QPushButton>
#include <QShortcut>
#include <QTranslator>
#include <QVBoxLayout>

using namespace Crown::Ui;

int main(int argc, char **argv) {
    QApplication app(argc, argv);
    const auto args = app.arguments();
    Crown::CrownSettings::instance(); // Pin the fixture profile before simulating a change of working directory.
    if (args.contains("--change-cwd") && (!QDir().mkpath("other") || !QDir::setCurrent("other"))) return 1;
    QTranslator translator;
    if (args.contains("--ru") && translator.load("crown_ru_RU.qm", app.applicationDirPath())) {
        app.installTranslator(&translator);
        Crown::Servers::Countries::SetLanguage("ru_RU");
    }
    const QDate date = QDate::fromString(args.value(1), Qt::ISODate);
    auto *theme = SimpleTheme::instance();
    theme->setMode(args.contains("--dark") ? ThemeMode::Dark : ThemeMode::Light);
    QWidget window;
    window.setWindowTitle("Crown Runner VM");
    window.setObjectName("CrownSimpleWindow");
    window.setStyleSheet(theme->styleSheet() + QString(" #CrownSimpleWindow {background:%1;}").arg(Colors().surface.name()));
    auto *column = new QVBoxLayout(&window);
    column->setContentsMargins(20, 18, 20, 18);
    auto *status = new QLabel(date.toString(Qt::ISODate), &window);
    auto *button = new QPushButton("Connect", &window);
    button->setFixedSize(168, 72);
    button->setStyleSheet(QString("QPushButton {border-radius:36px;background:%1;color:%2;}")
                              .arg(Colors().primary.name(), Colors().onPrimary.name()));
    button->setCheckable(true);
    auto *game = new Runner::Game(&window, date.isValid() ? date : QDate::currentDate());
    game->setLeaderboardEnabled(!args.contains("--offline"));
    if (args.contains("--reduced")) game->setReducedMotion(true);
    if (args.contains("--motion")) game->setReducedMotion(false);
    column->addWidget(status);
    column->addWidget(button, 0, Qt::AlignRight);
    column->addStretch();
    column->addWidget(game);
    auto *reparent = new QShortcut(Qt::Key_F6, &window);
    QObject::connect(reparent, &QShortcut::activated, game, [=] {
        QWidget temporary;
        game->setParent(&temporary);
        column->addWidget(game, game->expanded() ? 1 : 0);
        game->show();
        game->setFocus();
    });
    QObject::connect(button, &QPushButton::toggled, game, [=](bool on) {
        button->setText(on ? "Disconnect" : "Connect");
        game->setConnected(on);
    });
    QObject::connect(game, &Runner::Game::expandedChanged, &window, [=](bool active) {
        column->setStretch(2, active ? 0 : 1);
        column->setStretch(3, active ? 1 : 0);
    });
    QObject::connect(game, &Runner::Game::finished, status,
                     [=](int score) { status->setText(QString("Result %1").arg(score)); });
    QObject::connect(game, &Runner::Game::leaderboardRequested, status, [=] { status->setText("Leaderboard requested"); });
    window.resize(720, 640);
    window.show();
    QTimer::singleShot(150, game, [=] { game->showIntro(button); });
    return app.exec();
}
