#pragma once

#include <QHash>
#include <QObject>

class QWidget;

namespace Crown::Ui {

    // The provider's pages of a subscription («Личный кабинет», «Поддержка») and the check after them (#43, the spec's
    // «Проверка после страницы провайдера»): the page opens in the browser, and when the window is active again after
    // that, the subscription updates, at most once a minute per subscription — a renewal or a freed device slot shows at
    // once. #44 opens its pages here too.
    class ProviderPages : public QObject {
        Q_OBJECT

    public:
        // Opens `raw` (Subscriptions::ProviderLinks::Safe; tg:// only with allowTg) for subscription `groupId` from the
        // window of `inWindow`. False, opening nothing, when the link is no page Crown opens.
        static bool Open(QWidget *inWindow, int groupId, const QString &raw, bool allowTg);

        // Updates the subscription unless it did within the last minute (by this). Main thread.
        static void RefreshSoon(int groupId);

    protected:
        bool eventFilter(QObject *watched, QEvent *event) override;

    private:
        explicit ProviderPages(QWidget *window);
        static ProviderPages *Of(QWidget *inWindow);

        QWidget *m_window;
        // The subscription whose page was opened last, until the window comes back; -1 none.
        int m_pending = -1;
        // The window lost the focus after the page opened: the next activation is the return from it.
        bool m_left = false;
    };

}
