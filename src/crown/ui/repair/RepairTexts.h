#pragma once

#include <QObject>
#include <QStringList>

#include "src/crown/repair/RepairScreenModel.h"

namespace Crown::Ui {

    // The user's texts of «Починка» for every key of the repair API (#84): the checks' titles and explanations, the skip
    // reasons, the fixes, the verdict and its causes. A port of RepairScreen.kt's texts in FolkiDevv/Crown, with the
    // desktop's checks, findings, skip reasons, fixes and causes. Translated through crown_ru_RU.ts.
    class RepairTexts : public QObject {
        Q_OBJECT

    public:
        static QString StepTitle(const QString &step);
        // One line per finding, the numbers, «Не проверено: …» for a skipped check, the fix after them.
        static QStringList Explanation(const Repair::StepRow &row);
        static QString SkipText(const QString &reason);
        static QString FindingText(const QString &finding);
        // «Исправлено: …».
        static QString FixText(const QString &fix);

        static QString VerdictHeading(const QString &kind);
        static QString CauseTitle(const QString &cause);
        static QString CauseSteps(const QString &cause);
        static QString UnknownText(const Repair::Verdict &verdict);

        // «7 минут», «3 часа», «2 дня»: the largest unit that fits twice.
        static QString Duration(qint64 seconds);
    };

}
