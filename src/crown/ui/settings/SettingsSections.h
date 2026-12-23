#pragma once

#include <QObject>

class QWidget;

namespace Crown::Ui {

    class SettingsPage;

    // #38: the rows of «Подключение» after the traffic mode (Slot::ConnectionMethod): the connection method, autostart,
    // connecting at start, the subscriptions' auto update. The method row is named ConnectionMethodRowName, so a screen
    // that leads to it (the home screen's method chip) can find it.
    class ConnectionSettings : public QObject {
        Q_OBJECT

    public:
        static constexpr const char *ConnectionMethodRowName = "crownConnectionMethodRow";

        static void AddRows(SettingsPage *page);
    };

    // ADR 0014: «Авто» учится на опыте (Slot::Auto), AutoSelector::AutoMemory's switch.
    class AutoSettings : public QObject {
        Q_OBJECT

    public:
        static void AddRows(SettingsPage *page);
    };

    // #38: «Перенос на другой компьютер» in «Общие» (Slot::Transfer). The backup is Throne's (.thrbackup, every part)
    // with crown.json in its settings part.
    class TransferSettings : public QObject {
        Q_OBJECT

    public:
        static void AddRows(SettingsPage *page);

    private:
        static void ask(QWidget *inWindow);
        static void save(QWidget *inWindow);
        static void restore(QWidget *inWindow);
        static void showError(QWidget *inWindow, const QString &title, const QString &error);
    };

    // #38: «Обновления» (Slot::Updates): «Проверить обновления» through Throne's check, «Предварительные версии» in the
    // advanced mode, and the footer «Crown <version> · канал <channel>» at the bottom of the page.
    class UpdateSettings : public QObject {
        Q_OBJECT

    public:
        static void AddRows(SettingsPage *page);
    };

}
