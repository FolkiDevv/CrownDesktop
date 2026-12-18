#pragma once

#include <QString>
#include <QUrl>

namespace Crown::Ui::Runner {
    struct Place {
        QString name, country;
        QUrl url;
        bool englishFallback;
    };
    Place place(int id, bool russian, QString locale);
}
