#include "src/crown/ui/pages/StubPages.h"

#include <QLabel>
#include <QVBoxLayout>

#include "src/crown/ui/widgets/Pressable.h"

namespace Crown::Ui {

    ServersPage::ServersPage(QWidget *parent) : Page(tr("Servers"), Placement::Left, parent) {
        column()->addWidget(MakeText(tr("Your servers and subscriptions will appear here."), TextRole::Sub));
        column()->addStretch(1);
    }

    AddPage::AddPage(QWidget *parent) : Page(tr("Add a server"), Placement::Left, parent) {
        column()->addWidget(MakeText(tr("Here you will add a subscription or a server: from the clipboard, a QR code, a link "
                                        "or a file."),
                                     TextRole::Sub));
        column()->addStretch(1);
    }

}
