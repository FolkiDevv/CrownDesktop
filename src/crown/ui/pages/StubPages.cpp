#include "src/crown/ui/pages/StubPages.h"

#include <QLabel>
#include <QVBoxLayout>

#include "src/crown/ui/import/ImportViews.h"
#include "src/crown/ui/widgets/Pressable.h"

namespace Crown::Ui {

    AddPage::AddPage(QWidget *parent) : Page(tr("Add a server"), Placement::Left, parent) {
        FillAddPage(this);
    }

}
