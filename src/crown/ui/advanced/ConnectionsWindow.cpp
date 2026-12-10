#include "src/crown/ui/advanced/ConnectionsWindow.h"

#include <QHeaderView>
#include <QScrollArea>
#include <QSignalBlocker>
#include <QTabWidget>
#include <QTreeView>
#include <QVBoxLayout>

#include <cmath>
#include <limits>

#include "include/engine/EngineHost.h"
#include "include/engine/services/StatsService.h"
#include "include/ui/stats/RuntimeStatsWidget.h"
#include "include/ui/utils/ConnectionsTreeModel.h"
#include "include/ui/widget/LiveChart.h"

namespace Crown::Ui {

    ConnectionsWindow::ConnectionsWindow(QWidget *parent) : QWidget(parent, Qt::Window) {
        setWindowTitle(tr("Connections and charts"));
        resize(980, 620);

        auto *tabs = new QTabWidget(this);

        m_model = new ConnectionsTreeModel(this);
        m_tree = new QTreeView(tabs);
        m_tree->setModel(m_model);
        m_tree->setEditTriggers(QAbstractItemView::NoEditTriggers);
        m_tree->setSelectionBehavior(QAbstractItemView::SelectRows);
        m_tree->setAlternatingRowColors(true);
        m_tree->setUniformRowHeights(true);
        m_tree->setWordWrap(false);
        m_tree->setAnimated(false);
        m_tree->header()->setStretchLastSection(false);
        m_tree->header()->setSectionResizeMode(QHeaderView::ResizeToContents);
        m_tree->header()->setSectionResizeMode(ConnectionsTreeModel::ColTarget, QHeaderView::Stretch);
        tabs->addTab(m_tree, tr("Connections"));
        // Every update resets the model; processes stay expanded unless the user collapsed them.
        connect(m_tree, &QTreeView::collapsed, this, [this](const QModelIndex &index) {
            m_collapsed.insert(index.data(ConnectionsTreeModel::ProcessNameRole).toString());
        });
        connect(m_tree, &QTreeView::expanded, this, [this](const QModelIndex &index) {
            m_collapsed.remove(index.data(ConnectionsTreeModel::ProcessNameRole).toString());
        });

        // Proxy and direct only: the extra lines of the classic graph (routes, auxiliary cores) are folded into proxy.
        m_chart = new LiveChart(LiveChartOptions::trafficGraph(), tabs);
        QList<LiveChartRow> rows;
        LiveChartRow proxy;
        proxy.key = QStringLiteral("proxy");
        proxy.label = tr("Proxy");
        proxy.paletteSlot = 0;
        proxy.wash = true;
        rows << proxy;
        LiveChartRow direct;
        direct.key = QStringLiteral("direct");
        direct.label = tr("Direct");
        direct.paletteSlot = -1;
        rows << direct;
        m_chart->setRows(rows);
        tabs->addTab(m_chart, tr("Traffic graph"));

        auto *runtimeScroll = new QScrollArea(tabs);
        runtimeScroll->setFrameShape(QFrame::NoFrame);
        runtimeScroll->setWidgetResizable(true);
        runtimeScroll->setWidget(new RuntimeStatsWidget(runtimeScroll));
        tabs->addTab(runtimeScroll, tr("Runtime stats"));

        auto *layout = new QVBoxLayout(this);
        layout->addWidget(tabs);

        auto *stats = Engine::host()->stats();
        connect(stats, &Engine::StatsService::connectionsUpdated, this, &ConnectionsWindow::setConnections);
        connect(stats, &Engine::StatsService::trafficLinesChanged, this, &ConnectionsWindow::setTrafficLines);
        connect(stats, &Engine::StatsService::trafficSampled, this, &ConnectionsWindow::addTrafficPoint);
        setTrafficLines(stats->trafficLines());
    }

    void ConnectionsWindow::showEvent(QShowEvent *event) {
        QWidget::showEvent(event);
        // MainWindow is hidden while the simple interface is active, so this window is the list's only view. While in
        // view the lister polls the core every second and pushes the list (StatsService::connectionsUpdated).
        Stats::connection_lister->SetInView(true);
    }

    void ConnectionsWindow::hideEvent(QHideEvent *event) {
        QWidget::hideEvent(event);
        Stats::connection_lister->SetInView(false);
    }

    void ConnectionsWindow::setConnections(const QList<Stats::ConnectionMetadata> &rows) {
        m_model->setConnections(rows, Stats::connection_lister->getSort(), Stats::connection_lister->isSortAscending());
        const QSignalBlocker blocker(m_tree);
        for (int row = 0; row < m_model->rowCount(); ++row) {
            const QModelIndex group = m_model->index(row, 0);
            if (!m_collapsed.contains(group.data(ConnectionsTreeModel::ProcessNameRole).toString())) m_tree->expand(group);
        }
    }

    void ConnectionsWindow::setTrafficLines(const QList<Stats::TrafficLine> &lines) {
        m_lines = lines;
    }

    void ConnectionsWindow::addTrafficPoint(const Stats::TrafficSample &sample) {
        if (!sample.coreRunning) {
            m_chart->addPoint(sample.monoMs, false, {});
            return;
        }
        if (sample.values.size() != m_lines.size() * 2) return;
        // [down, up] of proxy, then of direct.
        QVector<double> folded(4, std::numeric_limits<double>::quiet_NaN());
        for (qsizetype line = 0; line < m_lines.size(); ++line) {
            const int at = m_lines[line].kind == Stats::TrafficLineKind::Direct ? 2 : 0;
            for (int k = 0; k < 2; ++k) {
                const double v = sample.values[line * 2 + k];
                if (std::isnan(v)) continue;
                double &sum = folded[at + k];
                sum = std::isnan(sum) ? v : sum + v;
            }
        }
        m_chart->addPoint(sample.monoMs, true, folded);
    }

}
