#pragma once

#include <QStringList>

// The «Конфигурация проверок» the simple interface reads: res/crown/config.json, a copy of Crown for Android's
// app/src/simple/assets/simple/config.json. A stand-in until stage 2 moves it into the core (ADR 0003); then only this
// file changes its source. Only the two fields the desktop uses are exposed.
namespace Crown::CheckConfig {

    // Keywords that make a server a «Сервер для БС» when its name contains one, case-insensitively.
    const QStringList &WlKeywords();

    // DNS servers that the «Белые списки» mode uses.
    const QStringList &WhitelistDns();

}
