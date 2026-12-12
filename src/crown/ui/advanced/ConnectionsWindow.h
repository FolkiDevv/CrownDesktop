#pragma once

#include <QList>
#include <QSet>
#include <QWidget>

#include "include/stats/StatsSink.hpp"

class ConnectionsTreeModel;
class LiveChart;
class QTreeView;

namespace Crown::Ui {

    // «Соединения и графики» of the advanced mode: in Throne these are tabs of MainWindow. This window shows the same
    // models: the connections (ConnectionsTreeModel fed by StatsService::connectionsUpdated), the traffic graph (a
    // LiveChart fed by StatsService::trafficSampled, proxy and direct) and Throne's RuntimeStatsWidget.
    class ConnectionsWindow : public QWidget {
        Q_OBJECT

    public:
        explicit ConnectionsWindow(QWidget *parent = nullptr);

    protected:
        void showEvent(QShowEvent *event) override;
        void hideEvent(QHideEvent *event) override;

    private:
        void setConnections(const QList<Stats::ConnectionMetadata> &rows);
        void setTrafficLines(const QList<Stats::TrafficLine> &lines);
        void addTrafficPoint(const Stats::TrafficSample &sample);

        QTreeView *m_tree;
        ConnectionsTreeModel *m_model;
        LiveChart *m_chart;
        QList<Stats::TrafficLine> m_lines;
        // Process names (as ConnectionsTreeModel::ProcessNameRole) whose rows the user collapsed.
        QSet<QString> m_collapsed;
    };

}
