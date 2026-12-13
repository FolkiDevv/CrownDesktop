#pragma once

#include <QList>
#include <QScrollArea>

#include "src/crown/ui/settings/ConnectionMethod.h"

class QBoxLayout;
class QLabel;
class QVBoxLayout;

namespace Crown::Ui {

    class SimpleWindow;
    class TextButton;

    // The onboarding (#166, the mockup's onbHTML, Crown::Onboarding for when): screens over the whole window, without the
    // navigation. SimpleWindow holds it beside its sections and hides the navigation while it is on screen.
    // - «Как подключаться?» (step 1 of 2 of a new installation): the three connection methods as cards with their pros and
    //   cons, the current one (TUN on a clean profile) chosen and TUN marked «Подходит большинству». «Далее» applies the
    //   choice as «Настройки» does (ConnectionMethod::Choose) and goes to step 2.
    // - «Что идёт через VPN» (step 2 of 2): what goes directly by default, what through the VPN, and where to add a program
    //   or a site. «Назад», «Открыть «Маршрутизацию»», «Готово».
    // - The same screen after an update, as «Новый раздел «Маршрутизация»»: no step, no «Назад».
    class OnboardingPage : public QScrollArea {
        Q_OBJECT

    public:
        enum class Flow { NewInstallation, RoutingNews };

        explicit OnboardingPage(QWidget *parent = nullptr);

        // Shows the first screen of the flow.
        void start(Flow flow);
        // Narrow window: smaller paddings, one card per row, the buttons one under another.
        void setCompact(bool compact);

        // Once, from SimpleWindow's constructor: the decision of Crown::Onboarding::AtStart over CrownSettings and the
        // profiles; shows «Новый раздел «Маршрутизация»» when it says so.
        static void BeginAtStart(SimpleWindow *window);
        // The summary of the first subscription ends with «Далее» instead of «Готово»: «Как подключаться?» is still to show.
        static bool MethodPending();
        // That «Далее» (or the summary closed another way): the new installation's onboarding in the simple window.
        static void AfterSummary();

    signals:
        // The last screen closed: «Открыть «Маршрутизацию»» (openRouting) or «Готово».
        void finished(bool openRouting);

    protected:
        void resizeEvent(QResizeEvent *event) override;

    private:
        void showMethod();
        void showRouting();
        void finish(bool openRouting);
        void placeCards();
        void clearScreen();

        Flow m_flow = Flow::NewInstallation;
        QWidget *m_column;
        QVBoxLayout *m_screen;
        // The method screen's cards, for their columns.
        QWidget *m_cardsHost = nullptr;
        QList<QWidget *> m_cards;
        QBoxLayout *m_actions = nullptr;
        bool m_compact = false;
        int m_columns = 0;
        // The method chosen on the method screen, until «Далее» applies it; each showing starts from the stored one.
        ConnectionMethod::Method m_chosen = ConnectionMethod::Method::Tun;
    };

}
