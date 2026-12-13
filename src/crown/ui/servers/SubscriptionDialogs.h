#pragma once

class QWidget;

namespace Crown::Ui {

    class InWindowDialog;

    // The dialogs of a subscription in the simple interface (#43).
    namespace SubscriptionDialogs {

        // «Поделиться»: the link as a QR code, «Скопировать ссылку», and the warning that the link is personal. Opens at
        // once; nothing when the group has no link.
        void Share(QWidget *inWindow, int groupId);

        // «Подписка добавлена» after the first subscription (the mockup's summary): its name, «N серверов в M странах», the
        // traffic and the term, then «Мы включили:» with what is on now — «Авто», the automatic updates (unless the user
        // switched them off) and «Умный режим» (until #33 brings the traffic mode «Авто»). Made, not opened: the importer
        // shows it in its turn. nullptr when the group is gone. On a new installation (#166) its button is «Далее» into the
        // onboarding instead of «Готово».
        InWindowDialog *Summary(QWidget *inWindow, int groupId);

        // There is no subscription but `exceptGroupId`: the one being added is the first.
        bool OnlySubscription(int exceptGroupId);

    }

}
