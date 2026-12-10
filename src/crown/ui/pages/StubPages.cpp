#include "src/crown/ui/pages/StubPages.h"

#include <QLabel>
#include <QVBoxLayout>

#include "src/crown/ui/import/ImportViews.h"
#include "src/crown/ui/widgets/Pressable.h"

namespace Crown::Ui {

    ServersPage::ServersPage(QWidget *parent) : Page(tr("Servers"), Placement::Left, parent) {
        column()->addWidget(MakeText(tr("Your servers and subscriptions will appear here."), TextRole::Sub));
        column()->addStretch(1);
    }

    AddPage::AddPage(QWidget *parent) : Page(tr("Add a server"), Placement::Left, parent) {
        FillAddPage(this);
    }

}
